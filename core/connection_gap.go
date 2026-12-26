package core

import (
	"slices"
	"strings"
)

// GapKind says what a connection that could not be checked is waiting for, and so who can do something about it.
type GapKind string

const (
	GapPort    GapKind = "port"    // nobody says which port it uses
	GapPurpose GapKind = "purpose" // nobody says what it is for, and the answer depends on that
	GapSetting GapKind = "setting" // a setting nobody states decides it
	GapPlace   GapKind = "place"   // a part is in no subnet
	GapDesign  GapKind = "design"  // something else in the design leaves it open
	// GapPreflight: Preflight does not know enough, and nothing in the design would change that.
	GapPreflight GapKind = "preflight"
)

// ConnectionGap is what is missing for an answer. It repeats a reason the answer has, sorted by what can be done about it.
type ConnectionGap struct {
	Kind GapKind `json:"kind" jsonschema:"enum=port,enum=purpose,enum=setting,enum=place,enum=design,enum=preflight,description=port: nobody says which port. purpose: nobody says what the connection is for. setting: a setting nobody states decides it. place: a part is in no subnet. design: something else in the design leaves it open. preflight: Preflight does not know enough and nothing in the design would change that."`
	// About are the parts it is about.
	About []string `json:"about"`
	// Reason is the same text for every connection with the same gap, so that it needs saying once.
	Reason string `json:"reason"`
}

const throughTheNetwork = "Preflight can't follow traffic through gateways and other parts of the network yet"

// undecided reports whether a status is no answer.
func (s HopStatus) undecided() bool { return s == HopNetworkNotChecked || s == HopCouldNotCheck }

// gap is what is missing for the answer c to a hop, or nil when it has one. A connection whose port is missing gets its
// gap where the port is asked for.
func (d designRun) gap(hop Hop, c CheckedConnection) *ConnectionGap {
	if !c.Status.undecided() {
		return nil
	}
	ends := []string{c.From, c.To}
	out := &ConnectionGap{Kind: GapDesign, About: ends, Reason: strings.TrimPrefix(c.Network.Reason, notCheckedBecause)}
	if c.Network.At != "" {
		out.About = []string{c.Network.At}
	}
	source, _ := findNode(d.ir, hop.From)
	dest, _ := findNode(d.ir, hop.To)
	verdict := ConnectionPossible
	if c.Check != nil {
		verdict = c.Check.Verdict
	}
	parts := slices.DeleteFunc(slices.Clone(ends), func(id string) bool { return !d.networkPart(id) })
	passes := verdict == ConnectionNotTraffic || (verdict == ConnectionNotAssessable && len(c.Check.MissingSettings) == 0)
	switch {
	case passes && len(parts) > 0:
		return &ConnectionGap{Kind: GapPreflight, About: parts, Reason: throughTheNetwork}
	case verdict == ConnectionNotTraffic:
		out.About, out.Reason = ends, c.Check.Reason
	case verdict == ConnectionNotAssessable:
		out.About, out.Reason = ends, c.Check.Reason
		switch {
		case len(c.Check.MissingSettings) > 0:
			out.Kind = GapSetting
		case d.purposeSettles(hop, source, dest):
			out.Kind = GapPurpose
		case !d.settingUnread(source) && !d.settingUnread(dest):
			out.Kind = GapPreflight
		}
	case c.Network.Step == stepCapability && d.purposeDecides(hop):
		out.Kind, out.About, out.Reason = GapPurpose, ends, "Whether this works depends on what it is for, and the design does not say"
	case c.Network.Step == stepCapability:
		out.Kind = GapPreflight
		if nowhere := callFromNowhereKnown(c.Network.At); c.Network.Reason == trafficNotModelled(c.Network.At) {
			out.Reason = "Preflight can't follow traffic to or from " + c.Network.At + " yet"
		} else if strings.HasPrefix(c.Network.Reason, nowhere) {
			out.Reason = nowhere
		}
	case c.Network.Step == stepOpener:
		out.Kind, out.About = GapPurpose, ends
	default:
		var apart []string
		for _, id := range ends {
			if _, unknown := trafficSubnets(d.ir, id); unknown == inNoSubnet(id) {
				apart = append(apart, id)
			}
		}
		if slices.ContainsFunc(apart, func(id string) bool { return strings.Contains(c.Network.Reason, inNoSubnet(id)) }) {
			are := " is"
			if len(apart) > 1 {
				are = " are"
			}
			return &ConnectionGap{Kind: GapPlace, About: apart, Reason: joinWith(apart, "and") + are + " in no subnet, so nobody can tell which way this traffic goes"}
		}
	}
	return out
}

