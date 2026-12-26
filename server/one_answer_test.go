package server_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/ingest"
	"preflight/server"
)

// The findings, a drawing, a trace, a checked flow, a simulation, the test of the whole design, the report and the MCP
// tools all say something about the same arrow. These tests assess every template, every golden design and a page of drawn arrows through the real
// server, and hold all of those answers against each other.

// askedDesign is one assessed design, and every way to ask about it.
type askedDesign struct {
	t         *testing.T
	store     *server.Store
	mux       *http.ServeMux
	mcp       *mcp.ClientSession
	sid       string
	version   server.StoredVersion
	arrows    []core.ReviewedConnection // the answer to every arrow
	simulated map[string]core.SimulateResponse
	report    core.Report
	eachArrow bool // the design declares a journey along each arrow
}

const arrowJourney = "arrow "

// arrowJourneys declares a journey along each arrow that says data flows, so that the simulation and the report cover it.
func arrowJourneys(ir *core.IR) []core.DeclaredJourney {
	var out []core.DeclaredJourney
	seen := map[string]bool{}
	for _, e := range ir.Edges {
		id := arrowJourney + e.From + " " + e.To
		if carriesTraffic(e) && !seen[id] {
			seen[id] = true
			out = append(out, core.DeclaredJourney{ID: id, Name: id, Criticality: "tier3", Path: []string{e.From, e.To}, Protocol: "tcp", Port: 443})
		}
	}
	return out
}

// carriesTraffic leaves out the arrows that say no data flows along them ("depends on", "contained in") and the routes
// of a route table. A trace between two such components asks what a connection between them could be, which is another
// question.
func carriesTraffic(e core.Edge) bool {
	_, isRoute := e.RawAttributes["destination_cidr"]
	return !isRoute && e.Type != core.EdgeTypeDependsOn && e.Type != core.EdgeTypeContainedIn
}

func askAbout(t *testing.T, store *server.Store, sid string, eachArrow bool) askedDesign {
	t.Helper()
	version, ok, err := store.LatestVersion(sid)
	if err != nil || !ok {
		t.Fatalf("no version of %s: %v", sid, err)
	}
	d := askedDesign{t: t, eachArrow: eachArrow, store: store, mux: http.NewServeMux(), mcp: mcpClient(t, store), sid: sid, version: version,
		arrows: core.AnswerArrows(version.IR, serviceCatalogue(t, func([]core.CatalogueService) {})), simulated: map[string]core.SimulateResponse{}}
	d.mux.HandleFunc("POST /sessions/{id}/trace", server.TraceHandler(store))
	d.mux.HandleFunc("POST /simulate", server.SimulateHandler(store))
	args := map[string]any{"session_id": sid, "version_number": version.VersionNumber, "faults": []any{}}
	var http, tool core.SimulateResponse
	d.post("/simulate", args, &http)
	d.call("simulate", args, &tool)
	d.simulated["simulate over HTTP"], d.simulated["simulate over MCP"] = http, tool
	if d.report, err = server.GetReport(store, sid, version.VersionNumber); err != nil {
		t.Fatal(err)
	}
	return d
}

func (d askedDesign) post(path string, body, out any) {
	d.t.Helper()
	b, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	d.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b)))
	if rec.Code != http.StatusOK {
		d.t.Fatalf("%s %s: %d %s", path, b, rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
		d.t.Fatal(err)
	}
}

func (d askedDesign) call(tool string, args map[string]any, out any) {
	d.t.Helper()
	res, err := d.mcp.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil || res.IsError {
		d.t.Fatalf("%s: %v %+v", tool, err, res)
	}
	if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), out); err != nil {
		d.t.Fatal(err)
	}
}

// flows is every declared journey's answer, from each place that gives one.
func (d askedDesign) flows() map[string][]core.JourneyFlowResult {
	out := map[string][]core.JourneyFlowResult{"report": d.report.Traffic.Flows}
	for where, s := range d.simulated {
		out[where] = s.FlowDetail
	}
	return out
}

func statusFor(v core.ConnectionVerdict) string {
	return map[core.ConnectionVerdict]string{core.ConnectionPossible: "satisfied", core.ConnectionNoDocumentedPath: "no_documented_path",
		core.ConnectionNotSupported: "unsatisfied", core.ConnectionNotAssessable: "not_assessable", core.ConnectionNotTraffic: "not_checked_as_traffic"}[v]
}

// compare holds every answer about every arrow and every journey against each other. It returns how many arrows got each
// verdict in every place.
func (d askedDesign) compare(name string) map[core.ConnectionVerdict]int {
	t := d.t
	t.Helper()
	nodes := map[string]core.Node{}
	for _, n := range d.version.IR.Nodes {
		nodes[n.ID] = n
	}
	seen := map[core.ConnectionVerdict]int{}
	say := func(c core.ConnectionCheck) string { return asJSON(t, c) }

	// What the findings say about each arrow, by its place in the design.
	inFindings := map[string]core.ConnectionStatus{}
	for _, c := range d.version.Scorecard.Connections {
		inFindings[c.FindingID] = c
	}
	byID := map[string]core.Finding{}
	for _, f := range d.version.Findings {
		byID[f.ID] = f
	}
	inReport := map[string]core.Finding{}
	for _, f := range d.report.FailureModes.Findings {
		inReport[f.ID] = f
	}

	rank := []core.ConnectionVerdict{core.ConnectionNotTraffic, core.ConnectionNotSupported, core.ConnectionNoDocumentedPath, core.ConnectionNotAssessable, core.ConnectionPossible}
	best := map[[2]string][]core.ConnectionCheck{} // of the arrows between two components: the traffic may use any of them
	for i, a := range d.arrows {
		e := d.version.IR.Edges[i]
		c, listed := inFindings[core.ConnectionFindingPrefix+a.ID]
		switch {
		case listed:
			if c.Status != statusFor(a.Check.Verdict) || c.Reason != a.Check.Reason || c.From != a.Status().From || c.To != a.Status().To {
				t.Errorf("%s, %s: the findings say %s (%s), the arrow says %s (%s)", name, a.ID, c.Status, c.Reason, a.Check.Verdict, a.Check.Reason)
			}
		case a.Check.Verdict == core.ConnectionNotTraffic || len(a.Reaches) > 0: // nothing to judge, or a journey says who talks to whom
		default:
			t.Errorf("%s, %s: the findings leave out an arrow that is %s", name, a.ID, a.Check.Verdict)
		}
		for where, findings := range map[string]map[string]core.Finding{"findings": byID, "report": inReport} {
			f, isProblem := findings[core.ConnectionFindingPrefix+a.ID]
			if bad := a.Check.Verdict == core.ConnectionNoDocumentedPath || a.Check.Verdict == core.ConnectionNotSupported; bad != isProblem {
				t.Errorf("%s, %s is %s, and a problem in the %s is %v", name, a.ID, a.Check.Verdict, where, isProblem)
			} else if bad && (f.Outcome.Value != statusFor(a.Check.Verdict) || f.Dimensions.Gap != a.Check.Reason) {
				t.Errorf("%s, %s: the %s say %v (%s), want %s (%s)", name, a.ID, where, f.Outcome.Value, f.Dimensions.Gap, a.Check.Verdict, a.Check.Reason)
			}
		}
		if carriesTraffic(e) {
			pair := [2]string{a.From, a.To}
			better := -1
			if b := best[pair]; len(b) > 0 {
				better = slices.Index(rank, b[0].Verdict)
			}
			switch r := slices.Index(rank, a.Check.Verdict); {
			case r > better:
				best[pair] = []core.ConnectionCheck{a.Check}
			case r == better:
				best[pair] = append(best[pair], a.Check)
			}
		}
	}

	journey := map[string]map[string]core.JourneyFlowResult{}
	for where, flows := range d.flows() {
		journey[where] = map[string]core.JourneyFlowResult{}
		for _, f := range flows {
			journey[where][f.JourneyID] = f
		}
	}
	for pair, equals := range best {
		want := equals[0]
		from, to := pair[0], pair[1]
		_, fromOK := nodes[from]
		_, toOK := nodes[to]
		ask := map[string]any{"session_id": d.sid, "version_number": d.version.VersionNumber, "source": from, "destination": to, "protocol": "tcp", "port": 443}
		var overHTTP, overMCP core.Trace
		d.post("/sessions/"+d.sid+"/trace", ask, &overHTTP)
		d.call("trace", ask, &overMCP)
		got := map[string]*core.ConnectionCheck{"trace over HTTP": overHTTP.Connection, "trace over MCP": overMCP.Connection}
		for where, flows := range journey {
			f, ok := flows[arrowJourney+from+" "+to]
			if !ok && !d.eachArrow {
				continue
			}
			if !ok || len(f.Hops) == 0 {
				t.Errorf("%s, %s to %s: no hop in the %s", name, from, to, where)
				continue
			}
			got[where] = f.Hops[0].Connection
		}
		flow, err := d.store.FlowCheck(d.sid, server.FlowCheckRequest{VersionNumber: d.version.VersionNumber, Path: []string{from, to}, Protocol: "tcp", Ports: map[string]int{to: 443}})
		if err == nil && len(flow.Flow.Hops) > 0 {
			got["checked flow"] = flow.Flow.Hops[0].Connection
		} else if err != nil && !strings.Contains(err.Error(), "draw") && !strings.Contains(err.Error(), "component") {
			t.Errorf("%s, %s to %s: %v", name, from, to, err)
		}
		// Two arrows with equally good answers for different purposes: every place has to pick the same one.
		if first := got["trace over HTTP"]; first != nil && slices.ContainsFunc(equals, func(c core.ConnectionCheck) bool { return say(c) == say(*first) }) {
			want = *first
		}
		for where, check := range got {
			switch {
			case !fromOK || !toOK:
				if check != nil || want.Verdict != core.ConnectionNotAssessable {
					t.Errorf("%s, %s to %s: one of them is not in the design, and the %s says %+v", name, from, to, where, check)
				}
			case check == nil:
				t.Errorf("%s, %s to %s: the %s says nothing about the connection, want %s", name, from, to, where, want.Verdict)
			case say(*check) != say(want):
				t.Errorf("%s, %s to %s: the %s and the findings differ\n got %s\nwant %s", name, from, to, where, say(*check), say(want))
			}
		}
		seen[want.Verdict]++
	}

	// Every step of every journey, and every connection the findings took from one.
	inJourneys := map[[2]string]string{}
	// An arrow into a part of the network cannot be judged on its own. The findings leave it out when a journey already
	// says which service each thing behind it is for, so there the findings say more than the arrow does.
	leadsOn := map[[2]string]bool{}
	for _, a := range d.arrows {
		leadsOn[[2]string{a.From, a.To}] = len(a.Reaches) > 0 && !slices.ContainsFunc(a.Reaches, func(to string) bool {
			return !slices.ContainsFunc(d.version.Scorecard.Connections, func(c core.ConnectionStatus) bool { return c.From == a.From && c.To == to })
		})
	}
	for where, flows := range d.flows() {
		for _, f := range flows {
			for _, h := range f.Hops {
				if h.Connection == nil || h.Connection.Verdict == core.ConnectionNotTraffic {
					continue
				}
				pair := [2]string{h.From, h.To}
				if h.ConnectionFrom != "" {
					pair = [2]string{h.ConnectionFrom, h.ConnectionTo}
				}
				inJourneys[pair] = statusFor(h.Connection.Verdict)
				// A pair with several arrows has one line for each: the hop has the best of them.
				var said []string
				for _, c := range d.version.Scorecard.Connections {
					if c.From == pair[0] && c.To == pair[1] {
						said = append(said, c.Status+" "+c.Reason)
					}
				}
				if len(said) == 0 && leadsOn[pair] {
					continue
				}
				if want := statusFor(h.Connection.Verdict) + " " + h.Connection.Reason; !slices.Contains(said, want) {
					t.Errorf("%s, journey %s, %s to %s: the %s says %q, the findings %q", name, f.JourneyID, pair[0], pair[1], where, want, said)
				}
			}
		}
	}
	for _, c := range d.version.Scorecard.Connections {
		pair := [2]string{c.From, c.To}
		if _, met := inJourneys[pair]; met || c.EdgeID != "" || !strings.Contains(c.FindingID, "->") {
			continue
		}
		_, fromOK := nodes[c.From]
		_, toOK := nodes[c.To]
		var tr core.Trace
		d.post("/sessions/"+d.sid+"/trace", map[string]any{"version_number": d.version.VersionNumber, "source": c.From, "destination": c.To, "protocol": "tcp", "port": 443}, &tr)
		switch {
		case !fromOK || !toOK:
			if tr.Connection != nil || c.Status != "not_assessable" {
				t.Errorf("%s: %s to %s is %s, and the trace says %+v", name, c.From, c.To, c.Status, tr.Connection)
			}
		case tr.Connection == nil || statusFor(tr.Connection.Verdict) != c.Status || tr.Connection.Reason != c.Reason:
			t.Errorf("%s: the findings took %s to %s from a journey and say %s (%s), the trace says %+v", name, c.From, c.To, c.Status, c.Reason, tr.Connection)
		}
	}
	return seen
}

