package journeyrun

// The sentences about a test as a whole.

import (
	"fmt"
	"strings"

	"preflight/validate/traffic"
)

func stepSays(i, of int, to string) string {
	return fmt.Sprintf("Step %d of %d: waiting for %s", i+1, of, to)
}

// stoppedSays says where a test stopped and why. says is a sentence about a part (traffic.Problem), and mostly it begins with the name of
// the one that is the cause.
func stoppedSays(name, says string) string {
	if rest, ok := strings.CutPrefix(says, name+" "); ok {
		return "Stopped at " + name + ", which " + rest
	}
	return "Stopped at " + name + ". " + says
}

// finish says how a test ended whose hops all have their status.
func (r *run) finish() {
	unseen, lastPart := 0, len(r.groups)-1
	for _, h := range r.res.Hops {
		if h.Status == CantTestLocally {
			unseen++
		}
	}
	entry := r.in.name(r.entry)
	switch c := r.res.Culprit; {
	case c != nil:
		r.close(traffic.OutcomeStopped, stoppedSays(r.in.name(c.NodeID), c.Says))
	case r.late != "":
		r.close(traffic.OutcomeUnclear, fmt.Sprintf("The test ran out of time after %s, before %s showed anything.", r.in.Limit, r.late))
	case r.last < 0 && r.at < lastPart:
		r.close(traffic.OutcomeUnclear, strings.TrimSuffix(r.res.Entry.Reason, ".")+", and what comes after it cannot be seen here.")
	case r.last < 0:
		r.close(traffic.OutcomePassed, "It works: "+entry+" got it"+after(r.res.Entry.MeasuredMs, unseen, len(r.res.Hops)))
	default:
		h, works := r.res.Hops[r.last], "It works: "
		if r.group[r.last]+1 < lastPart {
			works = "It works as far as can be seen here: "
		}
		r.close(traffic.OutcomePassed, works+r.in.name(h.To)+" got it"+after(h.MeasuredMs, unseen, len(r.res.Hops)))
	}
}

// after ends the sentence about a test that worked.
func after(ms *int64, unseen, of int) string {
	s := fmt.Sprintf(" %d ms after the test was sent, on this computer", *ms)
	switch {
	case unseen == 1:
		s += fmt.Sprintf("; 1 of %d arrows cannot be seen here", of)
	case unseen > 1:
		s += fmt.Sprintf("; %d of %d arrows cannot be seen here", unseen, of)
	}
	return s + "."
}
