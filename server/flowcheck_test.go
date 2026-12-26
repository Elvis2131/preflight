package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/server"
	"preflight/tests/openservices"
)

// flowStore assesses the three-tier template (every declared journey's network is open) and returns its store and
// version. Every service there connects to every other, so these tests are about the network.
func flowStore(t *testing.T) (*server.Store, string, int) {
	t.Helper()
	server.UseServices(t, openservices.Like)
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	tpl, err := templates.Load("three-tier-vpc")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "flow", Canvas: tpl.Canvas, Workload: &tpl.Workload})
	if err != nil {
		t.Fatal(err)
	}
	return store, "flow", resp.VersionNumber
}

func TestFlowPaths_InternetToDatabase_NoJourneyNeeded(t *testing.T) {
	store, sid, v := flowStore(t)
	got, err := store.FlowPaths(sid, server.FlowPathsRequest{VersionNumber: v, Start: "internet", End: "aws_db_instance.db"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Paths) != 1 {
		t.Fatalf("want exactly the one drawn path, got %+v", got.Paths)
	}
	p := got.Paths[0]
	if strings.Join(p.Nodes, ">") != "internet>aws_route53_record.app>aws_lb.web>aws_eks_cluster.app>aws_db_instance.db" {
		t.Fatalf("path = %v", p.Nodes)
	}
	for _, h := range p.Hops {
		isDNS := h.To == "aws_route53_record.app"
		if h.NeedsPort == isDNS {
			t.Errorf("hop %s->%s: a DNS lookup needs no port and every other hop does: %+v", h.From, h.To, h)
		}
	}
	// The template declares ports for the database and cluster hops, so those are pre-filled and say where from.
	last := p.Hops[len(p.Hops)-1]
	if last.SuggestedPort != 5432 || last.SuggestedFrom == "" {
		t.Errorf("a port a declared journey already uses should be suggested with its source: %+v", last)
	}
	if got.Provenance.Kind != core.KindDerived {
		t.Errorf("provenance = %v", got.Provenance.Kind)
	}
}

func TestFlowPaths_NoConnectionSaysSoAndNeverInvents(t *testing.T) {
	store, sid, v := flowStore(t)
	got, err := store.FlowPaths(sid, server.FlowPathsRequest{VersionNumber: v, Start: "aws_db_instance.db", End: "aws_lb.web"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Paths) != 0 || !strings.Contains(got.Reason, "No connection is drawn") {
		t.Fatalf("want an honest empty answer, got %+v", got)
	}
}

// The corporate network reaches the DNS endpoint through a VPN and a transit gateway. There are arrows, so the answer
// must not say that none is drawn.
func TestFlowPaths_AWayThroughTheNetworkIsNotCalledUndrawn(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	tpl, err := templates.Load("enterprise-aws-network")
	if err != nil {
		t.Fatal(err)
	}
	v, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "hub", Canvas: tpl.Canvas, Workload: &tpl.Workload})
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.FlowPaths("hub", server.FlowPathsRequest{VersionNumber: v.VersionNumber, Start: "external.corporate_network", End: "aws_route53_resolver_endpoint.inbound"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"only through parts of the network: aws_vpn_connection.hybrid_a, aws_ec2_transit_gateway.hub.", "was not checked"} {
		if !strings.Contains(got.Reason, want) {
			t.Errorf("reason %q does not say %q", got.Reason, want)
		}
	}
	if len(got.Paths) != 0 || strings.Contains(got.Reason, "No connection is drawn") {
		t.Errorf("got %+v", got)
	}
}

func TestFlowPaths_BadInput(t *testing.T) {
	store, sid, v := flowStore(t)
	for name, req := range map[string]server.FlowPathsRequest{
		"same":         {VersionNumber: v, Start: "aws_lb.web", End: "aws_lb.web"},
		"internet end": {VersionNumber: v, Start: "aws_lb.web", End: "internet"},
		"unknown":      {VersionNumber: v, Start: "nope", End: "aws_lb.web"},
		"no version":   {VersionNumber: 99, Start: "internet", End: "aws_lb.web"},
		"empty":        {VersionNumber: v},
	} {
		if _, err := store.FlowPaths(sid, req); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestFlowCheck_GivesTheSameVerdictADeclaredJourneyGets(t *testing.T) {
	store, sid, v := flowStore(t)
	paths, _ := store.FlowPaths(sid, server.FlowPathsRequest{VersionNumber: v, Start: "internet", End: "aws_db_instance.db"})
	ports := map[string]int{}
	for _, h := range paths.Paths[0].Hops {
		if h.NeedsPort {
			ports[h.To] = map[string]int{"aws_lb.web": 443, "aws_eks_cluster.app": 8080, "aws_db_instance.db": 5432}[h.To]
		}
	}
	got, err := store.FlowCheck(sid, server.FlowCheckRequest{VersionNumber: v, Path: paths.Paths[0].Nodes, Protocol: "tcp", Ports: ports})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Flow.Flows || got.Flow.JourneyID != server.FlowCheckJourneyID {
		t.Fatalf("the whole chain is allowed in this template: %+v", got.Flow)
	}
	// No hop is traced into the DNS record (it is a lookup), and every traced hop carries a verdict.
	for _, h := range got.Flow.Hops {
		if h.To == "aws_route53_record.app" || h.From == "aws_route53_record.app" {
			t.Errorf("the DNS record must not be traced as a network hop: %+v", h)
		}
	}
	if got.PortsProvenance.Kind != core.KindStated {
		t.Errorf("the ports are the caller's input: %v", got.PortsProvenance.Kind)
	}

	// Closing the database port on the path changes the answer; nothing is remembered from the first call.
	ports["aws_db_instance.db"] = 6379
	bad, err := store.FlowCheck(sid, server.FlowCheckRequest{VersionNumber: v, Path: paths.Paths[0].Nodes, Protocol: "tcp", Ports: ports})
	if err != nil {
		t.Fatal(err)
	}
	if bad.Flow.Flows || bad.Flow.BlockedAt != "aws_db_instance.db" {
		t.Fatalf("a port the database's security group does not allow must stop the flow there: %+v", bad.Flow)
	}
}

func TestFlowCheck_RefusesWhatItCannotAnswerHonestly(t *testing.T) {
	store, sid, v := flowStore(t)
	good := []string{"aws_lb.web", "aws_eks_cluster.app"}
	for name, req := range map[string]server.FlowCheckRequest{
		"a path the design does not draw": {VersionNumber: v, Path: []string{"aws_lb.web", "aws_db_instance.db"}, Protocol: "tcp", Ports: map[string]int{"aws_db_instance.db": 5432}},
		"a missing port":                  {VersionNumber: v, Path: good, Protocol: "tcp", Ports: map[string]int{}},
		"an out of range port":            {VersionNumber: v, Path: good, Protocol: "tcp", Ports: map[string]int{"aws_eks_cluster.app": 70000}},
		"an unknown protocol":             {VersionNumber: v, Path: good, Protocol: "icmp", Ports: map[string]int{"aws_eks_cluster.app": 8080}},
	} {
		if _, err := store.FlowCheck(sid, req); err == nil {
			t.Errorf("%s: want a refusal", name)
		}
	}
}

func TestFlowEndpoints_OverHTTP(t *testing.T) {
	store, sid, v := flowStore(t)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sessions/{id}/flow/paths", server.FlowPathsHandler(store))
	mux.HandleFunc("POST /sessions/{id}/flow/check", server.FlowCheckHandler(store))
	post := func(path, body string) (int, map[string]any) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	code, out := post("/sessions/"+sid+"/flow/paths", `{"version_number":`+itoa(v)+`,"start":"internet","end":"aws_lb.web"}`)
	if code != 200 || len(out["paths"].([]any)) != 1 {
		t.Fatalf("paths: %d %v", code, out)
	}
	code, out = post("/sessions/"+sid+"/flow/check", `{"version_number":`+itoa(v)+`,"path":["aws_lb.web","aws_eks_cluster.app"],"protocol":"tcp","ports":{"aws_eks_cluster.app":8080}}`)
	if code != 200 || out["flow"].(map[string]any)["Flows"] != true {
		t.Fatalf("check: %d %v", code, out)
	}
	if code, _ = post("/sessions/"+sid+"/flow/check", `{"version_number":`+itoa(v)+`,"path":["aws_lb.web","aws_eks_cluster.app"],"protocol":"tcp","ports":{}}`); code != 400 {
		t.Errorf("a missing port is a 400, got %d", code)
	}
	if code, _ = post("/sessions/"+sid+"/flow/paths", `{not json`); code != 400 {
		t.Errorf("bad JSON is a 400, got %d", code)
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }
