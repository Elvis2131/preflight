package server_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/ingest"
	"preflight/server"
)

// Services with a reviewed record, so these tests need no invented catalogue.
var drawnServices = map[string]core.CanvasNode{
	"fn":       {Type: core.NodeTypeCompute, ServiceID: "aws_lambda_function"},
	"queue":    {Type: core.NodeTypeQueueStream, ServiceID: "aws_sqs_queue"},
	"table":    {Type: core.NodeTypeManagedDatabase, ServiceID: "aws_dynamodb_table"},
	"db":       {Type: core.NodeTypeManagedDatabase, ServiceID: "aws_db_instance", ServiceSettings: map[string]string{"engine": "mysql"}},
	"replica":  {Type: core.NodeTypeManagedDatabase, ServiceID: "aws_db_instance", ServiceSettings: map[string]string{"engine": "mysql"}},
	"copy":     {Type: core.NodeTypeManagedDatabase, ServiceID: "aws_dynamodb_table"},
	"oracle":   {Type: core.NodeTypeManagedDatabase, ServiceID: "aws_db_instance", ServiceSettings: map[string]string{"engine": "oracle"}},
	"plaindb":  {Type: core.NodeTypeManagedDatabase, ServiceID: "aws_db_instance"},
	"alb":      {Type: core.NodeTypeLoadBalancer, ServiceID: "aws_lb", Sizing: map[string]string{"load_balancer_type": "application"}},
	"nlb":      {Type: core.NodeTypeLoadBalancer, ServiceID: "aws_lb", Sizing: map[string]string{"load_balancer_type": "network"}},
	"sg":       {Type: core.NodeTypeNetworkBoundary, ServiceID: "aws_security_group"},
	"role":     {Type: core.NodeTypeIdentity, ServiceID: "aws_iam_role"},
	"unread":   {Type: core.NodeTypeExternalDependency, ServiceID: "aws_service:chime"},
	"nameless": {Type: core.NodeTypeCompute},
}

func drawing(edges ...core.CanvasEdge) core.CanvasDocument {
	doc := core.CanvasDocument{Nodes: []core.CanvasNode{}, Edges: edges}
	ids := make([]string, 0, len(drawnServices))
	for id := range drawnServices {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		n := drawnServices[id]
		n.ID, n.Label, n.Capability = id, id, map[string]string{}
		doc.Nodes = append(doc.Nodes, n)
	}
	return doc
}

func arrow(id string, t core.EdgeType, from, to string) core.CanvasEdge {
	return core.CanvasEdge{ID: id, Type: t, From: from, To: to}
}

