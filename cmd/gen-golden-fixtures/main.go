// Command gen-golden-fixtures derives golden/fixtures/*.ir.json and *.findings.json
// from a real run of the ingest parser and PC-14/17/18's analysis engines (via
// core.BuildFindings — shared with server.Assess, PC-21, so the generator and the live
// server never run two independently-drifting copies of the same finding-building
// logic) against golden/aws, golden/aws-broken, and (PC-22) golden/azure. PC-15's own
// Conversation is explicit: "don't hand-write expected IR/findings, derive them from a
// first correct run and then hand-verify." This command is that derivation step for
// every bundle — the fixtures it writes are regenerated output, not hand-edited,
// exactly like contracts/*.schema.json.
//
// azure.findings.json is generated and committed same as the AWS ones, but it is NOT
// evidence that Azure has real, comparable findings yet — core.BuildFindings is
// hardcoded to AWS node IDs and (for RDS encryption) an AWS-specific raw attribute key
// name, so every entry in azure.findings.json reads not_assessable. That is the
// honest, current output, not a bug in this generator — see golden/azure/README.md
// and golden/fixtures/README.md for the full account of this stated gap.
//
// Run with: go run ./cmd/gen-golden-fixtures
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"preflight/core"
	"preflight/golden/localrun"
	"preflight/ingest"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
	azureprovider "preflight/providers/azure"
	"preflight/providers/catalogue"
)

// goldenReportGraphPlaceholder must stay identical to the one in core/report_golden_test.go.
const goldenReportGraphPlaceholder = `<svg xmlns="http://www.w3.org/2000/svg"><title>golden report diagram placeholder: the real diagram is checked in render/ (structure and determinism in any environment, bytes where the fixture applies)</title></svg>`

func main() {
	files, err := generate()
	if err != nil {
		fail(err)
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(fixtureDir, f.name), f.data, 0o644); err != nil {
			fail(err)
		}
		fmt.Printf("wrote %s%s\n", filepath.Join(fixtureDir, f.name), f.note)
	}
}

var fixtureDir = filepath.Join("golden", "fixtures")

// fixture is one generated file, relative to fixtureDir.
type fixture struct {
	name string
	data []byte
	note string
}

