// Private endpoints for core.ProblemFinder: the ones that are drawn and do not do their job, and one as a way for a call
// that has none. Both are what the settings of an endpoint and an arrow say too, and the repairs are their plans.
package server

import (
	"slices"
	"strings"

	"preflight/core"
	"preflight/ingest"
	"preflight/providers"
)

type privateEndpoints struct {
	registry providers.Registry
	cat      core.ServiceCatalogue
}

// called are the services with a private endpoint that these arrows call and do not reach, with an arrow for each. all is
// false when one of the arrows calls something else.
func (p privateEndpoints) called(ir *core.IR, arrows []string) (services []core.CatalogueService, by map[string]string, all bool) {
	by, all = map[string]string{}, true
	resources := endpointResources(p.registry, p.cat)
	seen := map[string]bool{}
	for _, c := range core.CallsToServices(ir, p.cat) {
		if !slices.Contains(arrows, c.EdgeID) {
			continue
		}
		seen[c.EdgeID] = true
		called, _ := irNode(ir, c.Network.ServiceWay.Service)
		s, address := addressOf(p.cat, called.Service.ID)
		if address == nil || len(kindsOf(s, address, resources[s.Provider])) == 0 {
			all = false
		} else if c.Network.ServiceWay.Answer != core.NetworkOpen && by[s.ID] == "" {
			services, by[s.ID] = append(services, s), c.EdgeID
		}
	}
	slices.SortFunc(services, func(a, b core.CatalogueService) int {
		return strings.Compare(providers.ShortName(a.Name), providers.ShortName(b.Name))
	})
	return services, by, all && !slices.ContainsFunc(arrows, func(a string) bool { return !seen[a] })
}

func (p privateEndpoints) Reachable(ir *core.IR, arrows []string) (names []string) {
	services, _, all := p.called(ir, arrows)
	if !all {
		return nil
	}
	for _, s := range services {
		names = append(names, providers.ShortName(s.Name))
	}
	return names
}

func (p privateEndpoints) Reach(doc core.CanvasDocument, arrows []string) (core.CanvasDocument, string) {
	services, by, _ := p.called(ingest.DeriveCanvasIR(doc, p.registry), arrows)
	var says []string
	for _, s := range services {
		plan, err := PlanEndpoint(EndpointPlanRequest{Canvas: doc, Service: s.ID, Arrow: by[s.ID]})
		if err != nil {
			continue // the call still finds no way then, and the repair is not offered
		}
		doc, says = plan.Change.ApplyTo(doc), append(says, plan.Says)
	}
	return doc, strings.Join(says, " ")
}

func (p privateEndpoints) Wrong(doc core.CanvasDocument) (wrong []core.EndpointWrong) {
	if !p.drawnIn(doc) {
		return nil
	}
	ir := ingest.DeriveCanvasIR(doc, p.registry)
	calls := core.CallsToServices(ir, p.cat)
	for _, e := range drawnEndpoints(calls, ir, p.cat, labelsOnDrawing(doc)) {
		if !e.Refused && !e.Unfinished && e.Fix == "" {
			continue
		}
		w := core.EndpointWrong{ID: e.NodeID, Refused: e.Refused, Unfinished: e.Unfinished, Arrows: []string{}, Mend: e.Fix}
		if e.Name == "" {
			w.Mend, w.MakeFor = p.meantFor(e.NodeID, calls, ir)
		}
		_, why, refused := strings.Cut(e.Says, " refuses it: ")
		if w.Why = e.Says; refused {
			w.Why = capital(why)
		}
		var maybe []string
		stopped, passing, may := map[[2]string]bool{}, map[[2]string]bool{}, map[[2]string]bool{}
		for _, c := range calls {
			way := c.Network.ServiceWay
			called, _ := irNode(ir, way.Service)
			call := [2]string{way.Caller, way.Service}
			s, _ := addressOf(p.cat, called.Service.ID)
			meant := w.MakeFor != "" && c.Call != nil && c.Call.Through == e.NodeID
			switch {
			case !meant && (e.Service == "" || s.ID != e.Service):
			case meant && way.Answer != core.NetworkOpen && way.At != e.NodeID && !findsNoWay(c, e.NodeID): // stopped elsewhere
			case way.Answer != core.NetworkOpen:
				w.Arrows, stopped[call] = append(w.Arrows, c.EdgeID), true
			case goesPast(c, e.NodeID) && way.MayGoThrough(e.NodeID):
				maybe, may[call] = append(maybe, c.EdgeID), true
			case goesPast(c, e.NodeID):
				w.Passing, passing[call] = append(w.Passing, c.EdgeID), true
			}
		}
		if len(passing) == 0 {
			w.Passing, w.Maybe, passing = maybe, len(may) > 0, may
		}
		if w.Calls = len(stopped); w.Calls == 0 {
			w.Calls = len(passing)
		}
		slices.Sort(w.Arrows)
		slices.Sort(w.Passing)
		wrong = append(wrong, w)
	}
	return append(wrong, p.notFor(doc, ir)...)
}