func deriveOK(t *testing.T, req server.DeriveRequest, accepted server.AcceptedRiskStore) server.DeriveResponse {
	t.Helper()
	resp, err := server.DeriveCanvas(req, accepted)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestDeriveCanvas_EveryArrowGetsOneAnswer(t *testing.T) {
	withPurpose := arrow("g-stream", core.EdgeTypeRoutesTo, "table", "fn")
	withPurpose.Purpose = core.PurposeEvent
	doc := drawing(
		arrow("f-nlb", core.EdgeTypeRoutesTo, "nlb", "fn"),
		arrow("a-amber", core.EdgeTypeRoutesTo, "db", "table"),
		arrow("b-possible", core.EdgeTypeReadsWrites, "fn", "table"),
		arrow("c-polled", core.EdgeTypeRoutesTo, "queue", "fn"),
		arrow("d-structure", core.EdgeTypeDependsOn, "fn", "sg"),
		arrow("e-alb", core.EdgeTypeRoutesTo, "alb", "fn"),
		withPurpose,
		arrow("h-unreviewed", core.EdgeTypeRoutesTo, "fn", "unread"),
		arrow("i-nameless", core.EdgeTypeRoutesTo, "nameless", "table"),
		arrow("j-dangling", core.EdgeTypeRoutesTo, "fn", "not-drawn-yet"),
		arrow("k-engine", core.EdgeTypeRoutesTo, "plaindb", "table"),
	)
	resp := deriveOK(t, server.DeriveRequest{Canvas: doc}, nil)

	want := []struct {
		edge    string
		verdict core.ConnectionVerdict
	}{
		{"a-amber", core.ConnectionNoDocumentedPath}, {"b-possible", core.ConnectionPossible}, {"c-polled", core.ConnectionPossible},
		{"d-structure", core.ConnectionNotTraffic}, {"e-alb", core.ConnectionPossible}, {"f-nlb", core.ConnectionNotSupported},
		{"g-stream", core.ConnectionPossible}, {"h-unreviewed", core.ConnectionNotAssessable}, {"i-nameless", core.ConnectionNotAssessable},
		{"j-dangling", core.ConnectionNotAssessable}, {"k-engine", core.ConnectionNoDocumentedPath},
	}
	if len(resp.Connections) != len(want) {
		t.Fatalf("%d answers for %d arrows", len(resp.Connections), len(want))
	}
	byID := map[string]server.DerivedConnection{}
	for i, w := range want {
		got := resp.Connections[i] // sorted by edge id
		byID[got.EdgeID] = got
		if got.EdgeID != w.edge || got.Check.Verdict != w.verdict {
			t.Errorf("answer %d = %s %s (%s), want %s %s", i, got.EdgeID, got.Check.Verdict, got.Check.Reason, w.edge, w.verdict)
		}
		if got.Check.Reason == "" || got.Check.Provenance.Kind != core.KindDerived || got.From == "" || got.To == "" {
			t.Errorf("%s is not a complete answer: %+v", w.edge, got)
		}
		if got.Accepted != nil {
			t.Errorf("%s is accepted and nobody accepted it", w.edge)
		}
	}
	for _, id := range []string{"a-amber", "f-nlb"} {
		c := byID[id].Check
		if c.Fix == "" || c.Checked == "" || len(c.Evidence) == 0 || !strings.HasPrefix(c.Evidence[0].URL, "https://docs.aws.amazon.com/") {
			t.Errorf("%s must carry a fix, a date and a source: %+v", id, c)
		}
	}
	if got := byID["c-polled"].Check.Opener; got != core.OpenerTarget {
		t.Errorf("the function polls the queue; opener = %q", got)
	}
	if got := byID["k-engine"].Check.Reason; !strings.Contains(got, "unless the database engine") {
		t.Errorf("an engine the design leaves open must be named: %s", got)
	}
}

// A person accepts a warning by its finding, and the canvas has to be able to name it without building the ID itself.
func TestDeriveCanvas_NamesTheFindingAWarningIsAcceptedBy(t *testing.T) {
	doc := drawing(arrow("copy", core.EdgeTypeRoutesTo, "db", "table"), arrow("fine", core.EdgeTypeRoutesTo, "fn", "table"))
	res, err := ingest.IngestCanvas(doc, allMappings(t), 1)
	if err != nil || res.IR == nil {
		t.Fatalf("test premise: %v", err)
	}
	want := map[string]string{}
	for _, c := range core.ReviewConnections(res.IR, serviceCatalogue(t, func([]core.CatalogueService) {}), core.Workload{}, nil).Connections {
		want[c.EdgeID] = c.Status().FindingID
	}
	for _, c := range deriveOK(t, server.DeriveRequest{Canvas: doc}, nil).Connections {
		if c.FindingID == "" || c.FindingID != want[c.EdgeID] {
			t.Errorf("%s: finding %q, want the assessment's %q", c.EdgeID, c.FindingID, want[c.EdgeID])
		}
	}
}

// The answer while drawing is the answer an assessment of the same drawing gets.
func TestDeriveCanvas_AgreesWithTheEvaluatorOnTheAssessedDesign(t *testing.T) {
	cat := serviceCatalogue(t, func([]core.CatalogueService) {})
	ids, err := templates.IDs()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		tpl, err := templates.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		res, err := ingest.IngestCanvas(tpl.Canvas, allMappings(t), 1)
		if err != nil || res.IR == nil {
			t.Fatalf("%s: %v", id, err)
		}
		want := map[string]core.ConnectionCheck{}
		for _, a := range connectionAnswers(res.IR, cat) {
			want[a.Edge] = a.Check
		}
		for _, c := range core.ReviewConnections(res.IR, cat, core.Workload{}, nil).Connections { // says more about an arrow into the network
			want[c.EdgeID] = c.Check
		}
		got := deriveOK(t, server.DeriveRequest{Canvas: tpl.Canvas}, nil).Connections
		if len(got) != len(tpl.Canvas.Edges) {
			t.Errorf("%s: %d answers for %d drawn arrows; a route table's routes are not arrows", id, len(got), len(tpl.Canvas.Edges))
		}
		for _, c := range got {
			if asJSON(t, c.Check) != asJSON(t, want[c.EdgeID]) {
				t.Errorf("%s: %s differs while drawing", id, c.EdgeID)
			}
		}
	}
}

