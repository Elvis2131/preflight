package core

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
)

// The findings, a drawing, a trace, a simulation and a report all show what the evaluator says about a connection. They
// ask it here, so that one arrow has one answer wherever it is shown.

// answerConnection is the answer about the arrow e from source to dest. A zero Node is a component the design does not
// have. shared is an ID of the two that several components have, or "".
func answerConnection(cat ServiceCatalogue, e Edge, source, dest Node, shared string) ConnectionCheck {
	return answerQuestion(cat, ConnectionQuestionOf(e, source, dest), shared)
}

func answerQuestion(cat ServiceCatalogue, q ConnectionQuestion, shared string) ConnectionCheck {
	check := CheckConnection(cat, q)
	if shared != "" {
		prov := check.Provenance
		check = cannotSay(sharedIDReason(shared))
		check.Provenance = prov
	}
	return check
}

func sharedIDReason(id string) string {
	return fmt.Sprintf("More than one component of this design has the ID %q, so nobody can tell which one is meant.", id)
}

// sharedID returns the first of ids that several components of the design have, or "".
func sharedID(ir *IR, ids ...string) string {
	for _, id := range ids {
		seen := false
		for i := range ir.Nodes {
			if ir.Nodes[i].ID != id {
				continue
			}
			if seen {
				return id
			}
			seen = true
		}
	}
	return ""
}

func namesNothing(what, id string) string {
	return what + " " + strconv.Quote(id) + ", which is not in this design."
}

// arrowNamesNothing is the reason nobody can judge an arrow with an end the design does not have, or "".
func arrowNamesNothing(e Edge, fromOK, toOK bool) string {
	switch {
	case !fromOK:
		return namesNothing("The arrow starts at", e.From)
	case !toOK:
		return namesNothing("The arrow ends at", e.To)
	}
	return ""
}

// isService reports whether a component can be an end of traffic. Network parts and identities are judged by the
// routing and permission checks.
func isService(n Node) bool {
	return n.Type != NodeTypeNetworkBoundary && n.Type != NodeTypeIdentity
}

// roleOf is what the catalogue says about a component that its type does not: a part of the network, or an identity.
func (c ServiceCatalogue) roleOf(n Node) ServiceRole {
	s, _ := c.serviceOf(n)
	return s.Role
}

// serviceOf looks up the service a component names. ok is false when it names none, or one the catalogue does not list.
func (c ServiceCatalogue) serviceOf(n Node) (s CatalogueService, ok bool) {
	if n.Service == nil {
		return CatalogueService{}, false
	}
	return c.Service(n.Service.ID)
}

// passesOn reports whether a component is a part of the network, or an identity: traffic drawn to it is on its way to
// something else.
func (c ServiceCatalogue) passesOn(n Node) bool { return !isService(n) || c.roleOf(n) != "" }

// networkWays follows the arrows that leave the parts of the network.
type networkWays struct {
	passes map[string]bool // every component, and whether it passes traffic on
	next   map[string][]string
	found  map[string][]string
}

func newNetworkWays(ir *IR, cat ServiceCatalogue) networkWays {
	w := networkWays{passes: make(map[string]bool, len(ir.Nodes)), next: map[string][]string{}, found: map[string][]string{}}
	for _, n := range ir.Nodes {
		w.passes[n.ID] = cat.passesOn(n)
	}
	for _, e := range ir.Edges {
		if arrowCarries(e) && w.passes[e.From] {
			w.next[e.From] = append(w.next[e.From], e.To)
		}
	}
	return w
}

// arrowCarries reports whether an arrow says that data flows along it between two components.
func arrowCarries(e Edge) bool {
	_, isRoute := e.RawAttributes["destination_cidr"]
	return !isRoute && arrowTypeCarries(e.Type)
}

func arrowTypeCarries(t EdgeType) bool { return flowEdgeType(t) || t == EdgeTypeReplicatesTo }

// beyond lists the services the traffic goes on to from one part of the network, sorted.
func (w networkWays) beyond(part string) []string {
	if found, done := w.found[part]; done {
		return found
	}
	var found []string
	seen := map[string]bool{part: true}
	for queue := []string{part}; len(queue) > 0; queue = queue[1:] {
		for _, to := range w.next[queue[0]] {
			passes, ok := w.passes[to]
			if !ok || seen[to] {
				continue
			}
			seen[to] = true
			if passes {
				queue = append(queue, to)
			} else {
				found = append(found, to)
			}
		}
	}
	sort.Strings(found)
	w.found[part] = found
	return found
}

