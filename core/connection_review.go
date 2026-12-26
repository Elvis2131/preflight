package core

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
)

// This file asks the connection evaluator (ADR-009) about every connection a design declares. Three things declare
// one: an arrow, a hop of a journey, and a resource whose whole job is to join two services (StatedConnection).
// Nothing is inferred: two services nobody connected are never asked about.

// StatedConnection is a connection stated by a resource of its own, such as a subscription, and not by an arrow.
// It is judged like an arrow. It is not part of the IR, so no simulation, trace or journey follows it, and it does
// not count as the design declaring its traffic.
type StatedConnection struct {
	// ID names the resource, and which of its connections this is when it states several.
	ID       string
	From, To StatedEnd
	Purpose  ConnectionPurpose
	// Problem is why an end could not be read. The connection is then reported as one nobody could check.
	Problem    string
	Provenance Provenance
}

// StatedEnd is one end of a StatedConnection.
type StatedEnd struct {
	// Name is the component's ID, or the words the design uses for an end that is not one of its components.
	Name    string
	Service *NodeService
}

// ConnectionReview is what the evaluator said about every connection of a design.
type ConnectionReview struct {
	// Services is every component that is a service, not a part of the network or an identity, sorted by ID.
	Services []string
	// DeclaresTraffic is true when the design has a traffic connection or a journey between services.
	DeclaresTraffic bool
	// Drawn is true for a canvas design, where every connection is on the page.
	Drawn bool
	// Connections were judged. NotCheckedAsTraffic are arrows between two services whose type says they carry none.
	Connections         []ReviewedConnection
	NotCheckedAsTraffic []ReviewedConnection
	// PartOfNetwork are drawn arrows for traffic with an end that sends or takes none itself: a part of the network, or
	// an identity. No finding is about them. The scorecard keeps them, so that the next version does not take an arrow
	// that had a problem for gone.
	PartOfNetwork []ReviewedConnection
	// Facts are observations about the shape of the design. They are information, never a result.
	Facts []DesignFact
}

// ReviewedConnection is one declared connection and its answer.
type ReviewedConnection struct {
	// ID is the arrow's ID, "from->to" for a journey's hop, or the resource that states the connection. No two
	// connections share one.
	ID string
	// EdgeID is set when an arrow declares it.
	EdgeID   string
	From, To string
	// Reaches is set when To is a part of the network: the services the traffic goes on to from there.
	Reaches []string
	// Call is set when the arrow leads into a private endpoint, or out of one, and it is known which call it is a part of.
	// The answer is about that call.
	Call *DrawnCall
	// FromService and ToService are the services' names, or "" when the design names none Preflight knows.
	FromService, ToService string
	Type                   EdgeType
	// Journeys lists the declared journeys that take this hop, when no arrow draws it.
	Journeys []string
	Question ConnectionQuestion
	Check    ConnectionCheck
	// Unread lists the settings of either end that are declared but could not be read.
	Unread []UnreadSetting

	arrow int // which arrow of the design declares it, counted from 1
}

// UnreadSetting is a declared setting nobody could read, with the node's own reason.
type UnreadSetting struct {
	Component, Key, Reason string
}

// ReviewConnections asks about every declared connection. cat says what is known about each service; with an empty
// one every answer is "could not check".
func ReviewConnections(ir *IR, cat ServiceCatalogue, workload Workload, stated []StatedConnection) ConnectionReview {
	r := reviewConnections(ir, cat, workload, stated)
	return r.out
}

// AnswerArrows is the answer to every arrow of a design, in the design's own order and with the same answers as
// ReviewConnections: the one place a drawing that is not assessed yet gets them from.
func AnswerArrows(ir *IR, cat ServiceCatalogue) []ReviewedConnection {
	r := reviewConnections(ir, cat, Workload{}, nil)
	out := slices.Clone(r.arrowAnswers)
	for _, list := range [][]ReviewedConnection{r.out.NotCheckedAsTraffic, r.out.Connections} {
		for _, c := range list {
			if c.arrow > 0 {
				out[c.arrow-1] = c
			}
		}
	}
	return out
}

