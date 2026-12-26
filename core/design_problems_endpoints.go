package core

import "slices"

// Private endpoints among the problems of a design: one as a way for a call that has none, and one that is drawn and does
// not do its job. Which service has an endpoint, and what one needs, is worked out by whoever has the list of services.

// reachPrivately is the repair that gives these calls a private endpoint, and the services it is for. It is none when one
// of them has no endpoint.
func (s search) reachPrivately(ir *IR, arrows []string) (repair, []string) {
	if s.Endpoints == nil {
		return repair{}, nil
	}
	names, line := s.Endpoints.Reachable(ir, arrows), ""
	return repair{label: "Reach " + joinWith(names, "and") + " privately", once: true, says: func(_, _ *sketch) string { return line },
		apply: func(d *sketch) {
			line = s.redraw(d, func(doc CanvasDocument) (CanvasDocument, string) { return s.Endpoints.Reach(doc, arrows) })
		}}, names
}

func (s search) redraw(d *sketch, change func(CanvasDocument) (CanvasDocument, string)) string {
	after, says := change(d.CanvasDocument)
	*d = *sketchOf(after, s.Facts)
	return says
}

// endpoints looks for drawn endpoints that the provider refuses, that stop a call, or that are not finished.
func (s search) endpoints(d *sketch) (out []found) {
	if s.Endpoints == nil {
		return nil
	}
	for _, w := range s.Endpoints.Wrong(d.CanvasDocument) {
		if w.Refused && w.Mend != "" && s.inTwoNetworks(d, w.ID) {
			continue // which of its subnets count is not known before it stands in one network
		}
		code := "endpoint"
		if w.NotFor != "" {
			code = "endpoint_service"
		}
		p := s.problem(ProblemMustFix, code, w.ID, "", w.ID)
		p.Arrows, p.Why = w.Arrows, w.Why
		switch name := d.name(w.ID); {
		case w.NotFor != "":
			p.Title = name + " is not the way to " + w.NotFor
		case w.Refused:
			p.Title = s.Facts.Provider + " refuses " + name
		case len(w.Arrows) > 0:
			p.Title = name + " stops " + plural(w.Calls, "connection", "connections")
		case len(w.Passing) > 0 && !(w.Maybe && w.Unfinished):
			goes := plural(w.Calls, "call goes", "calls go")
			if w.Maybe {
				goes = plural(w.Calls, "call", "calls") + " may go"
			}
			p.Level, p.Arrows, p.Title = ProblemAdvice, w.Passing, goes+" past "+name
		case w.Unfinished:
			p.Level, p.Arrows, p.Title = ProblemAdvice, slices.Concat(w.Arrows, w.Passing), name+" is not finished"
		default:
			p.Level, p.Title = ProblemAdvice, name+" needs a change"
		}
		if w.Mend != "" {
			line := ""
			p.repairs = []repair{{label: w.Mend, says: func(_, _ *sketch) string { return line },
				apply: func(d *sketch) {
					line = s.redraw(d, func(doc CanvasDocument) (CanvasDocument, string) { return s.Endpoints.Mend(doc, w) })
				}}}
		}
		out = append(out, p)
	}
	return out
}