func TestDeriveCanvas_DoesNotDependOnDrawingOrder(t *testing.T) {
	doc := drawing(arrow("1", core.EdgeTypeRoutesTo, "db", "table"), arrow("2", core.EdgeTypeRoutesTo, "queue", "fn"),
		arrow("3", core.EdgeTypeRoutesTo, "alb", "fn"), arrow("4", core.EdgeTypeContainedIn, "fn", "sg"))
	candidate := &server.DeriveCandidate{From: "db", To: "table"}
	first := asJSON(t, deriveOK(t, server.DeriveRequest{Canvas: doc, Candidate: candidate}, nil))
	slices.Reverse(doc.Nodes)
	slices.Reverse(doc.Edges)
	if again := asJSON(t, deriveOK(t, server.DeriveRequest{Canvas: doc, Candidate: candidate}, nil)); again != first {
		t.Errorf("the same drawing in another order gives another answer:\n%s\n%s", first, again)
	}
}

func TestDeriveCanvas_AnEmptyDrawingHasNoArrows(t *testing.T) {
	resp := deriveOK(t, server.DeriveRequest{}, nil)
	if got := asJSON(t, resp); !strings.Contains(got, `"connections":[]`) || strings.Contains(got, "options") {
		t.Errorf("got %s", got)
	}
}

func apiErrorOf(t *testing.T, err error) *server.APIError {
	t.Helper()
	var apiErr *server.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("want an API error, got %v", err)
	}
	return apiErr
}

// What an assessment refuses is refused while drawing, in the same words.
func TestDeriveCanvas_RefusesBadServiceFactsAsAssessmentDoes(t *testing.T) {
	// Without the load balancers: an assessment looks at where they are placed first.
	unplaced := func(edges ...core.CanvasEdge) core.CanvasDocument {
		doc := drawing(edges...)
		doc.Nodes = slices.DeleteFunc(doc.Nodes, func(n core.CanvasNode) bool { return n.Type == core.NodeTypeLoadBalancer })
		return doc
	}
	badPurpose := arrow("e", core.EdgeTypeRoutesTo, "fn", "table")
	badPurpose.Purpose = "gossip"
	noName, noService := unplaced(), unplaced()
	for i := range noName.Nodes {
		if noName.Nodes[i].ID == "db" {
			noName.Nodes[i].ServiceSettings = map[string]string{"": "mysql"}
		}
		if noService.Nodes[i].ID == "nameless" {
			noService.Nodes[i].ServiceSettings = map[string]string{"engine": "mysql"}
		}
	}
	tpl, err := templates.Load("three-tier-vpc")
	if err != nil {
		t.Fatal(err)
	}
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for name, doc := range map[string]core.CanvasDocument{"purpose": unplaced(badPurpose), "setting without a name": noName, "settings without a service": noService} {
		_, deriveErr := server.DeriveCanvas(server.DeriveRequest{Canvas: doc}, nil)
		_, assessErr := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "s", Canvas: doc, Workload: &tpl.Workload})
		got, want := apiErrorOf(t, deriveErr), apiErrorOf(t, assessErr)
		if *got != *want || got.Code != "invalid_service_facts" || got.Status != http.StatusUnprocessableEntity {
			t.Errorf("%s: drawing says %+v, assessment says %+v", name, got, want)
		}
	}
}

func optionsFor(t *testing.T, from, to string) server.DeriveResponse {
	t.Helper()
	return deriveOK(t, server.DeriveRequest{Canvas: drawing(), Candidate: &server.DeriveCandidate{From: from, To: to}}, nil)
}