func reviewConnections(ir *IR, cat ServiceCatalogue, workload Workload, stated []StatedConnection) *connectionReviewer {
	r := &connectionReviewer{ir: ir, cat: cat, calls: callsThroughEndpoints(ir, cat), nodes: map[string]Node{}, twice: map[string]bool{}, judged: map[[2]string]bool{}, asked: map[string]ConnectionCheck{}}
	for _, n := range ir.Nodes {
		if _, taken := r.nodes[n.ID]; taken {
			r.twice[n.ID] = true
		} else {
			r.nodes[n.ID] = n // the first with an ID is the one every other check finds
		}
		if isService(n) {
			r.out.Services = append(r.out.Services, n.ID)
		}
		r.out.Drawn = r.out.Drawn || n.Provenance.Source == DrawnDesignSource
	}
	sort.Strings(r.out.Services)

	drawsIt, _ := drawsTraffic(ir)
	r.out.DeclaresTraffic = drawsIt
	r.arrows(drawsIt)
	r.byArrow = maps.Clone(r.judged)
	r.hops(workload.Journeys)
	for _, s := range stated {
		r.stated(s)
	}
	r.throughNetwork()
	r.throughEndpoints()
	// A pair somebody declared as traffic has been judged, so a second arrow between the two hides nothing.
	r.out.NotCheckedAsTraffic = slices.DeleteFunc(r.out.NotCheckedAsTraffic, func(c ReviewedConnection) bool { return r.judged[[2]string{c.From, c.To}] })
	r.nameApart()
	if drawsIt {
		r.out.Facts = designFacts(r.calls.instead(ir), r.out.Connections)
	}
	return r
}

// nameApart sorts the connections and gives each an ID of its own. A design can hold two arrows with one ID, and an
// answer about one of them must not be read as an answer about the other.
func (r *connectionReviewer) nameApart() {
	inOrder := func(a, b ReviewedConnection) int {
		return cmp.Or(strings.Compare(a.ID, b.ID), strings.Compare(a.From, b.From), strings.Compare(a.To, b.To),
			strings.Compare(string(a.Type), string(b.Type)), strings.Compare(a.Question.Purpose, b.Question.Purpose))
	}
	taken := map[string]bool{}
	lists := []*[]ReviewedConnection{&r.out.Connections, &r.out.NotCheckedAsTraffic, &r.out.PartOfNetwork}
	for _, list := range lists {
		slices.SortStableFunc(*list, inOrder)
		for _, c := range *list {
			taken[c.ID] = true
		}
	}
	used := map[string]bool{}
	for _, list := range lists {
		for i := range *list {
			c := &(*list)[i]
			id := c.ID
			for n := 2; used[c.ID] || (c.ID != id && taken[c.ID]); n++ {
				c.ID = fmt.Sprintf("%s#%d", id, n)
			}
			used[c.ID] = true
		}
		slices.SortStableFunc(*list, inOrder)
	}
}

type connectionReviewer struct {
	ir     *IR
	cat    ServiceCatalogue
	calls  drawnCalls // those drawn through a private endpoint
	nodes  map[string]Node
	twice  map[string]bool // IDs more than one component has
	judged map[[2]string]bool
	// byArrow is the part of judged that arrows of their own settled, before any journey was read.
	byArrow map[[2]string]bool
	asked   map[string]ConnectionCheck // a large design asks the same question many times
	// arrowAnswers has the answer to each arrow on its own. out.Connections says more about some of them.
	arrowAnswers []ReviewedConnection
	out          ConnectionReview
}