// generate builds every fixture in memory, so main_test.go can byte-compare them with the committed files.
//
// It must run from the repository root and passes ingest RELATIVE bundle paths on purpose: every
// provenance source is the path as given ("golden/aws/rds.tf:30:..."), and version_hash is computed over
// the nodes including that source. An absolute path would write the home directory of whoever ran this into
// the fixtures and make the hash differ on every machine.
func generate() ([]fixture, error) {
	awsRegistry, err := awsprovider.Load()
	if err != nil {
		return nil, fmt.Errorf("load AWS provider mappings: %w", err)
	}
	azureRegistry, err := azureprovider.Load()
	if err != nil {
		return nil, fmt.Errorf("load Azure provider mappings: %w", err)
	}
	cat, err := catalogue.Load()
	if err != nil {
		return nil, err
	}
	workload, err := ingest.LoadWorkload(filepath.Join("golden", "workload.yaml"))
	if err != nil {
		return nil, fmt.Errorf("load workload: %w", err)
	}

	bundles := []struct {
		dir      string
		irName   string
		findName string
		registry providers.Registry
	}{
		{"golden/aws", "aws.ir.json", "aws.findings.json", awsRegistry},
		{"golden/aws-broken", "aws-broken.ir.json", "aws-broken.findings.json", awsRegistry},
		{"golden/azure", "azure.ir.json", "azure.findings.json", azureRegistry},
		{"golden/azure-broken", "azure-broken.ir.json", "azure-broken.findings.json", azureRegistry},
	}

	var out []fixture
	add := func(name, note string, v any) error {
		buf, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal %s: %w", name, err)
		}
		out = append(out, fixture{name: name, data: append(buf, '\n'), note: note})
		return nil
	}

	for _, b := range bundles {
		result, err := ingest.Ingest(filepath.FromSlash(b.dir), b.registry, 1)
		if err != nil {
			return nil, fmt.Errorf("ingest %s: %w", b.dir, err)
		}
		if result.Insufficient != nil {
			return nil, fmt.Errorf("%s unexpectedly failed the MVG check: %+v", b.dir, result.Insufficient)
		}

		if err := add(b.irName, fmt.Sprintf(" (%d nodes, %d edges, %d out-of-vocabulary, %d edge-only)",
			len(result.IR.Nodes), len(result.IR.Edges), len(result.OutOfVocabulary), len(result.EdgeOnlyResources)), result.IR); err != nil {
			return nil, err
		}

		findings := core.BuildFindings(result.IR, cat, workload)
		findings = append(findings, core.BuildUnsupportedRouteFindings(toUnsupportedRouteInfos(result.UnsupportedRoutes))...)
		findings = append(findings, core.BuildResourcesNotCheckedFindings(result.NotChecked())...)
		findings = append(findings, core.LoadFindingsFor(result.IR, cat, workload)...)
		findings = append(findings, core.ReviewConnections(result.IR, cat, workload, result.StatedConnections).Findings()...)
		if err := add(b.findName, fmt.Sprintf(" (%d findings)", len(findings)), findings); err != nil {
			return nil, err
		}

		if b.dir == "golden/aws" {
			// PC-120: one golden report fixture, byte-compared in CI
			// (report_golden_test.go) — golden/aws only, deliberately: this is a
			// projection over the same IR/findings already generated above, not a
			// second independent thing to keep in sync across four bundles. Cost is
			// nil (no pricing snapshot exists in this generator, same as every other
			// output here) — a real, honest "cost section unavailable" case, not a
			// gap invented for test coverage.
			scorecard := core.BuildScorecard(findings, 1)
			// The report's diagram is a FIXED placeholder, not live Graphviz output: SVG bytes
			// depend on the installed Graphviz version and the machine's fonts, so a report
			// fixture that embedded them could only ever be true on the machine that made it
			// (the first CI run failed exactly that way). The real diagram is covered in render/.
			graphSVG := goldenReportGraphPlaceholder
			report := core.BuildReport("golden", 1, graphSVG, result.IR, cat, workload, findings, scorecard, nil, core.PriceTable{}, nil)
			if err := add("aws.report.json", "", report); err != nil {
				return nil, err
			}

			// PC-122: the same report, rendered to HTML — golden-fixture byte-compared
			// in CI (core/report_html_golden_test.go).
			html, err := core.RenderReportHTML(report)
			if err != nil {
				return nil, fmt.Errorf("render golden report to HTML: %w", err)
			}
			out = append(out, fixture{name: "aws.report.html", data: []byte(html)})

			// PC-176: the same report with a fixed local-run section (golden/localrun), JSON and HTML.
			withLocal := report.WithLocalRun(localrun.Sample())
			if err := add("aws.report.localrun.json", "", withLocal); err != nil {
				return nil, err
			}
			lhtml, err := core.RenderReportHTML(withLocal)
			if err != nil {
				return nil, fmt.Errorf("render golden local-run report to HTML: %w", err)
			}
			out = append(out, fixture{name: "aws.report.localrun.html", data: []byte(lhtml)})
		}
	}
	// The canvas has no YAML reader, so its own tests read the golden workload from here.
	if err := add("workload.json", "", workload); err != nil {
		return nil, err
	}

	return out, nil
}

// toUnsupportedRouteInfos converts ingest's own UnsupportedRoute into core's
// UnsupportedRouteInfo — core cannot import ingest (I1), so this small conversion
// lives at this real caller boundary, mirroring server.assessFromResult's own copy.
func toUnsupportedRouteInfos(routes []ingest.UnsupportedRoute) []core.UnsupportedRouteInfo {
	infos := make([]core.UnsupportedRouteInfo, len(routes))
	for i, r := range routes {
		infos[i] = core.UnsupportedRouteInfo{RouteTableID: r.RouteTableKey, TargetKind: r.TargetKind, Source: r.Source}
	}
	return infos
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "gen-golden-fixtures:", err)
	os.Exit(1)
}