func option(t *testing.T, options []server.ConnectionOption, edge core.EdgeType, purpose core.ConnectionPurpose) server.ConnectionOption {
	t.Helper()
	for _, o := range options {
		if o.EdgeType == edge && o.Purpose == purpose {
			return o
		}
	}
	t.Fatalf("no option %s %q", edge, purpose)
	return server.ConnectionOption{}
}

func TestDeriveCanvas_OptionsOfferWhatIsDocumentedFirst(t *testing.T) {
	if o := option(t, optionsFor(t, "db", "replica").Options, core.EdgeTypeReplicatesTo, ""); !o.Recommended {
		t.Errorf("a read replica is not recommended: %+v", o)
	}
	for _, c := range []struct {
		from, to string
		first    core.EdgeType
	}{
		{"fn", "table", core.EdgeTypeRoutesTo},
		{"queue", "fn", core.EdgeTypeRoutesTo},
		{"alb", "fn", core.EdgeTypeRoutesTo},
		{"table", "copy", core.EdgeTypeReplicatesTo}, // the arrow that says exactly what is documented
		{"db", "replica", core.EdgeTypeRoutesTo},     // a read replica, or a new database from a snapshot: the plain arrow says both
	} {
		resp := optionsFor(t, c.from, c.to)
		if resp.OptionsNote != "" {
			t.Errorf("%s -> %s is documented, yet the note says %q", c.from, c.to, resp.OptionsNote)
		}
		if got := resp.Options[0]; got.EdgeType != c.first || !got.Recommended {
			t.Errorf("%s -> %s: first option %+v, want %s", c.from, c.to, got, c.first)
		}
		offeredAll := false
		for _, o := range resp.Options {
			if !o.Recommended {
				offeredAll = true
			} else if offeredAll || o.Verdict != core.ConnectionPossible {
				t.Errorf("%s -> %s: %s %q is recommended out of place", c.from, c.to, o.EdgeType, o.Purpose)
			}
		}
	}
}

// Administration is possible for code that calls a table, but it is not what an arrow to a table most likely means.
func TestDeriveCanvas_OptionsDoNotRecommendAdministrationForApplicationTraffic(t *testing.T) {
	options := optionsFor(t, "fn", "table").Options
	admin := option(t, options, core.EdgeTypeRoutesTo, core.PurposeAdministration)
	if admin.Verdict != core.ConnectionPossible || admin.Recommended {
		t.Errorf("administration = %+v, want possible and not recommended", admin)
	}
	if request := option(t, options, core.EdgeTypeRoutesTo, core.PurposeRequest); !request.Recommended {
		t.Errorf("a request = %+v, want recommended", request)
	}
}

func TestDeriveCanvas_OptionsCoverEveryConnectionTypeAndPurposeOnce(t *testing.T) {
	seen := map[string]int{}
	for _, o := range optionsFor(t, "fn", "table").Options {
		seen[string(o.EdgeType)+" "+string(o.Purpose)]++
		if o.Reason == "" || o.Verdict == "" || o.Provenance.Kind != core.KindDerived {
			t.Errorf("not a complete option: %+v", o)
		}
	}
	want := []string{"depends_on ", "contained_in ", "authenticates_via ", "replicates_to ", "routes_to ", "reads/writes "}
	for _, p := range core.ConnectionPurposes {
		want = append(want, "routes_to "+string(p), "reads/writes "+string(p))
	}
	for _, w := range want {
		if seen[w] != 1 {
			t.Errorf("%q offered %d times, want once", w, seen[w])
		}
	}
	if len(seen) != len(want) {
		t.Errorf("offered %v", seen)
	}
}

