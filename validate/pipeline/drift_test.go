package pipeline_test

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	"preflight/server"
	"preflight/validate/faultinject"
	"preflight/validate/journeyrun"
	"preflight/validate/loadtest"
	"preflight/validate/locallab"
	"preflight/validate/traffic"
)

// P1 may not import validate/, so server.LabEvent mirrors locallab.Event by hand. This test lives
// here, outside assessd's dependency graph, and fails when the two drift apart.
func TestLabEventMirrorsLocallabEvent(t *testing.T) {
	jsonKeys := func(v any) []string {
		var out []string
		rt := reflect.TypeOf(v)
		for i := 0; i < rt.NumField(); i++ {
			tag := rt.Field(i).Tag.Get("json")
			name := tag
			for j := range tag {
				if tag[j] == ',' {
					name = tag[:j]
					break
				}
			}
			out = append(out, name+"|"+rt.Field(i).Type.String())
		}
		sort.Strings(out)
		return out
	}
	norm := func(in []string) []string {
		out := make([]string, len(in))
		for i, s := range in {
			// Phase/Step/StepStatus are typed strings in locallab and plain strings in P1.
			for _, pair := range [][2]string{{"locallab.Phase", "string"}, {"locallab.StepStatus", "string"}, {"locallab.Step", "string"}, {"locallab.EventError", "server.LabEventError"},
				{"locallab.MissingInput", "server.LabMissingInput"}, {"locallab.AppPort", "server.LabAppPort"}} {
				s = replace(s, pair[0], pair[1])
			}
			out[i] = s
		}
		return out
	}
	if a, b := norm(jsonKeys(locallab.Event{})), jsonKeys(server.LabEvent{}); !reflect.DeepEqual(a, b) {
		t.Errorf("locallab.Event and server.LabEvent have drifted:\n locallab: %v\n server:   %v", a, b)
	}
	if a, b := jsonKeys(locallab.EventError{}), jsonKeys(server.LabEventError{}); !reflect.DeepEqual(a, b) {
		t.Errorf("EventError drifted:\n %v\n %v", a, b)
	}
	if a, b := jsonKeys(locallab.MissingInput{}), jsonKeys(server.LabMissingInput{}); !reflect.DeepEqual(a, b) {
		t.Errorf("MissingInput drifted:\n %v\n %v", a, b)
	}
	if a, b := jsonKeys(locallab.AppPort{}), jsonKeys(server.LabAppPort{}); !reflect.DeepEqual(a, b) {
		t.Errorf("AppPort drifted:\n %v\n %v", a, b)
	}
	// A real event survives the trip through the mirror unchanged.
	in := locallab.Event{RunID: "r", Seq: 3, Generation: 2, Phase: locallab.PhaseAppFailed, Step: locallab.StepBuild, StepStatus: locallab.StepRunning,
		NodeID: "a", Message: "m", Image: "i", LogTail: []string{"x"}, Error: &locallab.EventError{Code: "c", Resource: "r", Detail: "d", Kind: "k", Output: "o"},
		Missing: []locallab.MissingInput{{Variable: "v", Address: "a", NodeID: "n", Argument: "g"}}, Ports: []locallab.AppPort{{Port: 1, URL: "u"}}}
	raw, _ := json.Marshal(in)
	var mid server.LabEvent
	if err := json.Unmarshal(raw, &mid); err != nil {
		t.Fatal(err)
	}
	back, _ := json.Marshal(mid)
	if string(raw) != string(back) {
		t.Errorf("round trip changed the event:\n %s\n %s", raw, back)
	}
}

