package ingest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"preflight/core"
)

// "Be aware that all of the storage classes except for S3 One Zone-IA (ONEZONE_IA) and S3 Express One Zone
// (EXPRESS_ONEZONE) are designed to be resilient to the physical loss of an Availability Zone resulting from
// disasters." (docs.aws.amazon.com/AmazonS3/latest/userguide/storage-class-intro.html, fetched 2026-12-25)

func TestS3StorageClass_AOneZoneClassIsNotKeptInSeveralZones(t *testing.T) {
	const bucket = `resource "aws_s3_bucket" "data" { bucket = "my-data" }
`
	lifecycle := func(owner, class string) string {
		return bucket + `resource "aws_s3_bucket_lifecycle_configuration" "l" {
  bucket = ` + owner + `
  rule {
    id     = "old"
    status = "Enabled"
    transition {
      days          = 30
      storage_class = "STANDARD_IA"
    }
    transition {
      days          = 60
      storage_class = ` + class + `
    }
  }
}`
	}
	object := func(owner, class string) string {
		return bucket + `resource "aws_s3_object" "o" {
  bucket        = ` + owner + `
  key           = "k"
  storage_class = ` + class + `
}`
	}
	for name, c := range map[string]struct {
		src      string
		survives bool
		mentions string
	}{
		"no class stated":                         {bucket, true, ""},
		"moved to One Zone-IA":                    {lifecycle("aws_s3_bucket.data.id", `"ONEZONE_IA"`), false, "ONEZONE_IA"},
		"moved to another class":                  {lifecycle("aws_s3_bucket.data.id", `"GLACIER"`), true, ""},
		"moved to a class that could not be read": {lifecycle("aws_s3_bucket.data.id", `var.class`), false, "could not be read"},
		"named by its bucket name":                {lifecycle(`"my-data"`, `"ONEZONE_IA"`), false, "ONEZONE_IA"},
		"named by its ARN":                        {lifecycle(`"arn:aws:s3:::my-data"`, `"ONEZONE_IA"`), false, "ONEZONE_IA"},
		"another name":                            {lifecycle(`"not-my-data"`, `"ONEZONE_IA"`), true, ""},
		"another bucket is moved":                 {lifecycle("aws_s3_bucket.other.id", `"ONEZONE_IA"`), true, ""},
		"some bucket is moved":                    {lifecycle("var.bucket", `"ONEZONE_IA"`), false, "ONEZONE_IA"},
		"an object put in One Zone-IA":            {object("aws_s3_bucket.data.bucket", `"ONEZONE_IA"`), false, "ONEZONE_IA"},
		"an object put in Standard":               {object("aws_s3_bucket.data.bucket", `"STANDARD"`), true, ""},
		"the bucket's own lifecycle rule": {`resource "aws_s3_bucket" "data" {
  lifecycle_rule {
    enabled = true
    transition {
      days          = 30
      storage_class = "ONEZONE_IA"
    }
  }
}`, false, "ONEZONE_IA"},
		"replicas of another bucket": {bucket + `resource "aws_s3_bucket_replication_configuration" "r" {
  bucket = aws_s3_bucket.other.id
  role   = "r"
  rule {
    status = "Enabled"
    destination {
      bucket        = aws_s3_bucket.data.arn
      storage_class = "ONEZONE_IA"
    }
  }
}`, false, "ONEZONE_IA"},
		"replicas of another bucket, in its own block": {bucket + `resource "aws_s3_bucket" "src" {
  bucket = var.name
  replication_configuration {
    role = "r"
    rules {
      status = "Enabled"
      destination {
        bucket        = aws_s3_bucket.data.arn
        storage_class = "ONEZONE_IA"
      }
    }
  }
}`, false, "ONEZONE_IA"},
		"another bucket's own lifecycle rule": {bucket + `resource "aws_s3_bucket" "src" {
  bucket = var.name
  lifecycle_rule {
    enabled = true
    transition {
      storage_class = "ONEZONE_IA"
    }
  }
}`, true, ""},
		"its own replicas elsewhere": {bucket + `resource "aws_s3_bucket_replication_configuration" "r" {
  bucket = aws_s3_bucket.data.id
  role   = "r"
  rule {
    status = "Enabled"
    destination {
      bucket        = aws_s3_bucket.other.arn
      storage_class = "ONEZONE_IA"
    }
  }
}`, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			src := `
resource "aws_route53_record" "entry" {}
resource "aws_dynamodb_table" "store" {}
resource "aws_vpc" "main" { cidr_block = "10.0.0.0/16" }
resource "aws_s3_bucket" "other" { bucket = "other-data" }
` + c.src
			if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
			res, err := Ingest(dir, awsRegistry(t), 1)
			if err != nil || res.IR == nil {
				t.Fatalf("ingest: %v", err)
			}
			checkBucket(t, res.IR, "aws_s3_bucket.data", c.survives, c.mentions)
		})
	}
}

func TestS3StorageClass_StatedOnTheCanvas(t *testing.T) {
	for class, survives := range map[string]bool{"": true, "STANDARD": true, "Standard-IA": true, "ONEZONE_IA": false, "EXPRESS_ONEZONE": false, "One Zone-IA": false, "Glacier Flexible Retrieval": false, "something else": false} {
		t.Run("class "+class, func(t *testing.T) {
			res, err := IngestCanvas(core.CanvasDocument{Nodes: []core.CanvasNode{
				{ID: "entry", Type: core.NodeTypeDNS, ServiceID: "aws_route53_record"},
				{ID: "bucket", Type: core.NodeTypeObjectStore, ServiceID: "aws_s3_bucket", Capability: map[string]string{
					"storage_class": class, core.ZoneSpreadReasonAttr: "a claim under our own name"}},
			}}, awsRegistry(t), 1)
			if err != nil || res.IR == nil {
				t.Fatalf("%v %+v", err, res.Insufficient)
			}
			checkBucket(t, res.IR, "bucket", survives, class)
		})
	}
}

// checkBucket checks whether the bucket is said to be kept in several zones, and why not.
func checkBucket(t *testing.T, ir *core.IR, id string, survives bool, mentions string) {
	t.Helper()
	for _, n := range ir.Nodes {
		if n.ID != id {
			continue
		}
		if got := n.RawAttributes[core.ZoneSpreadAttr] == core.ZoneSpreadRegional; got != survives {
			t.Errorf("zone_spread = %v, want kept in several zones: %v", n.RawAttributes[core.ZoneSpreadAttr], survives)
		}
		reason, _ := n.RawAttributes[core.ZoneSpreadReasonAttr].(string)
		if strings.Contains(reason, "is not one that keeps") {
			t.Errorf("reason %q says more than is known: the class may only be spelled in a way that is not recognised", reason)
		}
		if !survives && (reason == "" || !strings.Contains(reason, mentions)) || survives && reason != "" {
			t.Errorf("reason %q, want one mentioning %q only when it may not survive", reason, mentions)
		}
		return
	}
	t.Fatalf("no node %s", id)
}