func (r *connectionReviewer) arrows(drawsTraffic bool) {
	for i, e := range r.ir.Edges {
		from, fromOK := r.nodes[e.From]
		to, toOK := r.nodes[e.To]
		c := r.review(e, from, to)
		c.ID, c.EdgeID, c.From, c.To, c.arrow = e.ID, e.ID, e.From, e.To, i+1
		if c.Check.Verdict != ConnectionNotTraffic {
			if why := arrowNamesNothing(e, fromOK, toOK); why != "" && r.out.Drawn {
				c.Check.Reason = why
			} else if e.Resolution == ResolutionUnresolved && e.Provenance.Reason != "" {
				c.Check.Reason += " It " + sentence(e.Provenance.Reason)
			}
		}
		r.arrowAnswers = append(r.arrowAnswers, c)
		if _, isRoute := e.RawAttributes["destination_cidr"]; isRoute {
			continue // a route table entry
		}
		if !r.out.Drawn && ((fromOK && !isService(from) && !toOK) || (toOK && !isService(to) && !fromOK)) {
			continue // Terraform's network parts and identities that name something missing: their own checks say so
		}
		if c.Check.Verdict != ConnectionNotTraffic {
			r.out.DeclaresTraffic = r.out.DeclaresTraffic || r.out.Drawn
			r.add(c)
			continue
		}
		if !fromOK || !toOK || !isService(from) || !isService(to) || r.cat.roleOf(from) != "" || r.cat.roleOf(to) != "" {
			if r.out.Drawn && drawnAsTraffic(e) {
				r.out.PartOfNetwork = append(r.out.PartOfNetwork, c)
			}
			continue
		}
		// In Terraform "depends on" is any mention of another resource, so there it hides nothing unless the design
		// says what its traffic is.
		if drawsTraffic || r.out.Drawn {
			r.out.NotCheckedAsTraffic = append(r.out.NotCheckedAsTraffic, c)
		}
	}
}

// hops judges every step of a declared journey that no arrow already covers, the same steps core.ComputeJourneyFlow
// checks. A journey says who talks to whom, so when it names a part of the network on the way, the service before that
// part is judged with the service after it. A DNS record on the way is only looked up: the service before it is judged
// with what comes after it, and the record with what its name leads to.
func (r *connectionReviewer) hops(journeys []DeclaredJourney) {
	at := map[[2]string]int{}
	hop := func(journey, from, to string, lookups []string) {
		pair := [2]string{from, to}
		src, srcOK := r.nodes[from]
		dst, dstOK := r.nodes[to]
		if from == to || from == JourneyInternetSentinel || to == JourneyInternetSentinel ||
			(!srcOK && dstOK && r.cat.passesOn(dst)) || (!dstOK && srcOK && r.cat.passesOn(src)) {
			return
		}
		if r.byArrow[pair] {
			r.out.DeclaresTraffic = true
			return
		}
		if n, seen := at[pair]; seen {
			if c := &r.out.Connections[n]; !slices.Contains(c.Journeys, journey) {
				c.Journeys = append(c.Journeys, journey)
			}
			return
		}
		c := r.review(Edge{Type: EdgeTypeRoutesTo}, src, dst)
		if srcOK && dstOK {
			pair := judgePair(WithDrawnCalls(r.ir, r.cat), r.cat, lookups, src, dst, r.shared(from, to))
			c.Type, c.Question, c.Check = pair.hop.edge().Type, pair.hop.question(src, dst), pair.check
		}
		if c.Check.Verdict == ConnectionNotTraffic {
			return // a part of the network or an identity on the way
		}
		if !srcOK {
			c.Check.Reason = namesNothing("The journey names", from)
		} else if !dstOK {
			c.Check.Reason = namesNothing("The journey names", to)
		}
		r.out.DeclaresTraffic = true
		c.ID, c.From, c.To, c.Journeys = from+"->"+to, from, to, []string{journey}
		at[pair] = len(r.out.Connections)
		r.add(c)
	}
	walk := func(journey string, path []string) {
		groups := make([][]string, len(path))
		for i, group := range path {
			groups[i] = splitJourneyHopGroup(group)
		}
		var before, sending, lookups []string // the step before this one, and the services whose traffic it passes on
		for i, here := range groups {
			if i > 0 && i+1 < len(groups) && allNameResolution(r.ir, here, nil) {
				lookups = append(lookups, sortedStrings(here)...)
				continue
			}
			for _, to := range here {
				for _, from := range before {
					hop(journey, from, to, lookups)
				}
				for _, record := range lookups {
					hop(journey, record, to, nil)
				}
				if n, ok := r.nodes[to]; !ok || !r.cat.passesOn(n) {
					for _, from := range sending {
						hop(journey, from, to, nil)
					}
				}
			}
			before, sending, lookups = here, sendersThrough(r.ir, r.cat, before, sending, here), nil
		}
	}
	for _, j := range journeys {
		walk(j.ID, j.Path)
		if j.Fallback != nil {
			walk(j.ID, j.Fallback.Path)
		}
	}
}