func (d designRun) networkPart(id string) bool {
	n, ok := findNode(d.ir, id)
	if !ok {
		return false
	}
	if n.Service != nil {
		if s, known := d.cat.Service(n.Service.ID); known && s.Role != "" {
			return s.Role == RoleNetworkPart
		}
	}
	return n.Type == NodeTypeNetworkBoundary
}

// purposeSettles reports whether saying what an arrow is for would get an answer about the two services.
func (d designRun) purposeSettles(hop Hop, source, dest Node) bool {
	return hop.Purpose == "" && slices.ContainsFunc(connectionUses, func(use string) bool {
		hop.Purpose = ConnectionPurpose(use)
		return CheckConnection(d.cat, hop.question(source, dest)).Verdict != ConnectionNotAssessable
	})
}

// purposeDecides reports whether saying what an arrow is for would tell whether its traffic gets there.
func (d designRun) purposeDecides(hop Hop) bool {
	return hop.Purpose == "" && slices.ContainsFunc(connectionUses, func(use string) bool {
		hop.Purpose = ConnectionPurpose(use)
		status := hopStatus(CheckHop(d.ir, d.cat, hop))
		return status == HopWorks || status == HopBlocked
	})
}

// settingUnread reports whether the design states a setting of a part that could not be read.
func (d designRun) settingUnread(n Node) bool {
	return n.Service != nil && slices.ContainsFunc(n.Service.Settings, func(s NodeServiceSetting) bool { return strings.TrimSpace(s.Value) == "" })
}

// suggestedPorts are ports to offer when nobody says which one a connection uses, the most likely first: the only one the
// rules at both ends let it through on, then those documented, then those of other traffic to the same part, then the one
// in the provider's own example of this connection.
func (d designRun) suggestedPorts(hop Hop, callee string, documented []SuggestedPort, elsewhere []statedPort, ways []ConnectionWay) []SuggestedPort {
	var out []SuggestedPort
	add := func(p SuggestedPort) {
		if !slices.ContainsFunc(out, func(o SuggestedPort) bool { return samePort(o, p) }) {
			out = append(out, p)
		}
	}
	if port := d.onlyOpenPort(hop); port > 0 {
		add(SuggestedPort{Number: port, Protocol: "tcp", Evidence: []ConnectionEvidence{},
			Provenance: NewProvenance(KindDerived, "core/connection_gap:only_open_port").WithReason("It is the only one the rules between them let through")})
	}
	for _, p := range documented {
		add(p)
	}
	for _, p := range elsewhere {
		add(SuggestedPort{Number: p.number, Protocol: p.protocol, Evidence: []ConnectionEvidence{},
			Provenance: NewProvenance(KindStated, "workload.journeys").WithReason("Other traffic to " + callee + " uses it")})
	}
	for _, w := range ways {
		if w.example != nil {
			add(SuggestedPort{Number: w.example.Number, Protocol: "tcp", Evidence: w.example.Evidence,
				Provenance: NewProvenance(KindAssumed, firstURL(w.example.Evidence)).WithReason("The provider's own example uses it")})
		}
	}
	return out
}

// onlyOpenPort is the one TCP port on which a connection works, or 0 when there is none or more than one.
func (d designRun) onlyOpenPort(hop Hop) int {
	source, _ := findNode(d.ir, hop.From)
	dest, _ := findNode(d.ir, hop.To)
	run := hopRun{ir: d.ir, cat: d.cat, hop: hop, source: source, dest: dest}
	ports, only := run.portsToTry(source, dest), 0
	for i, p := range ports { // each stands for the ports up to the next one
		hop.Protocol, hop.Port = "tcp", p
		if !CheckHop(d.ir, d.cat, hop).Allowed {
			continue
		}
		if last := i == len(ports)-1; only > 0 || (last && p != 65535) || (!last && ports[i+1] != p+1) {
			return 0
		}
		only = p
	}
	return only
}
