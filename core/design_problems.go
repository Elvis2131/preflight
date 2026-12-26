package core

import (
	"cmp"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// Finding what is wrong with a drawn design, and what puts it right.
//
// All of it is found at once. One fault often hides another: a rule cannot be judged while the ranges it names are wrong,
// and a second rule is never reached while the first one stops the traffic. So the design is looked at in stages: first
// the ranges, then the zones, then what stands where, then the rules traffic meets. Each stage looks at the design as it
// is once the faults found before it are repaired.
//
// A fix is only offered when it has been tried: it is applied to a copy, and there the problem has to be gone, no other
// may have come, and every connection that worked has to work still.

// ProblemFinder looks for problems in drawn designs.
type ProblemFinder struct {
	Facts    NetworkFacts
	Services ServiceCatalogue
	// Read turns a drawn design into the model the checks run on.
	Read func(CanvasDocument) *IR
	// Endpoints works out private endpoints. nil: none are offered, and nothing is said about the ones that are drawn.
	Endpoints PrivateEndpoints
}

// PrivateEndpoints is what the finder needs to know about private endpoints for the provider's services.
type PrivateEndpoints interface {
	// Reachable names the services these arrows call, when every one of them has a private endpoint.
	Reachable(ir *IR, arrows []string) []string
	// Reach draws what these calls need to go through private endpoints, and says what that was.
	Reach(doc CanvasDocument, arrows []string) (after CanvasDocument, says string)
	// Wrong lists the drawn endpoints that do not do their job.
	Wrong(doc CanvasDocument) []EndpointWrong
	// Mend puts one of them right as far as that needs nobody to decide, and says what it did.
	Mend(doc CanvasDocument, wrong EndpointWrong) (after CanvasDocument, says string)
}

// EndpointWrong is a drawn endpoint that does not do its job.
type EndpointWrong struct {
	ID string
	// Refused: the provider does not make it as it is drawn. Unfinished: it lacks something.
	Refused, Unfinished bool
	Why                 string
	// Arrows are the calls that stop at it.
	Arrows []string
	// Passing are the calls that are drawn through it, work, and take another way. Maybe: whether they do is not known.
	Passing []string
	Maybe   bool
	// Calls is how many calls Arrows are, or Passing when nothing stops. A call can be drawn as several arrows.
	Calls int
	// NotFor is what stands behind it on the drawing that it is not the way to, in the words of the title. Empty when it is
	// for all of it.
	NotFor string
	// Mend are the words for the button. Empty when only a person can put it right. MakeFor is the service it is made for
	// then, when that is another one.
	Mend, MakeFor string
}

// NetworkRules are the keys of NetworkFacts.Rules a problem or a hint may ask for.
var NetworkRules = []string{"network_size", "network_refused", "network_boundary", "networks_overlap", "networks_overlap_hub",
	"subnet_network", "subnet_size", "subnet_outside", "subnet_overlap", "subnet_boundary", "subnet_zone", "zone_region",
	"gateway_place", "no_way_out", "route_target",
	"acl_number", "acl_default", "acl_answers", "acl_address", "acl_order", "acl_no_match", "acl_number_used", "group_needed", "group_in", "group_out", "group_out_none"}

// repair is one way to put a problem right. It is tried before it is offered.
type repair struct {
	label string
	// says is asked for the design before and after, so that it can name what it filled in.
	says  func(before, after *sketch) string
	apply func(*sketch)
	// once: it solves every problem that has it. When it does nothing, it has been done already.
	once bool
}

// found is a problem with the repairs that may fix it, the best one first.
type found struct {
	DesignProblem
	repairs []repair
	// adds, for a network ACL, is the repair that only adds rules and leaves those that are there as they are.
	adds repair
	// hidden: it is about a part that only another repair draws, so it cannot be repaired by itself.
	hidden bool
	// byHand: its repairs take something away that only a person can judge, so they are not part of fixing all.
	byHand bool
	// eachCounts: each repair is an answer of its own, so each gets its button if there is any way to have it.
	eachCounts bool
}

// search is one look at one design.
type search struct {
	ProblemFinder
	workload Workload
}

// Find lists the problems of a design, the worst first. fixAll puts all of them that must be fixed right at once; it is
// nil when there are none, or when one of them has no fix or one that a person has to choose.
func (f ProblemFinder) Find(doc CanvasDocument, w Workload) (problems []DesignProblem, fixAll *DesignFix) {
	f.Services = f.Services.remembering()
	s := search{ProblemFinder: f, workload: w}
	doc = inOrder(doc)
	problems = []DesignProblem{}
	all, repaired := s.look(doc)
	if len(all) == 0 {
		return problems, nil
	}
	before := s.workingIn(doc)
	fixAll = s.fixAll(doc, repaired, all, before)
	works := s.tryAll(doc, all, before, outdatedRanges(doc, repaired))
	ir := s.Read(doc)
	calls := callsThroughEndpoints(ir, s.Services)
	for i, p := range all {
		p.Arrows = calls.partOfTheSame(ir, p.Arrows)
		p.Fixes = append(p.Fixes, works[i]...)
		if len(p.Fixes) == 0 && fixAll != nil && p.Level == ProblemMustFix && i < mostWithAll {
			// It hides behind another fault, so its own repair does nothing yet.
			label := "Fix this and what is in its way"
			if works[i] == nil && !p.hidden {
				label = fixAll.Label // or nobody tried it, because there are too many
			}
			p.Fixes = append(p.Fixes, DesignFix{Label: label, Says: fixAll.Says, Change: fixAll.Change})
		}
		problems = append(problems, p.DesignProblem)
	}
	return problems, fixAll
}

// fixAll is the change to the design with every repair, if nothing in it has to be fixed any more and everything that
// worked still works.
func (s search) fixAll(doc, repaired CanvasDocument, all []found, worked workingSet) *DesignFix {
	var labels []string
	for _, p := range all {
		if p.Level != ProblemMustFix {
			continue
		}
		if len(p.repairs) == 0 || p.byHand || p.Choose {
			return nil
		}
		labels = append(labels, lowerFirst(p.repairs[0].label))
	}
	if len(labels) == 0 {
		return nil
	}
	left, _ := s.look(inOrder(repaired))
	if slices.ContainsFunc(left, func(p found) bool { return p.Level == ProblemMustFix }) || !s.workingIn(repaired).hasAll(worked) {
		return nil
	}
	return &DesignFix{Label: "Fix all", Says: "All at once: " + joinWith(once(labels), "and") + ".", Change: changeTo(doc, repaired)}
}

// inOrder puts the parts in the order of their ids, so that the order they are listed in, which changes when somebody
// only moves one, makes no difference. A shorter id comes first: subnet-9 before subnet-10.
func inOrder(doc CanvasDocument) CanvasDocument {
	order := func(a, b string) int { return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b)) }
	doc = doc.Trimmed()
	doc.Edges = slices.Clone(doc.Edges)
	slices.SortStableFunc(doc.Nodes, func(a, b CanvasNode) int { return order(a.ID, b.ID) })
	slices.SortStableFunc(doc.Edges, func(a, b CanvasEdge) int { return order(a.ID, b.ID) })
	return doc
}