// meantFor is the button for an endpoint that does not say what it is for, when every call drawn through it is one to the
// same service.
func (p privateEndpoints) meantFor(endpoint string, calls []core.CheckedConnection, ir *core.IR) (label, service string) {
	resources := endpointResources(p.registry, p.cat)
	for _, c := range calls {
		if c.Call == nil || c.Call.Through != endpoint {
			continue
		}
		called, _ := irNode(ir, c.Network.ServiceWay.Service)
		s, address := addressOf(p.cat, called.Service.ID)
		if (service != "" && s.ID != service) || len(kindsOf(s, address, resources[s.Provider])) == 0 {
			return "", ""
		}
		label, service = makeFor(s), s.ID
	}
	return label, service
}

func makeFor(s core.CatalogueService) string {
	return "Make it an endpoint for " + providers.ShortName(s.Name)
}

// goesPast reports whether a call that is drawn through an endpoint takes another way.
func goesPast(c core.CheckedConnection, endpoint string) bool {
	return c.Call != nil && c.Call.Through == endpoint && len(c.Network.ServiceWay.Through) > 0 && !slices.Contains(c.Network.ServiceWay.Through, endpoint)
}

// findsNoWay reports whether a call that is drawn through an endpoint finds no way at all, neither there nor elsewhere.
func findsNoWay(c core.CheckedConnection, endpoint string) bool {
	way := c.Network.ServiceWay
	return c.Call != nil && c.Call.Through == endpoint && way.Answer != core.NetworkOpen && (way.Step == "route_selection" || way.Step == "public_address")
}

// notFor lists the endpoints that are drawn in front of a service they are not for.
func (p privateEndpoints) notFor(doc core.CanvasDocument, ir *core.IR) (wrong []core.EndpointWrong) {
	names, resources := labelsOnDrawing(doc), endpointResources(p.registry, p.cat)
	for _, n := range core.EndpointsNotFor(ir, p.cat) {
		own, address := addressOf(p.cat, n.IsFor)
		var are []string
		var offered []core.CatalogueService // the services behind it that have an endpoint
		for _, id := range n.Services {
			part, _ := irNode(ir, id)
			s, a := addressOf(p.cat, part.Service.ID)
			are = append(are, names[id]+" is "+providers.ShortName(s.Name))
			if a != nil && len(kindsOf(s, a, resources[s.Provider])) > 0 {
				offered = append(offered, s)
			}
		}
		w := core.EndpointWrong{ID: n.Endpoint, Arrows: n.Arrows, NotFor: inWords(namesOf(names, n.Services)),
			Why: "It is a " + endpointWord(address) + " for " + providers.ShortName(own.Name) + ", and " + inWords(are) + "."}
		all := len(offered) == len(n.Services)
		one := all && !slices.ContainsFunc(offered, func(s core.CatalogueService) bool { return s.ID != offered[0].ID })
		switch {
		case one && !n.Shared:
			w.Mend, w.MakeFor = makeFor(offered[0]), offered[0].ID
		case all && len(offered) == 1:
			w.Why += " " + w.NotFor + " needs an endpoint of its own."
		case one:
			w.Why += " They need an endpoint of their own."
		case all:
			w.Why += " Each of them needs an endpoint of its own."
		case n.Shared && len(n.Callers) > 1:
			w.Why += " Draw the arrow to " + w.NotFor + " straight from the service that sends to it."
		default:
			w.Why += " Draw the arrow straight from " + inWords(namesOf(names, n.Callers)) + " to " + w.NotFor + "."
		}
		wrong = append(wrong, w)
	}
	return wrong
}

func (p privateEndpoints) Mend(doc core.CanvasDocument, w core.EndpointWrong) (core.CanvasDocument, string) {
	mend := func(req EndpointPlanRequest) (core.CanvasDocument, string) {
		req.Canvas, req.Endpoint = doc, w.ID
		plan, err := PlanEndpoint(req)
		if err != nil {
			return doc, ""
		}
		return plan.Change.ApplyTo(doc), plan.Says
	}
	ir := ingest.DeriveCanvasIR(doc, p.registry)
	for _, e := range drawnEndpoints(core.CallsToServices(ir, p.cat), ir, p.cat, labelsOnDrawing(doc)) {
		switch {
		case e.NodeID != w.ID:
		case w.MakeFor != "":
			if e.Name == "" && e.Kind != "" { // keep the kind it says it is, when the service has that one
				if after, says := mend(EndpointPlanRequest{Service: w.MakeFor, Kind: e.Kind}); says != "" {
					return after, says
				}
			}
			return mend(EndpointPlanRequest{Service: w.MakeFor})
		default:
			return mend(EndpointPlanRequest{Service: e.Service, Kind: e.Kind, Name: e.Name})
		}
	}
	return doc, ""
}

// drawnIn reports whether the design has a private endpoint at all, before anything is read.
func (p privateEndpoints) drawnIn(doc core.CanvasDocument) bool {
	return slices.ContainsFunc(doc.Nodes, func(n core.CanvasNode) bool { return p.registry[n.ServiceID].ServiceEndpoint != nil })
}