// whileDrawing holds the answers POST /canvas/derive gives against the assessed ones.
func (d askedDesign) whileDrawing(name string, doc core.CanvasDocument) {
	d.t.Helper()
	var got []string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /canvas/derive", server.DeriveCanvasHandler(d.store))
	drawing := d
	drawing.mux = mux
	var resp server.DeriveResponse
	drawing.post("/canvas/derive", server.DeriveRequest{Canvas: doc, SessionID: d.sid}, &resp)
	for _, c := range resp.Connections {
		got = append(got, c.EdgeID+" "+c.From+" "+c.To+" "+asJSON(d.t, c.Check))
	}
	var want []string
	for _, a := range d.arrows[:len(doc.Edges)] {
		want = append(want, a.EdgeID+" "+a.From+" "+a.To+" "+asJSON(d.t, a.Check))
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		d.t.Errorf("%s: drawing says\n%s\nassessing says\n%s", name, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// startOf is how the reason of an answer has to start: "Blocked" is only said of what the design itself stops. It may
// name the network ACL or the subnet where that was, so only the start is fixed.
func startOf(status core.HopStatus, to string) string {
	return map[core.HopStatus]string{core.HopWorks: "Allowed: ", core.HopBlocked: "Blocked at ", core.HopNoDocumentedWay: "No documented way to " + to + ": ",
		core.HopNotSupported: "Not supported: ", core.HopCouldNotCheck: "Couldn't check ", core.HopNetworkNotChecked: "Couldn't check "}[status]
}

// hopStatusOf is the status of a step that did not get through, from what a journey records of it.
func hopStatusOf(notAssessable bool, step string, check *core.ConnectionCheck) core.HopStatus {
	switch {
	case notAssessable:
		return core.HopCouldNotCheck
	case step == "connection_documented" && check.Verdict == core.ConnectionNoDocumentedPath:
		return core.HopNoDocumentedWay
	case step == "connection_documented":
		return core.HopNotSupported
	}
	return core.HopBlocked
}

// reasonsFit checks that every reason starts with what its status says: in the traces, in every journey, in the test of
// the whole design and in what a simulation and the report say about them.
func (d askedDesign) reasonsFit(name string, tested server.DesignTestResponse) {
	t := d.t
	t.Helper()
	fits := func(where, reason, to string, status core.HopStatus) {
		if !strings.HasPrefix(reason, startOf(status, to)) {
			t.Errorf("%s, %s: the answer is %s, and it reads %q, want it to start with %q", name, where, status, reason, startOf(status, to))
		}
	}
	for _, c := range tested.Connections {
		to := c.To
		if c.Call != nil { // the answer is about the call, and names the service it goes to
			to = c.Call.To
		}
		fits("the test of "+c.EdgeID, c.Reason, to, c.Status)
	}
	calledThrough := map[string]string{}
	for _, a := range d.arrows {
		if a.Call != nil {
			calledThrough[a.From+">"+a.To] = a.Call.To
		}
	}
	for i, p := range tested.Paths {
		if p.Status != core.HopWorks {
			fits(fmt.Sprintf("tested path %d", i), p.Reason, p.StoppedAt, p.Status)
		}
	}
	flows := d.flows()
	flows["test of the design"] = tested.Journeys
	for where, list := range flows {
		for _, f := range list {
			where := where + ", journey " + f.JourneyID
			said := f.Flows
			for _, h := range f.Hops {
				if !h.Allowed {
					status := hopStatusOf(h.NotAssessable, h.Step, h.Connection)
					fits(where, h.Reason, cmp.Or(calledThrough[h.From+">"+h.To], h.To), status)
					said = said || f.BlockedReason == h.Reason && f.NotAssessable == h.NotAssessable
				}
			}
			if !said {
				t.Errorf("%s, %s: it stops for a reason none of its steps gives: %q", name, where, f.BlockedReason)
			}
		}
	}
	for where, s := range d.simulated {
		for _, j := range s.Baseline.Journeys {
			for _, f := range s.FlowDetail {
				if f.JourneyID == j.JourneyID && !f.Flows && j.BaselineReason != f.BlockedReason {
					t.Errorf("%s, %s: journey %s stopped before the fault with %q, and flows end with %q", name, where, j.JourneyID, j.BaselineReason, f.BlockedReason)
				}
			}
		}
	}
	for _, text := range []string{asJSON(t, d.version.Findings), asJSON(t, d.report), asJSON(t, tested), asJSON(t, d.simulated)} {
		if strings.Contains(text, "Could not be checked at ") || strings.Contains(text, "Blocked at : ") {
			t.Errorf("%s: a reason is still worded another way: %s", name, text)
		}
	}
}

// testedWhole holds the answers of the test of the whole design, over HTTP and over MCP, against the assessed ones. It
// returns how many arrows it compared.
func (d askedDesign) testedWhole(name string, doc core.CanvasDocument) int {
	t := d.t
	t.Helper()
	d.mux.HandleFunc("POST /sessions/{id}/test", server.DesignTestHandler(d.store))
	doc.Nodes = slices.Clone(doc.Nodes)
	for i := range doc.Nodes {
		doc.Nodes[i].Label = doc.Nodes[i].ID // the test calls a component by its label, every other answer by its ID
	}
	var overHTTP, overMCP server.DesignTestResponse
	d.post("/sessions/"+d.sid+"/test", map[string]any{"canvas": doc}, &overHTTP)
	d.call("test_design", map[string]any{"session_id": d.sid, "canvas": doc}, &overMCP)
	overMCP.VersionNumber, overMCP.ReusedVersion = overHTTP.VersionNumber, overHTTP.ReusedVersion
	if asJSON(t, overHTTP) != asJSON(t, overMCP) {
		t.Errorf("%s: the test of the design says one thing over HTTP and another over MCP\n%s\n%s", name, asJSON(t, overHTTP), asJSON(t, overMCP))
	}

	type arrow struct{ id, from, to, purpose string }
	tested := map[arrow][]core.CheckedConnection{}
	for _, c := range overHTTP.Connections {
		key := arrow{c.EdgeID, c.From, c.To, string(c.Purpose)}
		tested[key] = append(tested[key], c)
	}
	leftOut := map[arrow]bool{}
	for _, a := range overHTTP.NotCheckedAsTraffic {
		leftOut[arrow{a.EdgeID, a.From, a.To, ""}] = true
	}
	status := map[core.ConnectionVerdict][]core.HopStatus{
		core.ConnectionPossible:         {core.HopWorks, core.HopNetworkNotChecked, core.HopBlocked, core.HopCouldNotCheck},
		core.ConnectionNoDocumentedPath: {core.HopNoDocumentedWay}, core.ConnectionNotSupported: {core.HopNotSupported},
		core.ConnectionNotAssessable: {core.HopCouldNotCheck, core.HopBlocked}, core.ConnectionNotTraffic: {core.HopCouldNotCheck, core.HopBlocked},
	}
	nodes, copies := map[string]core.Node{}, map[string]int{}
	for _, n := range d.version.IR.Nodes {
		nodes[n.ID] = n
		copies[n.ID]++
	}
	pairs := map[[2]string]int{}
	for i, a := range d.arrows[:len(doc.Edges)] {
		if carriesTraffic(d.version.IR.Edges[i]) {
			pairs[[2]string{a.From, a.To}]++
		}
	}
	compared := 0
	for i, a := range d.arrows[:len(doc.Edges)] {
		e := d.version.IR.Edges[i]
		key := arrow{e.ID, a.From, a.To, string(e.Purpose)}
		got := tested[key]
		if len(got) == 0 {
			switch {
			case !carriesTraffic(e), a.Check.Verdict == core.ConnectionNotTraffic:
			case nodes[a.To].RawAttributes["network_role"] == core.NetworkRoleNameResolution, // nothing is sent to a name
				nodes[a.From].RawAttributes["network_role"] == core.NetworkRoleNameResolution && a.Check.Verdict == core.ConnectionPossible: // nor by one
				if pairs[[2]string{a.From, a.To}] == 1 && !leftOut[arrow{e.ID, a.From, a.To, ""}] {
					t.Errorf("%s, %s: the test of the design neither checks it nor says that it did not", name, a.ID)
				}
			default:
				t.Errorf("%s, %s is %s, and the test of the design leaves it out", name, a.ID, a.Check.Verdict)
			}
			continue
		}
		compared++
		if copies[a.From] > 1 || copies[a.To] > 1 {
			if got[0].Status != core.HopCouldNotCheck || a.Check.Verdict != core.ConnectionNotAssessable {
				t.Errorf("%s, %s goes to one of two components with the same ID: the test says %s, the findings %s", name, a.ID, got[0].Status, a.Check.Verdict)
			}
			continue
		}
		if !slices.ContainsFunc(got, func(c core.CheckedConnection) bool {
			if c.Check == nil { // one of the two is not in the design
				return c.Status == core.HopCouldNotCheck && a.Check.Verdict == core.ConnectionNotAssessable
			}
			return asJSON(t, *c.Check) == asJSON(t, a.Check) && slices.Contains(status[a.Check.Verdict], c.Status)
		}) {
			t.Errorf("%s, %s: the test of the design says %s, the findings %s", name, a.ID, asJSON(t, got[0]), asJSON(t, a.Check))
		}

		// What the network says, on the port the test used.
		c := got[0]
		if pairs[[2]string{a.From, a.To}] > 1 || c.Check == nil || c.Port == nil || c.Port.Number == 0 {
			continue
		}
		var tr core.Trace
		d.post("/sessions/"+d.sid+"/trace", map[string]any{"version_number": d.version.VersionNumber, "source": a.From, "destination": a.To, "protocol": c.Port.Protocol, "port": c.Port.Number}, &tr)
		if tr.Network != c.Network.Answer || tr.NetworkStep != c.Network.Step || (c.Port.Source == core.PortStated && (tr.NetworkReason != c.Network.Reason || tr.Concise != c.Reason)) {
			t.Errorf("%s, %s: the test of the design says %s, %+v, the trace %s, %s at %q (%s)", name, a.ID, c.Reason, c.Network, tr.Concise, tr.Network, tr.NetworkStep, tr.NetworkReason)
		}
	}
	d.reasonsFit(name, overHTTP)
	if overHTTP.Status == core.DesignAllWork && slices.ContainsFunc(d.version.Scorecard.Connections, func(c core.ConnectionStatus) bool { return c.Status != "satisfied" }) {
		t.Errorf("%s: the test of the design passes it, and the findings name a connection that is not fine", name)
	}
	for where, flows := range d.flows() {
		if asJSON(t, overHTTP.Journeys) != asJSON(t, append([]core.JourneyFlowResult{}, flows...)) {
			t.Errorf("%s: the journeys in the test of the design are not those of the %s", name, where)
		}
	}
	return compared
}

// compareDrawn assesses a drawing as it is, and again with a journey along each arrow, and compares all the answers.
func compareDrawn(t *testing.T, doc core.CanvasDocument, w core.Workload) map[core.ConnectionVerdict]int {
	t.Helper()
	var seen map[core.ConnectionVerdict]int
	declared := w.Journeys
	for name, journeys := range map[string][]core.DeclaredJourney{"as it is": nil, "a journey for each arrow": arrowJourneys(ingest.DeriveCanvasIR(doc, allMappings(t)))} {
		store := memoryStore(t)
		w.Journeys = append(slices.Clone(declared), journeys...)
		if _, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "s", Canvas: doc, Workload: &w}); err != nil {
			t.Fatal(err)
		}
		d := askAbout(t, store, "s", journeys != nil)
		seen = d.compare(name)
		d.whileDrawing(name, doc)
		if n := d.testedWhole(name, doc); n == 0 {
			t.Errorf("%s: the test of the design checked no arrow", name)
		}
	}
	return seen
}

func TestOneAnswer_EveryTemplateAndGoldenDesign(t *testing.T) {
	t.Parallel()
	ids, err := templates.IDs()
	if err != nil {
		t.Fatal(err)
	}
	registry := allMappings(t)
	for _, id := range ids {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			tpl, err := templates.Load(id)
			if err != nil {
				t.Fatal(err)
			}
			seen := compareDrawn(t, tpl.Canvas, tpl.Workload)
			if len(seen) == 0 || seen[core.ConnectionNoDocumentedPath]+seen[core.ConnectionNotSupported] > 0 {
				t.Errorf("answers %v: want some, and no connection that does not work", seen)
			}
		})
	}
	golden, err := ingest.LoadWorkload("../golden/workload.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"aws", "aws-broken", "azure", "azure-broken"} {
		t.Run(dir, func(t *testing.T) {
			res, err := ingest.Ingest("../golden/"+dir, registry, 1)
			if err != nil || res.IR == nil {
				t.Fatal(err)
			}
			for name, journeys := range map[string][]core.DeclaredJourney{"as shipped": nil, "a journey for each arrow": arrowJourneys(res.IR)} {
				w := golden
				w.Journeys = append(slices.Clone(w.Journeys), journeys...)
				path := filepath.Join(t.TempDir(), "workload.yaml")
				if err := os.WriteFile(path, []byte(asJSON(t, w)), 0o600); err != nil {
					t.Fatal(err)
				}
				store := memoryStore(t)
				if _, err := server.Assess(store, server.AssessRequest{SessionID: "s", BundleDir: "../golden/" + dir, WorkloadPath: path}); err != nil {
					t.Fatal(err)
				}
				seen := askAbout(t, store, "s", journeys != nil).compare(name)
				if seen[core.ConnectionNoDocumentedPath]+seen[core.ConnectionNotSupported] > 0 {
					t.Errorf("a golden design has a connection that does not work: %v", seen)
				}
			}
		})
	}
}

