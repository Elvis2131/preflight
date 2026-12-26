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