func replace(s, old, new string) string {
	for {
		i := indexOf(s, old)
		if i < 0 {
			return s
		}
		s = s[:i] + new + s[i+len(old):]
	}
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// jsonShape lists a struct's json keys with their types, for comparing a P3 type with its P1 mirror.
func jsonShape(v any) []string {
	rt := reflect.TypeOf(v)
	var out []string
	for i := 0; i < rt.NumField(); i++ {
		name := rt.Field(i).Tag.Get("json")
		if j := indexOf(name, ","); j >= 0 {
			name = name[:j]
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// P1 mirrors the runner's fault and journey result types by hand (it may not import validate/).
func TestP1MirrorsOfTheRunnerResultTypesHaveNotDrifted(t *testing.T) {
	for name, pair := range map[string][2]any{
		"fault":             {faultinject.Fault{}, server.LocalFault{}},
		"fault observation": {faultinject.Observation{}, server.FaultObservation{}},
		"fault result":      {faultinject.Result{}, server.LocalFaultResult{}},
		"journey hop":       {journeyrun.Hop{}, server.LiveHop{}},
		"journey entry":     {journeyrun.Entry{}, server.LiveEntry{}},
		"journey request":   {journeyrun.Request{}, server.LiveSend{}},
		"journey culprit":   {traffic.Problem{}, server.LiveProblem{}},
	} {
		if a, b := jsonShape(pair[0]), jsonShape(pair[1]); !reflect.DeepEqual(a, b) {
			t.Errorf("%s drifted:\n runner: %v\n server: %v", name, a, b)
		}
	}
	// The load plan P1 forwards is the runner's plan.
	var p1Req server.LocalLoadRequest
	if a, b := jsonShape(loadtest.Plan{}), jsonShape(p1Req.Plan); !reflect.DeepEqual(a, b) {
		t.Errorf("load plan drifted:\n runner: %v\n server: %v", a, b)
	}
	if a, b := jsonShape(loadtest.Request{}), jsonShape(p1Req.Plan.Request); !reflect.DeepEqual(a, b) {
		t.Errorf("load request drifted:\n runner: %v\n server: %v", a, b)
	}
	// The unsupported faults P1 lists are the ones the runner knows about.
	var runner []string
	for _, u := range faultinject.Unsupported {
		runner = append(runner, u.ID+"|"+u.Reason)
	}
	var p1 []string
	for _, u := range server.LocalFaultCatalog().Unsupported {
		p1 = append(p1, u.ID+"|"+u.Reason)
	}
	if !reflect.DeepEqual(runner, p1) {
		t.Errorf("unsupported faults drifted:\n runner: %v\n server: %v", runner, p1)
	}
	var kinds []string
	for _, f := range server.LocalFaultCatalog().Faults {
		kinds = append(kinds, f.Kind)
	}
	for _, k := range kinds {
		if err := (faultinject.Fault{Kind: faultinject.Kind(k)}).Validate(); err != nil && strings.Contains(err.Error(), "unknown fault") {
			t.Errorf("the catalog lists %q, which the runner does not know", k)
		}
	}
}

// Settings accepts a k6 image reference, and the runner checks the same rule again: the two must agree.
func TestK6ImageRulesAreTheSameInSettingsAndTheRunner(t *testing.T) {
	if server.DefaultK6Image != loadtest.K6Image {
		t.Errorf("default image drifted: server %q, runner %q", server.DefaultK6Image, loadtest.K6Image)
	}
	for _, img := range []string{
		"grafana/k6:2.3.0", "registry.example.com:5000/team/k6:1.2.3", "grafana/k6@sha256:" + strings.Repeat("a", 64), "k6:1",
		"grafana/k6", "grafana/k6:latest", "-v/x:1", "grafana/k6:2.3.0 --privileged", "Grafana/K6:1", "a/../b:1", "x:1;rm", "", "grafana/k6:2.3.0$(id)",
	} {
		settings := server.ValidK6Image(img) == ""
		runner := loadtest.ValidImage(img) == ""
		if settings != runner {
			t.Errorf("%q: Settings accepts=%v, the runner accepts=%v", img, settings, runner)
		}
	}
	for _, bad := range []string{"grafana/k6", "grafana/k6:latest", "-v/x:1", "grafana/k6:2.3.0 --privileged", "x:1;rm"} {
		if server.ValidK6Image(bad) == "" {
			t.Errorf("%q was accepted", bad)
		}
	}
	for _, ok := range []string{"grafana/k6:2.3.0", "registry.example.com:5000/team/k6:1.2.3", "grafana/k6@sha256:" + strings.Repeat("a", 64)} {
		if why := server.ValidK6Image(ok); why != "" {
			t.Errorf("%q refused: %s", ok, why)
		}
	}
}