// A page of arrows between real services, and journeys through the parts of the network and the names on it.
func TestOneAnswer_DrawnArrows(t *testing.T) {
	t.Parallel()
	service := func(id string, kind core.NodeType, serviceID string, settings map[string]string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: kind, Label: id, Capability: map[string]string{}, ServiceID: serviceID, ServiceSettings: settings}
	}
	balancer := func(id, kind string) core.CanvasNode {
		n := service(id, core.NodeTypeLoadBalancer, "aws_lb", nil)
		n.Sizing = map[string]string{"load_balancer_type": kind}
		return n
	}
	nodes := []core.CanvasNode{
		service("fn", core.NodeTypeCompute, "aws_lambda_function", nil), service("ec2", core.NodeTypeCompute, "aws_instance", nil),
		service("eks", core.NodeTypeContainerWorkload, "aws_eks_cluster", nil), service("nameless", core.NodeTypeCompute, "", nil),
		service("pg", core.NodeTypeManagedDatabase, "aws_db_instance", map[string]string{"engine": "postgres"}),
		service("pg2", core.NodeTypeManagedDatabase, "aws_db_instance", map[string]string{"engine": "postgres"}),
		service("mysql", core.NodeTypeManagedDatabase, "aws_db_instance", map[string]string{"engine": "mysql"}),
		service("anydb", core.NodeTypeManagedDatabase, "aws_db_instance", nil),
		service("table", core.NodeTypeManagedDatabase, "aws_dynamodb_table", nil), service("table2", core.NodeTypeManagedDatabase, "aws_dynamodb_table", nil),
		service("redis", core.NodeTypeCache, "aws_elasticache_replication_group", nil), service("queue", core.NodeTypeQueueStream, "aws_sqs_queue", nil),
		service("topic", core.NodeTypeQueueStream, "aws_sns_topic", nil), service("bucket", core.NodeTypeObjectStore, "aws_s3_bucket", nil),
		service("unread", core.NodeTypeExternalDependency, "aws_service:chime", nil), service("users", core.NodeTypeIdentity, "aws_cognito_user_pool", nil),
		service("role", core.NodeTypeIdentity, "aws_iam_role", nil), service("name", core.NodeTypeDNS, "aws_route53_record", nil),
		service("hub", core.NodeTypeNetworkBoundary, "aws_ec2_transit_gateway", nil), service("hub2", core.NodeTypeNetworkBoundary, "aws_ec2_transit_gateway", nil),
		service("firewall", core.NodeTypeNetworkBoundary, "aws_wafv2_web_acl", nil), balancer("alb", "application"), balancer("nlb", "network"),
	}
	const possible, amber, red, unknown, none = core.ConnectionPossible, core.ConnectionNoDocumentedPath, core.ConnectionNotSupported, core.ConnectionNotAssessable, core.ConnectionNotTraffic
	flows, uses, copies, signs := core.EdgeTypeRoutesTo, core.EdgeTypeReadsWrites, core.EdgeTypeReplicatesTo, core.EdgeTypeAuthenticatesVia
	arrows := []struct { // with the answer a person expects
		from    string
		kind    core.EdgeType
		to      string
		purpose core.ConnectionPurpose
		want    core.ConnectionVerdict
	}{
		{"fn", uses, "table", "", possible}, {"fn", uses, "table2", core.PurposeAdministration, possible}, {"fn", flows, "queue", core.PurposeEvent, possible},
		{"queue", flows, "fn", "", possible}, {"table", flows, "fn", core.PurposeEvent, possible}, {"bucket", flows, "fn", "", possible},
		{"topic", flows, "queue", "", possible}, {"alb", flows, "fn", "", possible}, {"alb", flows, "ec2", "", possible}, {"alb", flows, "eks", "", possible},
		{"alb", flows, "bucket", core.PurposeLogOrExport, possible}, {"nlb", flows, "queue", core.PurposeEvent, possible}, // its own logs and events
		{"ec2", uses, "pg", "", possible}, {"eks", uses, "redis", "", possible}, {"eks", uses, "mysql", core.PurposeRequest, possible},
		{"mysql", copies, "pg", "", amber}, {"pg", copies, "pg2", "", possible}, {"name", flows, "alb", "", possible},
		{"pg", uses, "table", "", amber}, {"mysql", uses, "table", "", amber}, {"mysql", flows, "queue", core.PurposeEvent, possible}, {"mysql", copies, "queue", "", amber}, {"anydb", uses, "table2", "", amber},
		{"nlb", flows, "fn", "", red}, {"mysql", flows, "fn", "", amber}, {"anydb", flows, "fn", "", unknown},
		{"fn", flows, "unread", "", unknown}, {"nameless", uses, "table", "", unknown}, {"fn", flows, "not-drawn-yet", "", unknown}, {"fn", "flies_to", "bucket", "", unknown},
		{"pg2", flows, "hub", "", unknown}, {"hub", flows, "table2", "", none}, {"fn", flows, "hub2", "", none}, {"fn", signs, "role", "", none}, {"fn", signs, "users", "", none},
		{"fn", core.EdgeTypeDependsOn, "pg", "", none}, {"fn", core.EdgeTypeDependsOn, "table", "", none},
		{"pg", flows, "queue", core.PurposeRequest, amber}, {"pg", flows, "queue", core.PurposeLogOrExport, amber}, // two arrows between the same two
		{"pg2", flows, "queue", "", amber}, {"pg", flows, "table2", "", amber}, {"pg", flows, "table2", core.PurposeEvent, possible}, // documented only for a purpose somebody has to state
		{"fn", signs, "topic", "", none}, {"fn", flows, "topic", "", possible}, {"fn", flows, "bucket", "", possible}, // beside a better one
		{"fn", flows, "name", "", possible}, {"mysql", flows, "name", "", unknown}, // a name is looked up, and nothing is sent to it
		{"firewall", flows, "nothing-there", "", unknown},
	}
	network := func(id, serviceID, zone, cidr string) core.CanvasNode {
		n := service(id, core.NodeTypeNetworkBoundary, serviceID, nil)
		n.AvailabilityZone, n.CIDRBlock = zone, cidr
		return n
	}
	nodes = append(nodes, network("vpc", "aws_vpc", "", "10.0.0.0/16"), network("subnet_a", "aws_subnet", "eu-west-1a", "10.0.0.0/24"), network("subnet_b", "aws_subnet", "eu-west-1b", "10.0.1.0/24"))
	doc := core.CanvasDocument{Nodes: nodes}
	want := map[string]core.ConnectionVerdict{}
	for _, in := range [][2]string{{"subnet_a", "vpc"}, {"subnet_b", "vpc"}, {"alb", "subnet_a"}, {"alb", "subnet_b"}, {"ec2", "subnet_a"}, {"pg", "subnet_a"}, {"pg", "subnet_b"}} {
		id := in[0] + " in " + in[1]
		want[id] = none
		doc.Edges = append(doc.Edges, core.CanvasEdge{ID: id, Type: core.EdgeTypeContainedIn, From: in[0], To: in[1]})
	}
	for i, a := range arrows {
		id := fmt.Sprintf("a%02d %s to %s", i, a.from, a.to)
		want[id] = a.want
		doc.Edges = append(doc.Edges, core.CanvasEdge{ID: id, Type: a.kind, From: a.from, To: a.to, Purpose: a.purpose})
	}
	for _, a := range core.AnswerArrows(ingest.DeriveCanvasIR(doc, allMappings(t)), serviceCatalogue(t, func([]core.CatalogueService) {})) {
		if a.Check.Verdict != want[a.EdgeID] {
			t.Errorf("%s is %s (%s), want %s", a.EdgeID, a.Check.Verdict, a.Check.Reason, want[a.EdgeID])
		}
	}

	w := baseInlineWorkload(nil)
	for i, path := range [][]string{
		{"internet", "name", "alb", "ec2", "pg"}, {"mysql", "hub", "table"}, {"pg", "hub", "table"}, {"mysql", "name", "table"}, {"fn", "hub2|hub", "table|queue"},
		{"alb", "ec2|eks", "pg|mysql", "table"}, {"pg", "bucket"}, {"nlb", "hub", "hub2", "fn"}, {"queue", "hub", "fn"}, {"bucket", "hub2", "fn"},
		{"fn", "nowhere", "table"}, {"nameless", "hub", "nameless2"}, {"fn", "name"}, {"hub", "table"}, {"fn", "users", "table"}, {"fn", "role", "table2"},
	} {
		w.Journeys = append(w.Journeys, core.DeclaredJourney{ID: fmt.Sprintf("j%02d", i), Name: strings.Join(path, " "), Criticality: "tier1", Path: path, Protocol: "tcp", Port: 443})
	}
	seen := compareDrawn(t, doc, w)
	t.Logf("compared %v", seen)
	for _, v := range []core.ConnectionVerdict{possible, amber, red, unknown, none} {
		if seen[v] == 0 {
			t.Errorf("no arrow that is %s was compared: %v", v, seen)
		}
	}
	if n := seen[possible] + seen[amber] + seen[red] + seen[unknown]; n < 20 {
		t.Errorf("only %d judged arrows were compared", n)
	}
}