// throughNetwork adds each arrow that goes from a service through a part of the network to another service. The arrows do
// not say which sender talks to which receiver, so it cannot be judged. Left out, it would hide a connection that does
// not work.
func (r *connectionReviewer) throughNetwork() {
	ways := newNetworkWays(r.ir, r.cat)
	for i, e := range r.ir.Edges {
		if _, ok := r.nodes[e.From]; !ok || !arrowCarries(e) || ways.passes[e.From] || !ways.passes[e.To] {
			continue
		}
		if slices.ContainsFunc(ways.beyond(e.To), func(to string) bool { return to != e.From }) { // about those services, not the network
			r.out.PartOfNetwork = slices.DeleteFunc(r.out.PartOfNetwork, func(c ReviewedConnection) bool { return c.arrow == i+1 })
		}
		if r.judged[[2]string{e.From, e.To}] {
			continue
		}
		inDoubt := len(r.calls.arrows[keyOf(e)].calls) == 0 // then a call it may be, drawn through another endpoint, is told already
		reaches := slices.DeleteFunc(slices.Clone(ways.beyond(e.To)), func(to string) bool {
			return to == e.From || r.byArrow[[2]string{e.From, to}] || (inDoubt && r.calls.draws(e.From, to))
		})
		if !slices.ContainsFunc(reaches, func(to string) bool { return !r.judged[[2]string{e.From, to}] }) {
			continue // the journeys say who talks to whom for all of it
		}
		c := r.arrowAnswers[i]
		c.Reaches, c.Check = reaches, goesOnTo(e.From, reaches)
		r.out.DeclaresTraffic = r.out.DeclaresTraffic || r.out.Drawn
		r.out.Connections = append(r.out.Connections, c)
	}
}

// throughEndpoints gives each arrow to or from a private endpoint the answer of the call it is a part of, the worst one
// when there are several. The call has a line of its own already, at the arrow into the endpoint or where it is drawn
// directly. The other arrows share its ID, so that a warning about the call is accepted once.
func (r *connectionReviewer) throughEndpoints() {
	for i, e := range r.ir.Edges {
		arrow := r.calls.arrows[keyOf(e)]
		if len(arrow.calls) == 0 && len(arrow.notFor) == 0 {
			continue
		}
		c := r.arrowAnswers[i]
		if len(arrow.notFor) > 0 {
			c.Check = arrow.wrongService()
		}
		for n, call := range arrow.calls {
			if a := r.review(call, r.nodes[call.From], r.nodes[call.To]); n == 0 || verdictRank(a.Check.Verdict) < verdictRank(c.Check.Verdict) {
				c.ID, c.Check, c.Question, c.FromService, c.ToService, c.Unread = call.ID, a.Check, a.Question, a.FromService, a.ToService, a.Unread
				c.Call = &DrawnCall{From: call.From, To: call.To, Through: arrow.endpoint}
			}
			if e.To == arrow.endpoint {
				c.Reaches = append(c.Reaches, call.To)
			}
		}
		r.arrowAnswers[i] = c
		for _, list := range [][]ReviewedConnection{r.out.Connections, r.out.PartOfNetwork} {
			if n := slices.IndexFunc(list, func(l ReviewedConnection) bool { return l.arrow == i+1 }); n >= 0 {
				reaches := list[n].Reaches
				list[n] = c
				list[n].Reaches = reaches
			}
		}
	}
}

// stated judges one connection a resource states. An arrow between the same two for the same purpose already says it.
func (r *connectionReviewer) stated(s StatedConnection) {
	if slices.ContainsFunc(r.out.Connections, func(c ReviewedConnection) bool {
		return c.EdgeID != "" && c.From == s.From.Name && c.To == s.To.Name && c.Question.Purpose == string(s.Purpose)
	}) {
		return
	}
	end := func(e StatedEnd) Node { return Node{ID: e.Name, Service: e.Service} }
	from, to := end(s.From), end(s.To)
	q := ConnectionQuestionOf(Edge{Type: EdgeTypeRoutesTo, Purpose: s.Purpose}, from, to)
	q.ByResource = true
	c := r.ask(q, from, to)
	c.ID, c.From, c.To = s.ID, s.From.Name, s.To.Name
	if s.Problem != "" {
		c.Check = cannotSay(sentence(s.Problem))
		c.Check.Provenance = s.Provenance
	}
	r.add(c)
}