// mostWithAll is how many problems of one design can have the whole repair as their own. Each has a copy of it.
const mostWithAll = 20

// mostTried keeps the answer about a very large and very broken design a matter of seconds: a try takes as long as the
// design has parts times what is wrong with it. A design of 150 parts and arrows gets 400 tries, and one of 1000 gets 10.
const mostTried = 10_000_000

// tryAll gives, for each problem, those of its repairs that work. Every try is a look at the whole design and depends on
// no other one, so they run beside each other. When there are too many, the best repair of each problem comes first, in
// the order of the list, and the last ones are left without: they get theirs once there are fewer. nil means that none was tried.
func (s search) tryAll(doc CanvasDocument, all []found, worked workingSet, outdated map[string]bool) [][]DesignFix {
	type attempt struct{ problem, repair int }
	var attempts []attempt
	for i, p := range all {
		for j := range p.repairs {
			if !p.hidden {
				attempts = append(attempts, attempt{i, j})
			}
		}
	}
	slices.SortStableFunc(attempts, func(a, b attempt) int { return cmp.Compare(a.repair, b.repair) })
	parts := len(doc.Nodes) + len(doc.Edges)
	attempts = attempts[:min(len(attempts), max(5, mostTried/(parts*parts)))]
	fixes, works := make([]DesignFix, len(attempts)), make([]bool, len(attempts))
	var next atomic.Int64
	var running sync.WaitGroup
	var broken atomic.Value // a panic belongs to the caller, who can be told, and not to the whole program
	for range min(runtime.GOMAXPROCS(0), len(attempts)) {
		running.Go(func() {
			defer func() {
				if why := recover(); why != nil {
					broken.CompareAndSwap(nil, fmt.Sprint(why))
				}
			}()
			own := s
			own.Services = s.Services.remembering() // what is remembered is not shared
			for i := int(next.Add(1)) - 1; i < len(attempts); i = int(next.Add(1)) - 1 {
				p := all[attempts[i].problem]
				r := p.repairs[attempts[i].repair]
				fixes[i], works[i] = own.try(doc, all, worked, p.ID, r)
				works[i] = works[i] && !newRuleFor(outdated, doc, fixes[i].Change)
				if !works[i] && p.eachCounts {
					fixes[i], works[i] = own.tryWithTheRest(doc, worked, p, r) // it repairs the ranges before the rules for them
				}
			}
		})
	}
	running.Wait()
	if why := broken.Load(); why != nil {
		panic(why)
	}
	out := make([][]DesignFix, len(all))
	for i, a := range attempts {
		if out[a.problem] == nil {
			out[a.problem] = []DesignFix{}
		}
		if works[i] {
			out[a.problem] = append(out[a.problem], fixes[i])
		}
	}
	return out
}