// Every option is the evaluator's own answer for the arrow it would draw.
func TestDeriveCanvas_AnOptionIsWhatTheArrowWillSay(t *testing.T) {
	for _, pair := range [][2]string{{"fn", "table"}, {"db", "table"}, {"nlb", "fn"}, {"plaindb", "fn"}, {"queue", "fn"}, {"fn", "sg"}, {"fn", "unread"}} {
		for _, o := range optionsFor(t, pair[0], pair[1]).Options {
			e := arrow("new", o.EdgeType, pair[0], pair[1])
			e.Purpose = o.Purpose
			check := deriveOK(t, server.DeriveRequest{Canvas: drawing(e)}, nil).Connections[0].Check
			if check.Verdict != o.Verdict || check.Reason != o.Reason || check.Hint != o.Hint {
				t.Errorf("%v as %s %q: offered as %s (%s), drawn as %s (%s)", pair, o.EdgeType, o.Purpose, o.Verdict, o.Reason, check.Verdict, check.Reason)
			}
			warned := o.Verdict == core.ConnectionNoDocumentedPath || o.Verdict == core.ConnectionNotSupported
			if warned && (o.Fix != check.Fix || o.Fix == "" || o.Checked == "" || len(o.Evidence) == 0) {
				t.Errorf("%v as %s %q: a warning needs a fix, a date and a source: %+v", pair, o.EdgeType, o.Purpose, o)
			}
		}
	}
}

func TestDeriveCanvas_SaysPlainlyWhenNothingIsDocumented(t *testing.T) {
	for _, c := range []struct{ from, to, says string }{
		{"db", "table", "We found no documented way for Amazon RDS to send its data to Amazon DynamoDB"},
		{"nlb", "fn", "Only an Application Load Balancer can call a Lambda function."},
		{"fn", "unread", "Preflight has not reviewed what Amazon Chime can connect to."},
		{"fn", "sg", "Security group is part of the network."},
		{"nameless", "table", "names no service"},
	} {
		resp := optionsFor(t, c.from, c.to)
		if !strings.Contains(resp.OptionsNote, c.says) {
			t.Errorf("%s -> %s: note %q, want %q", c.from, c.to, resp.OptionsNote, c.says)
		}
		for _, o := range resp.Options {
			if o.Recommended {
				t.Errorf("%s -> %s: %s %q is recommended, and nothing is documented", c.from, c.to, o.EdgeType, o.Purpose)
			}
		}
	}
	// A purpose nobody could check, or "Depends on", is not offered ahead of the plain arrow and its warning.
	for _, pair := range [][2]string{{"db", "table"}, {"nlb", "fn"}, {"alb", "db"}, {"fn", "unread"}} {
		if got := optionsFor(t, pair[0], pair[1]).Options[0]; got.EdgeType != core.EdgeTypeRoutesTo || got.Purpose != "" {
			t.Errorf("%v: first option %+v", pair, got)
		}
	}
	// A service takes on a role by signing in through it.
	if got := optionsFor(t, "fn", "role").Options[0]; got.EdgeType != core.EdgeTypeAuthenticatesVia {
		t.Errorf("a role: first option %+v, want authenticates_via", got)
	}
	// AWS does pass events about the database on. That is offered, after the warning about its data.
	options := optionsFor(t, "db", "table").Options
	if o := option(t, options, core.EdgeTypeRoutesTo, core.PurposeEvent); o.Verdict != core.ConnectionPossible || len(o.Conditions) == 0 || options[2].Purpose != core.PurposeEvent {
		t.Errorf("events: %+v, listed third is %+v; want it possible with its conditions, right after the plain arrows", o, options[2])
	}
	if !strings.Contains(options[0].Hint, "Set the purpose of the connection to events.") {
		t.Errorf("the plain arrow's hint %q does not name the purpose that is documented", options[0].Hint)
	}
	// Nothing goes from a component to its security group; the arrow that attaches one comes first.
	if got := optionsFor(t, "fn", "sg").Options[0]; got.EdgeType != core.EdgeTypeDependsOn {
		t.Errorf("first option %+v, want depends_on", got)
	}
}

func TestDeriveCanvas_RefusesACandidateThatIsNotOnTheDrawing(t *testing.T) {
	for _, c := range []struct {
		from, to, code string
		status         int
	}{
		{"", "table", "invalid_request_body", http.StatusBadRequest},
		{"fn", "", "invalid_request_body", http.StatusBadRequest},
		{"fn", "fn", "invalid_request_body", http.StatusBadRequest},
		{"fn", "ghost", "unknown_component", http.StatusUnprocessableEntity},
		{"ghost", "fn", "unknown_component", http.StatusUnprocessableEntity},
	} {
		_, err := server.DeriveCanvas(server.DeriveRequest{Canvas: drawing(), Candidate: &server.DeriveCandidate{From: c.from, To: c.to}}, nil)
		if got := apiErrorOf(t, err); got.Code != c.code || got.Status != c.status {
			t.Errorf("%q -> %q: %+v, want %s", c.from, c.to, got, c.code)
		}
	}
}

