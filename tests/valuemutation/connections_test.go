package valuemutation

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/ingest"
	awsprovider "preflight/providers/aws"
	"preflight/providers/catalogue"
)

// observeConnections is the status of every connection a bundle declares, and of the summary.
func observeConnections(t *testing.T, dir string, workload core.Workload) (obs observation, insufficient bool) {
	t.Helper()
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	cat, err := catalogue.Load()
	if err != nil {
		t.Fatal(err)
	}
	res, err := ingest.Ingest(dir, reg, 1)
	if err != nil {
		t.Fatalf("ingest %s: %v", dir, err)
	}
	if res.IR == nil {
		return nil, true
	}
	review := core.ReviewConnections(res.IR, cat, workload, res.StatedConnections)
	obs = observation{}
	for _, c := range review.Statuses() {
		obs[c.FindingID] = c.Status
	}
	for _, f := range review.Findings() {
		if f.ID == core.ConnectionSummaryFindingID {
			obs[f.ID] = verdictOf(f)
		}
	}
	return obs, false
}

// connectionsWorkload declares a journey, so the bundle says what its traffic is and the summary may pass.
func connectionsWorkload() core.Workload {
	return core.Workload{Journeys: []core.DeclaredJourney{{ID: "read", Name: "read", Path: []string{"aws_lambda_function.worker", "aws_dynamodb_table.orders"}, Protocol: "tcp", Port: 443}}}
}

// A value nobody can read never turns a connection's answer into another one, and never makes a connection disappear:
// a connection that is gone cannot keep the summary from passing.
func TestSweep_Connections_NoUnreadableValueReadsAsAnAnswer(t *testing.T) {
	bundle, w := filepath.Join("testdata", "connections"), connectionsWorkload()
	base, _ := observeConnections(t, bundle, w)
	seen := map[string]int{}
	for _, v := range base {
		seen[v]++
	}
	if seen["satisfied"] < 5 || seen["unsatisfied"] != 1 || seen[core.StatusNoDocumentedPath] != 1 || base[core.ConnectionSummaryFindingID] != "assessed:unsatisfied" {
		t.Fatalf("the bundle does not have every kind of answer: %v", base)
	}

	files, total := readBundle(t, bundle), 0
	scratch := t.TempDir()
	writeBundle(t, scratch, files)
	for name := range files {
		for _, tg := range enumerate(name, files[name]) {
			for kind, expr := range kinds {
				if kind == "json" {
					continue
				}
				src, ok := mutated(t, files, tg, kind, expr)
				if !ok {
					continue
				}
				total++
				writeBundle(t, scratch, map[string]string{name: src})
				got, insufficient := observeConnections(t, scratch, w)
				writeBundle(t, scratch, map[string]string{name: files[name]})
				if insufficient {
					continue
				}
				vs := slices.DeleteFunc(violations(base, got), func(v string) bool {
					// An arrow is named after its two ends. When one cannot be read, the connection goes by the name of the
					// attachment that states it.
					for _, lb := range []string{"web", "network"} {
						if strings.Contains(v, "VANISHED  "+core.ConnectionFindingPrefix+"aws_lb."+lb+"-target[") {
							return got[core.ConnectionFindingPrefix+"aws_lb_target_group_attachment."+lb] == notAssessable
						}
					}
					// The other problem is still there, so the summary still says one.
					return strings.Contains(v, core.ConnectionSummaryFindingID) && strings.HasSuffix(v, "-> assessed:"+core.StatusNoDocumentedPath)
				})
				if len(vs) > 0 {
					t.Errorf("%s [%s]:\n   %s", tg.label, kind, strings.Join(vs, "\n   "))
				}
			}
		}
	}
	if total < 60 {
		t.Errorf("only %d changes were tried", total)
	}
}