// outdatedRanges are the ranges that no part has any more once the design is repaired.
func outdatedRanges(doc, repaired CanvasDocument) map[string]bool {
	out := map[string]bool{}
	for _, n := range doc.Nodes {
		out[asStored(n.CIDRBlock)] = n.CIDRBlock != ""
	}
	for _, n := range repaired.Nodes {
		delete(out, asStored(n.CIDRBlock))
	}
	return out
}

// newRuleFor reports whether a change has a new rule for one of these ranges. It would let others in, and nobody once the
// range is put right.
func newRuleFor(ranges map[string]bool, doc CanvasDocument, change CanvasChange) bool {
	if len(ranges) == 0 {
		return false
	}
	had := map[string][]string{}
	for _, n := range doc.Nodes {
		had[n.ID] = n.ruleRanges()
	}
	return slices.ContainsFunc(slices.Concat(change.ReplaceNodes, change.AddNodes), func(n CanvasNode) bool {
		return slices.ContainsFunc(n.ruleRanges(), func(cidr string) bool { return ranges[asStored(cidr)] && !slices.Contains(had[n.ID], cidr) })
	})
}

// ruleRanges are the ranges its rules are for.
func (n CanvasNode) ruleRanges() (out []string) {
	for _, r := range n.NACLRules {
		out = append(out, r.CIDRBlock)
	}
	for _, r := range n.SecurityGroupRules {
		out = append(out, r.CIDRBlocks...)
	}
	return out
}

// try applies a repair to a copy of the design and reports whether it does what a fix has to do.
func (s search) try(doc CanvasDocument, had []found, worked workingSet, id string, r repair) (DesignFix, bool) {
	before, after := sketchOf(doc, s.Facts), sketchOf(doc, s.Facts)
	r.apply(after)
	change := changeTo(doc, after.CanvasDocument)
	if change.Empty() {
		return DesignFix{}, false
	}
	has, _ := s.look(inOrder(after.CanvasDocument)) // as Find will look at it
	for _, p := range has {
		if p.ID == id || (p.Level == ProblemMustFix && !slices.ContainsFunc(had, func(h found) bool { return h.ID == p.ID && h.Level == ProblemMustFix })) {
			return DesignFix{}, false
		}
	}
	if !s.workingIn(after.CanvasDocument).hasAll(worked) {
		return DesignFix{}, false
	}
	return DesignFix{Label: r.label, Says: r.says(before, after), Change: change}, true
}

// tryWithTheRest is try for a repair that uncovers something else to fix, or has it in its way: it puts all of it right.
func (s search) tryWithTheRest(doc CanvasDocument, worked workingSet, p found, r repair) (DesignFix, bool) {
	chosen := sketchOf(doc, s.Facts)
	r.apply(chosen)
	rest, repaired := s.look(inOrder(chosen.CanvasDocument))
	p.repairs, p.Choose = []repair{r}, false
	fix := s.fixAll(doc, repaired, append([]found{p}, rest...), worked)
	if fix == nil {
		return DesignFix{}, false
	}
	fix.Label, fix.Says = r.label+", and fix the rest", r.says(sketchOf(doc, s.Facts), chosen)+" "+fix.Says
	return *fix, true
}