// acceptedRisks keeps, per session, what somebody accepted and the arrow as it was then.
type acceptedRisks map[string][]acceptedArrow

type acceptedArrow struct {
	core.Waiver
	was core.ConnectionStatus
}

func (a acceptedRisks) AcceptancesIn(sessionID string) (func(core.ReviewedConnection) *core.Waiver, error) {
	if sessionID == "" {
		return nil, errors.New("asked without a session")
	}
	if sessionID == "broken" {
		return nil, errors.New("the store cannot be read")
	}
	return func(now core.ReviewedConnection) *core.Waiver {
		if now.Check.Verdict != core.ConnectionNoDocumentedPath {
			panic("asked about " + now.EdgeID + ", which is no warning somebody can accept")
		}
		for _, r := range a[sessionID] {
			if reflect.DeepEqual(r.was, now.Status()) {
				return &r.Waiver
			}
		}
		return nil
	}, nil
}

// acceptedAs is the decision about one arrow of a drawing.
func acceptedAs(t *testing.T, doc core.CanvasDocument, edge string) acceptedArrow {
	t.Helper()
	nodes := map[string]core.Node{}
	for _, n := range ingest.DeriveCanvasIR(doc, allMappings(t)).Nodes {
		nodes[n.ID] = n
	}
	for _, c := range deriveOK(t, server.DeriveRequest{Canvas: doc}, nil).Connections {
		if c.EdgeID == edge {
			return acceptedArrow{
				Waiver: core.Waiver{FindingID: "finding.connection." + edge, AcceptedBy: "Ama", Reason: "A job outside this design copies it", AcceptedAt: "2026-12-25T10:00:00Z", AgainstVersion: 1},
				was: core.ReviewedConnection{ID: edge, EdgeID: edge, From: c.From, To: c.To, Check: c.Check,
					Question: core.ConnectionQuestionOf(core.Edge{Type: core.EdgeTypeRoutesTo}, nodes[c.From], nodes[c.To])}.Status()}
		}
	}
	t.Fatalf("no arrow %s", edge)
	return acceptedArrow{}
}

func acceptedIn(t *testing.T, doc core.CanvasDocument, session string, store server.AcceptedRiskStore) []string {
	t.Helper()
	var out []string
	for _, c := range deriveOK(t, server.DeriveRequest{Canvas: doc, SessionID: session}, store).Connections {
		if c.Accepted == nil {
			continue
		}
		out = append(out, c.EdgeID)
		if c.Accepted.AcceptedBy != "Ama" || c.Accepted.Reason == "" {
			t.Errorf("accepted = %+v, want a name and a reason", c.Accepted)
		}
		if c.Check.Verdict != core.ConnectionNoDocumentedPath {
			t.Errorf("accepting a warning made it %s", c.Check.Verdict)
		}
	}
	return out
}

func TestDeriveCanvas_AcceptedRisk(t *testing.T) {
	doc := drawing(arrow("amber", core.EdgeTypeRoutesTo, "db", "table"), arrow("amber2", core.EdgeTypeRoutesTo, "db", "queue"),
		arrow("red", core.EdgeTypeRoutesTo, "nlb", "fn"), arrow("fine", core.EdgeTypeRoutesTo, "fn", "table"))
	store := acceptedRisks{"mine": {acceptedAs(t, doc, "amber"), acceptedAs(t, doc, "red"), acceptedAs(t, doc, "fine")}}

	if got := acceptedIn(t, doc, "mine", store); !slices.Equal(got, []string{"amber"}) {
		t.Errorf("accepted = %v, want the warning alone: a refusal cannot be accepted, and there is nothing to accept about a documented one", got)
	}
	for _, session := range []string{"", "someone else's"} {
		if got := acceptedIn(t, doc, session, store); got != nil {
			t.Errorf("session %q: %v is accepted", session, got)
		}
	}
	if _, err := server.DeriveCanvas(server.DeriveRequest{Canvas: doc, SessionID: "broken"}, store); err == nil {
		t.Error("a store that cannot be read must not look like nothing was accepted")
	}
}

