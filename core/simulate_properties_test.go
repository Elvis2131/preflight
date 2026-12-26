package core_test

// Two properties of every simulation answer, checked over all the repo's own designs: the order of the input
// does not change it, and hiding a fact about zones never turns one answer into a different one, only into
// "not known".

import (
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"testing"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/tests/openservices"
)

type namedDesign struct {
	name string
	ir   *core.IR
	w    core.Workload
}

func everyDesign(t *testing.T) []namedDesign {
	t.Helper()
	list, err := templates.List()
	if err != nil {
		t.Fatal(err)
	}
	var out []namedDesign
	add := func(name string, ir *core.IR, w core.Workload) {
		w.Capacity = map[string]float64{"app_node_rps": 100}
		out = append(out, namedDesign{name, ir, w})
	}
	for _, m := range list {
		ir, w := templateDesign(t, m.ID)
		add(m.ID, ir, w)
	}
	for _, dir := range []string{"../golden/aws", "../golden/aws-broken"} {
		ir, w := terraformDesign(t, dir)
		add(dir, ir, w)
	}
	ir, w := rung3Design(t)
	add("rung3", ir, w)
	return out
}

const undecided = "not_assessable"

// answers flattens every verdict of a response to one word.
func answers(r core.SimulateResponse) map[string]string {
	word := func(e core.AssessmentEnvelope) string {
		if e.State == core.AssessmentStateNotAssessable {
			return undecided
		}
		return fmt.Sprint(e.Value)
	}
	out := map[string]string{"verdict": word(r.Verdict), "traffic": word(r.Traffic), "capacity": word(r.Capacity)}
	for _, j := range r.Baseline.Journeys {
		out["journey "+j.JourneyID] = string(j.Status)
	}
	for _, j := range r.Journeys {
		out[j.EntryPoint+" -> "+j.Target] = string(j.Status)
	}
	return out
}

func TestSimulate_InputOrderNeverChangesAnAnswer(t *testing.T) {
	for _, d := range everyDesign(t) {
		faults := [][]core.Fault{zoneLoss(zoneA), zoneLoss(zoneB)}
		for _, n := range d.ir.Nodes {
			faults = append(faults, []core.Fault{{Type: "node_loss", Target: n.ID}})
			if n.RawAttributes["nacl_rules"] != nil {
				faults = append(faults, []core.Fault{denyAll(n.ID)})
			}
		}
		rng := rand.New(rand.NewSource(1))
		mixed := *d.ir
		mixed.Nodes, mixed.Edges = slices.Clone(d.ir.Nodes), slices.Clone(d.ir.Edges)
		rng.Shuffle(len(mixed.Nodes), func(i, j int) { mixed.Nodes[i], mixed.Nodes[j] = mixed.Nodes[j], mixed.Nodes[i] })
		rng.Shuffle(len(mixed.Edges), func(i, j int) { mixed.Edges[i], mixed.Edges[j] = mixed.Edges[j], mixed.Edges[i] })
		for _, f := range faults {
			want, got := answers(openservices.Simulate(d.ir, d.w, f, simProv)), answers(openservices.Simulate(&mixed, d.w, f, simProv))
			if !maps.Equal(got, want) {
				t.Errorf("%s, %s %s: %v in another order, want %v", d.name, f[0].Type, f[0].Target, got, want)
			}
		}
	}
}

func TestZoneLoss_HidingAFactNeverFlipsAnAnswer(t *testing.T) {
	hidden, moved := 0, 0
	for _, d := range everyDesign(t) {
		for _, zone := range []string{zoneA, zoneB} {
			want := answers(openservices.Simulate(d.ir, d.w, zoneLoss(zone), simProv))
			for i, n := range d.ir.Nodes {
				for _, key := range []string{"availability_zone", core.ZoneSpreadAttr, core.WorkerSubnetsAttr} {
					if n.RawAttributes[key] == nil {
						continue
					}
					hidden++
					raw := maps.Clone(n.RawAttributes)
					delete(raw, key)
					if key == core.WorkerSubnetsAttr { // what ingest writes when it cannot read the node groups
						raw[key], raw[core.WorkerSubnetsOpenAttr] = []string{}, "a node group could not be read"
					}
					blind := *d.ir
					blind.Nodes = slices.Clone(d.ir.Nodes)
					blind.Nodes[i].RawAttributes = raw
					for what, got := range answers(openservices.Simulate(&blind, d.w, zoneLoss(zone), simProv)) {
						if got == want[what] {
							continue
						}
						moved++
						if got != undecided {
							t.Errorf("%s, lose %s, hide %s of %s: %s went from %s to %s", d.name, zone, key, n.ID, what, want[what], got)
						}
					}
				}
			}
		}
	}
	if hidden == 0 || moved == 0 {
		t.Errorf("hid %d facts and moved %d answers: the check looks at nothing", hidden, moved)
	}
}
