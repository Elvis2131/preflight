package generate_test

import (
	"bytes"
	"strings"
	"testing"

	"preflight/generate"
	"preflight/golden/templates"
	awsprovider "preflight/providers/aws"
)

// The bundle reads back what an app needs to reach each resource (PC-169, PC-177), as
// real resource attributes, deterministically.
func TestGenerate_EmitsOutputsForReachableResources(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := templates.Load("event-driven")
	if err != nil {
		t.Fatal(err)
	}
	a, err := generate.Generate(tpl.Canvas, registry)
	if err != nil {
		t.Fatal(err)
	}
	out := string(a.Files["outputs.tf"])
	for _, want := range []string{
		`output "sqs_queue_jobs_url"`, `aws_sqs_queue.jobs.url`,
		`output "dynamodb_table_results_name"`, `output "lambda_function_producer_function_name"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("outputs.tf lacks %q:\n%s", want, out)
		}
	}
	b, _ := generate.Generate(tpl.Canvas, registry)
	if !bytes.Equal(a.Files["outputs.tf"], b.Files["outputs.tf"]) {
		t.Error("outputs.tf differs between two generations of the same design")
	}
}