// Somebody accepts a warning and then draws on. The store is told enough to see that the arrow is not the same any more.
func TestDeriveCanvas_AnAcceptanceDoesNotFollowAChangedArrow(t *testing.T) {
	doc := func(from, to, engine string) core.CanvasDocument {
		d := drawing(arrow("e", core.EdgeTypeRoutesTo, from, to))
		for i, n := range d.Nodes {
			if n.ID == from {
				d.Nodes[i].ServiceSettings = map[string]string{"engine": engine}
			}
		}
		return d
	}
	before := doc("db", "table", "mysql")
	store := acceptedRisks{"mine": {acceptedAs(t, before, "e")}}
	if got := acceptedIn(t, before, "mine", store); !slices.Equal(got, []string{"e"}) {
		t.Fatalf("test premise: accepted = %v", got)
	}
	for name, after := range map[string]core.CanvasDocument{
		"another target":               doc("db", "queue", "mysql"),
		"another source, same service": doc("replica", "table", "mysql"),
		"another engine":               doc("db", "table", "mariadb"),
	} {
		resp := deriveOK(t, server.DeriveRequest{Canvas: after, SessionID: "mine"}, store).Connections[0]
		if resp.Check.Verdict != core.ConnectionNoDocumentedPath {
			t.Fatalf("%s: test premise: still a warning, got %s", name, resp.Check.Verdict)
		}
		if resp.Accepted != nil {
			t.Errorf("%s: nobody accepted this", name)
		}
	}
}

// Derive runs on every pause while somebody draws.
func TestDeriveCanvasHandler_AnswersALargeDrawingInTime(t *testing.T) {
	const arrows = 300
	limit := 100 * time.Millisecond
	if os.Getenv("CI") != "" { // a shared runner is several times slower than a laptop
		limit = 500 * time.Millisecond
	}
	pairs := [][2]string{{"plaindb", "plaindb2"}, {"plaindb", "table"}, {"fn", "table"}, {"lb", "fn"}, {"queue", "fn"}, {"fn", "unread"}}
	services := map[string]core.CanvasNode{"plaindb": drawnServices["plaindb"], "plaindb2": drawnServices["plaindb"], "table": drawnServices["table"],
		"fn": drawnServices["fn"], "queue": drawnServices["queue"], "unread": drawnServices["unread"],
		"lb": {Type: core.NodeTypeLoadBalancer, ServiceID: "aws_lb"}} // no type: the evaluator has to try them all
	doc := core.CanvasDocument{}
	for i := range arrows {
		p := pairs[i%len(pairs)]
		ends := [2]string{}
		for j, name := range p {
			n := services[name]
			n.ID = fmt.Sprintf("%s-%d", name, i)
			n.Label = n.ID
			doc.Nodes = append(doc.Nodes, n)
			ends[j] = n.ID
		}
		doc.Edges = append(doc.Edges, arrow(fmt.Sprintf("e%03d", i), core.EdgeTypeRoutesTo, ends[0], ends[1]))
	}
	body, err := json.Marshal(server.DeriveRequest{Canvas: doc, Candidate: &server.DeriveCandidate{From: "plaindb-0", To: "plaindb2-0"}})
	if err != nil {
		t.Fatal(err)
	}
	handler := server.DeriveCanvasHandler(nil)
	best := time.Hour
	for range 5 { // a busy test machine must not fail this; code that is too slow is slow every time
		rec := httptest.NewRecorder()
		start := time.Now()
		handler(rec, httptest.NewRequest(http.MethodPost, "/canvas/derive", strings.NewReader(string(body))))
		best = min(best, time.Since(start))
		var resp server.DeriveResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || rec.Code != http.StatusOK || len(resp.Connections) != arrows || len(resp.Options) == 0 {
			t.Fatalf("status %d, %d answers, %v", rec.Code, len(resp.Connections), err)
		}
		t.Logf("%d bytes", rec.Body.Len())
	}
	t.Logf("best of 5: %s", best)
	if best > limit {
		t.Errorf("%s for %d connections, want under %s", best, arrows, limit)
	}
}
