// Package contracts_test is deliberately its own module-level test package (not
// core_test) — this test's job is to prove the *generated schema files* validate real
// payloads, using a JSON Schema validator that has nothing to do with core's own Go
// types. Round-tripping through Go's json package and calling core.IR.Validate() would
// only prove the Go struct tags are self-consistent; it says nothing about whether
// contracts/ir.schema.json — the artifact PC-7 actually promises to freeze — is a
// correct JSON Schema document that a non-Go consumer could validate against.
package contracts_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

// pairs is PC-7's fourth acceptance criterion, made concrete: each schema must
// validate successfully against at least one real sample payload — extended to
// canvas.schema.json (PC-86 groundwork) on the same standard the original five got.
var pairs = []struct {
	schema string
	sample string
}{
	{"ir.schema.json", "ir.sample.json"},
	{"provenance.schema.json", "provenance.sample.json"},
	{"workload.schema.json", "workload.sample.json"},
	{"finding.schema.json", "finding.sample.json"},
	{"finding.schema.json", "finding-compliance.sample.json"}, // PC-18: exercises EvidenceRef.Attribute
	{"finding.schema.json", "finding-connection.sample.json"}, // a connection with no documented way: EvidenceRef.url, quote and checked
	{"adr.schema.json", "adr.sample.json"},
	{"canvas.schema.json", "canvas.sample.json"},           // PC-86 groundwork: real output captured from actually driving canvas/ in a live browser (Playwright), not hand-typed
	{"canvas.schema.json", "canvas-app-link.sample.json"},  // PC-168: a node carrying app_link, local and GitHub
	{"report.schema.json", "report-local-run.sample.json"}, // PC-176: the same report carrying a local_run section (golden/localrun)
	{"report.schema.json", "report.sample.json"},           // PC-120: a real BuildReport() run against golden/aws, byte-identical to golden/fixtures/aws.report.json
}

func TestGeneratedSchemasValidateSamplePayloads(t *testing.T) {
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	contractsDir := filepath.Join(root, "..", "contracts")

	for _, p := range pairs {
		p := p
		t.Run(p.schema, func(t *testing.T) {
			schemaPath := filepath.Join(contractsDir, p.schema)
			samplePath := filepath.Join(contractsDir, "samples", p.sample)

			c := jsonschema.NewCompiler()
			sch, err := c.Compile(schemaPath)
			if err != nil {
				t.Fatalf("compile %s: %v", p.schema, err)
			}

			sampleFile, err := os.Open(samplePath)
			if err != nil {
				t.Fatalf("open %s: %v", p.sample, err)
			}
			defer sampleFile.Close()

			var doc any
			dec := json.NewDecoder(sampleFile)
			dec.UseNumber() // matches what jsonschema itself expects for numeric keywords
			if err := dec.Decode(&doc); err != nil {
				t.Fatalf("unmarshal %s: %v", p.sample, err)
			}

			if err := sch.Validate(doc); err != nil {
				t.Fatalf("%s does NOT validate against %s:\n%v", p.sample, p.schema, err)
			}
		})
	}
}

// TestGeneratedSchemasRejectInvalidPayloads is the negative control proving the
// schemas are actually discriminating, not merely permissive enough to accept
// anything — a schema with "additionalProperties" left unset would pass the positive
// test above while rejecting nothing.
func TestGeneratedSchemasRejectInvalidPayloads(t *testing.T) {
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	contractsDir := filepath.Join(root, "..", "contracts")

	c := jsonschema.NewCompiler()
	sch, err := c.Compile(filepath.Join(contractsDir, "provenance.schema.json"))
	if err != nil {
		t.Fatalf("compile: %v", err)
	}

	invalid := map[string]any{
		"value": 60,
		"provenance": map[string]any{
			"kind":   "guessed", // not one of the five enum values
			"source": "somewhere",
		},
	}
	if err := sch.Validate(invalid); err == nil {
		t.Fatal("expected validation error for an invalid Kind enum value, got nil")
	}

	missingRequired := map[string]any{
		"value": 60,
		// provenance omitted entirely
	}
	if err := sch.Validate(missingRequired); err == nil {
		t.Fatal("expected validation error for a missing required 'provenance' field, got nil")
	}
}

func compileContract(t *testing.T, name string) *jsonschema.Schema {
	t.Helper()
	sch, err := jsonschema.NewCompiler().Compile(filepath.Join("..", "contracts", name))
	if err != nil {
		t.Fatal(err)
	}
	return sch
}