// workingSet are the arrows and journeys that get through.
type workingSet map[string]bool

func (w workingSet) hasAll(other workingSet) bool {
	for id := range other {
		if !w[id] {
			return false
		}
	}
	return true
}

func (s search) workingIn(doc CanvasDocument) workingSet {
	ir := s.Read(doc)
	out := workingSet{}
	run := newDesignRun(ir, s.Services, s.workload)
	for _, e := range run.trafficArrows() {
		if run.connection(e).Status == HopWorks {
			out["arrow "+e.ID+" from "+e.From+" to "+e.To] = true
		}
	}
	for i, j := range ComputeAllJourneyFlows(ir, s.Services, s.workload, nil) {
		if j.Flows && !j.NotAssessable {
			out[fmt.Sprintf("journey %d", i)] = true
		}
	}
	return out
}

// stages are the looks in the order in which one fault hides another.
func (s search) stages() []func(*sketch) []found {
	return []func(*sketch) []found{s.ranges, s.zones, s.oneNetwork, s.subnetNetworks, s.overlaps, s.routes, s.gateways, s.spread, s.standing, s.unreadableRules, s.endpoints, s.traffic}
}

// look finds the problems of a design. repaired is the design with the first repair of each one that must be fixed.
func (s search) look(doc CanvasDocument) (all []found, repaired CanvasDocument) {
	d := sketchOf(doc, s.Facts)
	for _, stage := range s.stages() {
		problems := stage(d)
		for _, p := range problems {
			if p.Level != ProblemMustFix || p.Choose {
				continue
			}
			for i, r := range p.repairs { // the first one that does something here
				next := d.copy()
				if r.apply(next); !changeTo(d.CanvasDocument, next.CanvasDocument).Empty() {
					*d, p.repairs[0], p.repairs[i] = *next, r, p.repairs[0]
					break
				}
				if r.once {
					break
				}
			}
		}
		all = append(all, problems...)
	}
	original := sketchOf(doc, s.Facts)
	for i := range all { // a part that only a repair would add is not in the design to look at
		p := &all[i]
		added := func(id string) bool { return original.node(id) == nil }
		p.hidden = slices.ContainsFunc(p.About, added)
		p.About = slices.DeleteFunc(p.About, added)
		p.Provenance = NewProvenance(KindDerived, "core/design_problems:"+p.ID)
		if p.Arrows == nil {
			p.Arrows = []string{}
		}
		p.Fixes = []DesignFix{}
	}
	slices.SortStableFunc(all, func(a, b found) int { return cmp.Compare(levelRank(a.Level), levelRank(b.Level)) })
	return all, d.CanvasDocument
}

func levelRank(l ProblemLevel) int {
	if l == ProblemMustFix {
		return 0
	}
	return 1
}

// problem starts a problem. key names it within its code: the part it belongs to.
func (s search) problem(level ProblemLevel, code, key, rule string, about ...string) found {
	p := found{DesignProblem: DesignProblem{ID: code + ":" + key, Code: code, Level: level, About: about}}
	if key == "" {
		p.ID = code
	}
	if r, ok := s.Facts.Rules[rule]; ok {
		p.Source = &r
	} else if slices.Contains(NetworkRules, rule) {
		p.Level = ProblemAdvice // the page no longer says so, or nobody has read it again yet
	}
	return p
}

// arrowsOf are the arrows for traffic that start or end at one of these parts, or at something that stands in one.
func (s search) arrowsOf(d *sketch, ids []string) []string {
	touched := map[string]bool{}
	for _, id := range ids {
		touched[id] = true
	}
	for grew := true; grew; {
		grew = false
		for _, e := range d.Edges {
			if e.Type == EdgeTypeContainedIn && touched[e.To] && !touched[e.From] {
				touched[e.From], grew = true, true
			}
		}
	}
	out := []string{}
	for _, e := range d.Edges {
		if drawnAsTraffic(Edge{Type: e.Type}) && (touched[e.From] || touched[e.To]) {
			out = append(out, e.ID)
		}
	}
	return out
}

func says(text string) func(_, _ *sketch) string {
	return func(_, _ *sketch) string { return text }
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
