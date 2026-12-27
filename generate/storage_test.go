package generate_test

import (
	"strings"
	"testing"

	"preflight/core"
	"preflight/generate"
	awsprovider "preflight/providers/aws"
)

// A bucket is one resource with nothing to fill in. The role that uses it needs a permission, and that is said of the role. What it tells other services about its files is a resource of its own that
// the drawing has no events for, so the export names it.
func TestGenerate_ABucketIsWritten_AndItsEventsAreNamed(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	files, jobs := part("files", "aws_s3_bucket", "Invoices"), part("jobs", "aws_sqs_queue", "Jobs")
	name := part("name", "aws_route53_record", "Site name")
	files.Type, jobs.Type, name.Type = core.NodeTypeObjectStore, core.NodeTypeQueueStream, core.NodeTypeDNS
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{part("fn", "aws_lambda_function", "Orders"), files, jobs, name, part("role", "aws_iam_role", "Role")},
		Edges: []core.CanvasEdge{{ID: "a", From: "fn", To: "files", Type: core.EdgeTypeReadsWrites}, {ID: "b", From: "fn", To: "role", Type: core.EdgeTypeAuthenticatesVia},
			{ID: "d", From: "name", To: "fn", Type: core.EdgeTypeRoutesTo}},
	}
	b, err := generate.Generate(doc, registry)
	if err != nil {
		t.Fatal(err)
	}
	if main := string(b.Files["main.tf"]); !strings.Contains(main, `resource "aws_s3_bucket" "files" {`) || len(b.Unsupported) != 0 || len(b.Incomplete) != 1 || !strings.Contains(reasons(b.Incomplete)["role"], "Orders uses Invoices") {
		t.Fatalf("left out %+v, incomplete %+v:\n%s", b.Unsupported, b.Incomplete, main)
	}
	if v := string(b.Files["variables.tf"]); strings.Contains(v, "aws_s3_bucket") {
		t.Errorf("a bucket needs no value from the person: %s", v)
	}
	if o := string(b.Files["outputs.tf"]); !strings.Contains(o, "s3_bucket_files_bucket") {
		t.Errorf("an app cannot learn the name of the bucket: %s", o)
	}
	sameAnswers(t, doc, registry)

	for what, e := range map[string]core.CanvasEdge{
		"an event for a function": {ID: "c", From: "files", To: "fn", Type: core.EdgeTypeRoutesTo, Purpose: core.PurposeEvent},
		"a message for a queue":   {ID: "c", From: "files", To: "jobs", Type: core.EdgeTypeRoutesTo},
	} {
		with := doc
		with.Edges = append(append([]core.CanvasEdge{}, doc.Edges...), e)
		b, err := generate.Generate(with, registry)
		if err != nil {
			t.Fatal(err)
		}
		to := map[string]string{"fn": "Orders", "jobs": "Jobs"}[e.To]
		if len(b.Incomplete) != 2 || !strings.Contains(reasons(b.Incomplete)["files"], "tells "+to) {
			t.Errorf("%s: incomplete = %+v; want the bucket, and that nothing tells %s", what, b.Incomplete, to)
		}
	}
}

// "After EventBridge is enabled, all events below are sent to EventBridge." There is nothing to choose, and S3 does not know the bus.
func TestGenerate_ABucketTellsABusThroughEventBridge(t *testing.T) {
	const (
		on    = "its notifications to Amazon EventBridge turned on. They go to the default bus of the account"
		tells = "a notification that tells Jobs about its files. The drawing does not say which events that is about"
	)
	nodes := []core.CanvasNode{bucketPart("files"), bus("shop"), openQueue("jobs")}
	event := arrow("a", core.EdgeTypeRoutesTo, "files", "shop", core.PurposeEvent)
	plain := line("a", core.EdgeTypeReadsWrites, "files", "shop")
	queued := line("b", core.EdgeTypeReadsWrites, "files", "jobs")
	for name, tc := range map[string]struct {
		arrows []core.CanvasEdge
		want   string
	}{
		"events":          {[]core.CanvasEdge{event}, on},
		"no purpose":      {[]core.CanvasEdge{plain}, on},
		"a queue as well": {[]core.CanvasEdge{plain, queued}, tells + ". It also needs " + on},
		"something else":  {[]core.CanvasEdge{arrow("a", core.EdgeTypeReadsWrites, "files", "shop", core.PurposeLogOrExport)}, ""},
		"only a queue":    {[]core.CanvasEdge{queued}, tells},
	} {
		if got := said(bundleFor(t, core.CanvasDocument{Nodes: nodes, Edges: tc.arrows}), "files"); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

// The encryption a drawing states is in the code: for a bucket as a resource of its own, and never as off, because Amazon S3
// always encrypts. The backups of a table are a block of the table.
func TestGenerate_StatedEncryptionAndBackupsAreWritten(t *testing.T) {
	files, table := part("files", "aws_s3_bucket", "Invoices"), part("orders", "aws_dynamodb_table", "Orders")
	files.Type, table.Type = core.NodeTypeObjectStore, core.NodeTypeManagedDatabase
	fn := part("fn", "aws_lambda_function", "Reader")
	files.Capability = map[string]string{"server_side_encryption": "true"}
	table.Capability = map[string]string{"server_side_encryption": "true", "point_in_time_recovery": "true"}
	name := part("name", "aws_route53_record", "Site name")
	name.Type = core.NodeTypeDNS
	doc := core.CanvasDocument{Nodes: []core.CanvasNode{fn, files, table, name}, Edges: []core.CanvasEdge{
		{ID: "a", From: "fn", To: "files", Type: core.EdgeTypeReadsWrites}, {ID: "b", From: "fn", To: "orders", Type: core.EdgeTypeReadsWrites},
		{ID: "c", From: "name", To: "fn", Type: core.EdgeTypeRoutesTo}}}
	b := bundleFor(t, doc)
	if len(b.Unsupported) != 0 {
		t.Fatalf("left out: %+v", b.Unsupported)
	}
	if got := resource(b, "aws_s3_bucket_server_side_encryption_configuration.files"); got != `bucket = aws_s3_bucket.files.id rule { apply_server_side_encryption_by_default { sse_algorithm = "AES256" } }` {
		t.Errorf("the encryption of the bucket is %q", got)
	}
	if got := resource(b, "aws_dynamodb_table.orders"); !strings.Contains(got, "point_in_time_recovery { enabled = true }") {
		t.Errorf("the backups of the table are not in the code: %s", got)
	}
	sameAnswers(t, doc, awsRegistry(t))

	doc.Nodes[1].Capability = map[string]string{"server_side_encryption": "false"}
	b = bundleFor(t, doc)
	if got := resource(b, "aws_s3_bucket_server_side_encryption_configuration.files"); got != "" {
		t.Errorf("encryption that is off is written: %s", got)
	}
	told := false
	for _, u := range b.Incomplete {
		told = told || u.NodeID == "files" && u.NotInCode && strings.HasPrefix(u.Reason, "Its encryption, off in the drawing, is not in the code.")
	}
	if !told {
		t.Errorf("nobody is told that Amazon S3 always encrypts: %+v", b.Incomplete)
	}
	sameAnswers(t, doc, awsRegistry(t))
}