// A name and a region are enough to start, and the numbers the server refuses are refused here too.
func TestWorkloadSchema_MinimalAndCapacityValues(t *testing.T) {
	sch := compileContract(t, "workload.schema.json")
	doc := func(extra map[string]any) map[string]any {
		d := map[string]any{"schema_version": "1.7.0", "name": "w", "regions": []any{"eu-west-1"}}
		for k, v := range extra {
			d[k] = v
		}
		return d
	}
	journey := func(peak float64) map[string]any {
		return map[string]any{"journeys": []any{map[string]any{"id": "j", "name": "j", "path": []any{"a", "b"}, "protocol": "tcp", "port": 443, "criticality": "tier1", "peak_rps": peak}}}
	}
	for name, extra := range map[string]map[string]any{
		"only a name and a region":  nil,
		"a component capacity":      {"node_capacity_rps": map[string]any{"db": 0.5}},
		"a preference with no rank": {"requirements": []any{map[string]any{"id": "rpo_seconds", "value": 5, "priority": "preference"}}},
		"a peak rate of 0":          journey(0),
	} {
		if err := sch.Validate(doc(extra)); err != nil {
			t.Errorf("%s was rejected: %v", name, err)
		}
	}
	for name, extra := range map[string]map[string]any{
		"capacity 0":                  {"capacity": map[string]any{"app_node_rps": 0}},
		"negative capacity":           {"capacity": map[string]any{"app_node_rps": -5}},
		"component capacity 0":        {"node_capacity_rps": map[string]any{"db": 0}},
		"component capacity as text":  {"node_capacity_rps": map[string]any{"db": "100"}},
		"negative peak rate":          journey(-1),
		"no region":                   {"regions": []any{}},
		"a name that is not a string": {"name": 5},
	} {
		if err := sch.Validate(doc(extra)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// A component that receives traffic but has no declared capacity is in the report, with null rather than 0.
func TestReportSchema_AcceptsUnknownCapacity(t *testing.T) {
	sch := compileContract(t, "report.schema.json")
	data, err := os.ReadFile(filepath.Join("..", "golden", "fixtures", "aws.report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var report map[string]any
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	load := report["traffic"].(map[string]any)["load"].([]any)[0].(map[string]any)
	load["Capacity"], load["Utilization"], load["NotAssessableReason"] = nil, nil, "no capacity is declared"
	if err := sch.Validate(report); err != nil {
		t.Errorf("an unknown capacity was rejected: %v", err)
	}
	load["Capacity"] = "unknown"
	if sch.Validate(report) == nil {
		t.Error("a capacity that is text was accepted")
	}
}

// PC-168: the canvas schema accepts a well-formed app_link and refuses a malformed one, and an
// app_link is optional (the plain sample above has none).
func TestCanvasSchema_AppLink(t *testing.T) {
	root, _ := os.Getwd()
	c := jsonschema.NewCompiler()
	sch, err := c.Compile(filepath.Join(root, "..", "contracts", "canvas.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	doc := func(link any) any {
		return map[string]any{"nodes": []any{map[string]any{"id": "n", "type": "compute", "label": "L", "capability": map[string]any{}, "app_link": link}}, "edges": []any{}}
	}
	if err := sch.Validate(doc(map[string]any{"source": map[string]any{"kind": "local", "path": "/x"}, "dockerfile": "Dockerfile"})); err != nil {
		t.Errorf("a well-formed app_link was rejected: %v", err)
	}
	for name, link := range map[string]any{
		"unknown source kind": map[string]any{"source": map[string]any{"kind": "ftp"}, "dockerfile": "Dockerfile"},
		"no dockerfile":       map[string]any{"source": map[string]any{"kind": "local", "path": "/x"}},
		"no source":           map[string]any{"dockerfile": "Dockerfile"},
		"empty dockerfile":    map[string]any{"source": map[string]any{"kind": "local", "path": "/x"}, "dockerfile": ""},
	} {
		if err := sch.Validate(doc(link)); err == nil {
			t.Errorf("%s: an invalid app_link was accepted by the schema", name)
		}
	}
}

// Service identity, settings and purpose: accepted on both sides of ingest, optional, and refused when malformed.
func TestServiceIdentityAndPurpose(t *testing.T) {
	prov := map[string]any{"kind": "stated", "source": "s"}
	canvas := func(node, edge map[string]any) any {
		n := map[string]any{"id": "n", "type": "external_dependency", "label": "Amazon Athena", "capability": map[string]any{}}
		e := map[string]any{"id": "e", "type": "reads/writes", "from": "n", "to": "n"}
		return map[string]any{"nodes": []any{with(n, node)}, "edges": []any{with(e, edge)}}
	}
	ir := func(node, edge map[string]any) any {
		n := map[string]any{"id": "n", "type": "external_dependency", "resolution": "known", "provenance": prov}
		e := map[string]any{"id": "e", "type": "reads/writes", "from": "n", "to": "n", "resolution": "known", "provenance": prov}
		return map[string]any{"schema_version": "1.5.0", "version_number": 1, "version_hash": "h", "nodes": []any{with(n, node)}, "edges": []any{with(e, edge)}}
	}
	service := func(settings ...any) map[string]any {
		s := map[string]any{"id": "aws_service:athena", "provenance": prov}
		if settings != nil {
			s["settings"] = settings
		}
		return map[string]any{"service": s}
	}
	for _, c := range []struct {
		name, schema string
		doc          any
		ok           bool
	}{
		{"a document from before these fields", "canvas.schema.json", canvas(nil, nil), true},
		{"a directory service with settings and a purpose", "canvas.schema.json",
			canvas(map[string]any{"service_id": "aws_service:athena", "service_settings": map[string]any{"engine": "x"}}, map[string]any{"purpose": "log_or_export"}), true},
		{"a purpose nobody defined", "canvas.schema.json", canvas(nil, map[string]any{"purpose": "logs"}), false},
		{"a setting that is not text", "canvas.schema.json", canvas(map[string]any{"service_settings": map[string]any{"vpc_attached": true}}, nil), false},
		{"a version stored before these fields", "ir.schema.json", ir(nil, nil), true},
		{"a service with no settings", "ir.schema.json", ir(service(), map[string]any{"purpose": "event"}), true},
		{"a setting that could not be read", "ir.schema.json", ir(service(map[string]any{"key": "engine", "value": "", "provenance": prov}), nil), true},
		{"a setting with no provenance", "ir.schema.json", ir(service(map[string]any{"key": "engine", "value": "postgres"}), nil), false},
		{"a setting with no value at all", "ir.schema.json", ir(service(map[string]any{"key": "engine", "provenance": prov}), nil), false},
		{"a service with no id", "ir.schema.json", ir(map[string]any{"service": map[string]any{"provenance": prov}}, nil), false},
		{"a purpose nobody defined", "ir.schema.json", ir(nil, map[string]any{"purpose": "logs"}), false},
	} {
		if err := compileContract(t, c.schema).Validate(c.doc); (err == nil) != c.ok {
			t.Errorf("%s: %s: accepted = %v, want %v (%v)", c.schema, c.name, err == nil, c.ok, err)
		}
	}
}

func with(base, extra map[string]any) map[string]any {
	for k, v := range extra {
		base[k] = v
	}
	return base
}

// Every design in the repository, as the two producers write it today, satisfies the contracts, and an IR says it
// follows the version of the contract that is checked in.
func TestCheckedInDesignsSatisfyTheContracts(t *testing.T) {
	for schema, pattern := range map[string][]string{
		"canvas.schema.json": {"../golden/templates/*/canvas.json"},
		"ir.schema.json":     {"../golden/templates/*/ir.json", "../golden/fixtures/*.ir.json"},
	} {
		sch := compileContract(t, schema)
		var files []string
		for _, p := range pattern {
			found, err := filepath.Glob(p)
			if err != nil || len(found) == 0 {
				t.Fatalf("%s matches nothing (%v)", p, err)
			}
			files = append(files, found...)
		}
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			var doc any
			if err := json.Unmarshal(data, &doc); err != nil {
				t.Fatal(err)
			}
			if err := sch.Validate(doc); err != nil {
				t.Errorf("%s: %v", f, err)
			}
			if got, ok := doc.(map[string]any)["schema_version"]; ok && got != contractVersion(t, schema) {
				t.Errorf("%s says it follows version %v; %s is %s", f, got, schema, contractVersion(t, schema))
			}
		}
	}
}

func contractVersion(t *testing.T, schema string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "contracts", schema))
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Version string `json:"x-schema-version"`
	}
	if err := json.Unmarshal(data, &s); err != nil || s.Version == "" {
		t.Fatalf("%s has no version (%v)", schema, err)
	}
	return s.Version
}