// goesOnTo is the answer about an arrow from a service to a part of the network that leads on to other services. The
// arrows do not say which sender talks to which receiver, so it cannot be judged.
func goesOnTo(from string, reaches []string) ConnectionCheck {
	check := cannotSay(fmt.Sprintf("Traffic goes on from there to %s, and the arrows do not say which service sends to which. Draw an arrow from %s to the service it sends to.", someOf(reaches), from))
	check.Provenance = NewProvenance(KindDerived, "core/connection_review:through-network")
	return check
}

// someOf names the first few of a list, and says how many more there are.
func someOf(names []string) string {
	const shown = 5
	if len(names) <= shown {
		return joinWith(names, "and")
	}
	return joinWith(append(slices.Clone(names[:shown]), fmt.Sprintf("%d more", len(names)-shown)), "and")
}

// judgedPair is the answer about traffic from one component to another, and the arrow it is about.
type judgedPair struct {
	from, to Node
	hop      Hop // the type and purpose of the arrow
	check    ConnectionCheck
}

// verdictRank orders the answers of several arrows between the same two components: the traffic may use any of them.
func verdictRank(v ConnectionVerdict) int {
	return slices.Index([]ConnectionVerdict{ConnectionNotTraffic, ConnectionNotSupported, ConnectionNoDocumentedPath, ConnectionNotAssessable, ConnectionPossible}, v)
}

// judgePair asks about traffic from one component to another as the design draws it. When several arrows join the two,
// the best answer counts. A pair nobody drew is asked about with no purpose.
func judgePair(ir *IR, cat ServiceCatalogue, lookups []string, from, to Node, shared string) judgedPair {
	var best judgedPair
	for i, h := range asDrawn(ir, lookups, Hop{From: from.ID, To: to.ID}) {
		check := answerConnection(cat, h.edge(), from, to, shared)
		if i == 0 || verdictRank(check.Verdict) > verdictRank(best.check.Verdict) {
			best = judgedPair{from, to, h, check}
		}
	}
	return best
}

// journeySteps says, for each position of a journey's path, which services its traffic goes on to when it passes a part
// of the network there. A journey says who talks to whom: the service before that part, with the service after it.
func journeySteps(ir *IR, cat ServiceCatalogue, groups [][]string) (onward [][]string) {
	onward = make([][]string, len(groups))
	for i := len(groups) - 2; i >= 0; i-- {
		var here []string
		if i+2 < len(groups) && allNameResolution(ir, groups[i+1], nil) {
			onward[i] = onward[i+1] // a name is looked up there, and the traffic goes to what comes after it
			continue
		}
		passes := false
		for _, id := range groups[i+1] {
			if passesOnID(ir, cat, id) {
				passes = true
			} else if id != JourneyInternetSentinel {
				here = append(here, id)
			}
		}
		if passes {
			here = append(here, onward[i+1]...)
		}
		onward[i] = sortedUnique(here)
	}
	return onward
}

// servicesBetween pairs the services on either side of a hop with a part of the network at one end. It is empty for a hop
// between two services, and when a side has none.
func servicesBetween(ir *IR, cat ServiceCatalogue, from, to string, sending, onward []string) (pairs [][2]string) {
	fromPasses, toPasses := passesOnID(ir, cat, from), passesOnID(ir, cat, to)
	if !fromPasses && !toPasses {
		return nil
	}
	if !fromPasses {
		sending = []string{from}
	}
	if !toPasses {
		onward = []string{to}
	}
	for _, f := range sending {
		for _, t := range onward {
			if f != JourneyInternetSentinel && f != t {
				pairs = append(pairs, [2]string{f, t})
			}
		}
	}
	return pairs
}

// passesOnID is passesOn for a component by its ID. One the design does not have passes nothing on.
func passesOnID(ir *IR, cat ServiceCatalogue, id string) bool {
	n, ok := findNode(ir, id)
	return ok && cat.passesOn(n)
}

// sendersThrough lists the services whose traffic is in the parts of the network among here: those that just sent it
// there, and those whose traffic was on its way already.
func sendersThrough(ir *IR, cat ServiceCatalogue, before, sending, here []string) []string {
	if !slices.ContainsFunc(here, func(id string) bool { return passesOnID(ir, cat, id) }) {
		return nil
	}
	out := slices.Clone(sending)
	for _, id := range before {
		if id != JourneyInternetSentinel && !passesOnID(ir, cat, id) {
			out = append(out, id)
		}
	}
	return sortedUnique(out)
}