func (r *connectionReviewer) add(c ReviewedConnection) {
	r.judged[[2]string{c.From, c.To}] = true
	r.out.Connections = append(r.out.Connections, c)
}

func (r *connectionReviewer) review(e Edge, from, to Node) ReviewedConnection {
	return r.ask(ConnectionQuestionOf(e, from, to), from, to)
}

func (r *connectionReviewer) ask(q ConnectionQuestion, from, to Node) ReviewedConnection {
	name := func(id string) string {
		s, _ := r.cat.Service(id)
		return s.Name
	}
	shared := r.shared(from.ID, to.ID)
	key := fmt.Sprintf("%#v %q", q, shared) // fmt prints a map in key order
	check, ok := r.asked[key]
	if !ok {
		check = answerQuestion(r.cat, q, shared)
		r.asked[key] = check
	}
	return ReviewedConnection{Type: q.Edge, Question: q, Check: check,
		FromService: name(q.Source.ServiceID), ToService: name(q.Target.ServiceID),
		Unread: append(unreadSettings(from), unreadSettings(to)...)}
}

// shared returns the first of ids that several components have, or "".
func (r *connectionReviewer) shared(ids ...string) string {
	if i := slices.IndexFunc(ids, func(id string) bool { return r.twice[id] }); i >= 0 {
		return ids[i]
	}
	return ""
}

func unreadSettings(n Node) []UnreadSetting {
	if n.Service == nil {
		return nil
	}
	var out []UnreadSetting
	for _, s := range n.Service.Settings {
		if strings.TrimSpace(s.Value) == "" && s.Provenance.Reason != "" {
			out = append(out, UnreadSetting{Component: n.ID, Key: s.Key, Reason: s.Provenance.Reason})
		}
	}
	return out
}

// Statuses is the answer to every connection, kept with the version so that a later one can say what became of it.
func (r ConnectionReview) Statuses() []ConnectionStatus {
	all := slices.Concat(r.Connections, r.NotCheckedAsTraffic, r.PartOfNetwork)
	out := make([]ConnectionStatus, 0, len(all)) // never nil: nil means nobody looked
	for _, c := range all {
		out = append(out, c.Status())
	}
	slices.SortStableFunc(out, func(a, b ConnectionStatus) int { return strings.Compare(a.FindingID, b.FindingID) })
	return out
}

// Status is this connection's line in the scorecard.
func (c ReviewedConnection) Status() ConnectionStatus {
	from, to := c.From, c.To
	if c.Call != nil {
		from, to = c.Call.From, c.Call.To
	}
	return ConnectionStatus{FindingID: ConnectionFindingPrefix + c.ID, EdgeID: c.EdgeID, From: from, To: to, Reaches: c.Reaches,
		Status: statusOfVerdict(c.Check.Verdict), Reason: c.Check.Reason, Basis: basisOf(c), Provenance: c.Check.Provenance}
}

func statusOfVerdict(v ConnectionVerdict) string {
	switch v {
	case ConnectionPossible:
		return string(ComplianceSatisfied)
	case ConnectionNoDocumentedPath:
		return StatusNoDocumentedPath
	case ConnectionNotSupported:
		return string(ComplianceUnsatisfied)
	case ConnectionNotTraffic:
		return StatusNotCheckedAsTraffic
	default:
		return string(ComplianceNotAssessable)
	}
}

func isConnectionProblem(status string) bool {
	return status == string(ComplianceUnsatisfied) || status == StatusNoDocumentedPath
}

// sentence puts a full stop on a reason that has none.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasSuffix(s, ".") {
		return s
	}
	return s + "."
}

func (c ReviewedConnection) pair() string {
	if c.Call != nil {
		return fmt.Sprintf("%s to %s through %s", c.Call.From, c.Call.To, c.Call.Through)
	}
	return fmt.Sprintf("%s to %s", c.From, c.To)
}