// Calls that are drawn through a private endpoint: each of the two arrows has the answer of the call, wherever it is asked.
func TestOneAnswer_CallsDrawnThroughAnEndpoint(t *testing.T) {
	t.Parallel()
	doc := smallNetwork()
	for _, n := range []struct{ id, service, kind string }{{"s3", "s3", "Gateway"}, {"sqs", "sqs", "Interface"}, {"wrong", "sqs", "Interface"}, {"many", "s3", "Gateway"}, {"half", "s3", "Gateway"}, {"loop", "s3", "Gateway"}, {"unnamed", "", ""}, {"other", "com.amazonaws.vpce.eu-west-1.vpce-svc-0", "Interface"}} {
		doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: n.id, Type: core.NodeTypeNetworkBoundary, Label: n.id, ServiceID: "aws_vpc_endpoint", ServiceSettings: map[string]string{"service_name": n.service, "vpc_endpoint_type": n.kind}})
	}
	doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: "balancer", Type: core.NodeTypeLoadBalancer, Label: "balancer", ServiceID: "aws_lb", Sizing: map[string]string{"load_balancer_type": "application"}},
		core.CanvasNode{ID: "archive", Type: core.NodeTypeObjectStore, Label: "archive", ServiceID: "aws_s3_bucket"},
		core.CanvasNode{ID: "pg", Type: core.NodeTypeManagedDatabase, Label: "pg", ServiceID: "aws_db_instance", ServiceSettings: map[string]string{"engine": "postgres"}})
	for i := range doc.Nodes {
		doc.Nodes[i].Capability = map[string]string{}
	}
	link(&doc, core.EdgeTypeContainedIn, "balancer", "public_a", "balancer", "public_b", "sqs", "private_a", "wrong", "private_a", "s3", "vpc")
	link(&doc, core.EdgeTypeDependsOn, "s3", "rt_private")
	link(&doc, core.EdgeTypeRoutesTo, "balancer", "orders", "orders", "s3", "s3", "bucket", "orders", "bucket", // drawn twice
		"mail", "sqs", "sqs", "queue", "pg", "sqs", // one the provider documents nothing about
		"mail", "wrong", "wrong", "archive", "orders", "many", "mail", "many", "many", "bucket", "many", "archive", "many", "queue", "mail", "half", "mail", "other", "other", "table",
		"orders", "loop", "loop", "orders", "orders", "unnamed", "unnamed", "table")
	w := baseInlineWorkload(nil)
	for i, path := range [][]string{{"mail", "sqs", "queue"}, {"mail", "queue"}, {"orders", "s3", "bucket"}, {"mail", "wrong", "archive"}} {
		w.Journeys = append(w.Journeys, core.DeclaredJourney{ID: fmt.Sprintf("j%02d", i), Name: strings.Join(path, " "), Criticality: "tier1", Path: path, Protocol: "tcp", Port: 443})
	}
	seen := compareDrawn(t, doc, w)
	for _, v := range []core.ConnectionVerdict{core.ConnectionPossible, core.ConnectionNoDocumentedPath, core.ConnectionNotAssessable} {
		if seen[v] == 0 {
			t.Errorf("no arrow that is %s was compared: %v", v, seen)
		}
	}
}

// Two components with one ID, and two arrows with one ID: nobody can tell which is meant, and every answer says so.
func TestOneAnswer_SharedIDs(t *testing.T) {
	node := func(id string, kind core.NodeType, serviceID string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: kind, Label: id, Capability: map[string]string{}, ServiceID: serviceID}
	}
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{node("fn", core.NodeTypeCompute, "aws_lambda_function"), node("lb", core.NodeTypeLoadBalancer, "aws_lb"),
			node("store", core.NodeTypeManagedDatabase, "aws_dynamodb_table"), node("store", core.NodeTypeManagedDatabase, "aws_db_instance"), node("queue", core.NodeTypeQueueStream, "aws_sqs_queue")},
		Edges: []core.CanvasEdge{{ID: "e", Type: core.EdgeTypeReadsWrites, From: "fn", To: "store"}, {ID: "e", Type: core.EdgeTypeRoutesTo, From: "fn", To: "queue"}, {ID: "f", Type: core.EdgeTypeRoutesTo, From: "lb", To: "fn"}},
	}
	seen := compareDrawn(t, doc, baseInlineWorkload(nil))
	if seen[core.ConnectionNotAssessable] == 0 || seen[core.ConnectionPossible] == 0 {
		t.Errorf("answers %v, want one nobody can give and one documented", seen)
	}
}
