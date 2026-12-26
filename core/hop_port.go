package core

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// HopPort says what is known about the port of a connection before anybody states one.
type HopPort struct {
	// Needed is false when the port plays no part in the answer. WhyNot then says why.
	Needed bool
	WhyNot string
	// Defaults are the documented default ports of the end being called. They are suggestions, tagged assumed.
	Defaults []SuggestedPort
	// DependsOn says which default goes with which choice, when the design leaves open the setting that decides it and
	// Defaults is empty.
	DependsOn string
	// Settings are the settings DependsOn is about. Stating them would give a default port.
	Settings []MissingSetting
	// WouldNotSettle is why there is no point in asking for the port: with any port the answer would still not be known.
	WouldNotSettle string
	// callees are the components a port is checked on. More than one when either end may open the connection.
	callees []string
}

// Callee is the component whose port this is: the end being called, which is the source when the target opens the
// connection. Empty when no port is checked, or when either end may be called.
func (p HopPort) Callee() string {
	if len(p.callees) != 1 {
		return ""
	}
	return p.callees[0]
}

// PortForConnection looks up the port of the connection the design draws between two components. lookups are the DNS
// records resolved on the way from one to the other.
func PortForConnection(ir *IR, cat ServiceCatalogue, from, to string, lookups []string) HopPort {
	source, fromOK := findNode(ir, from)
	dest, toOK := findNode(ir, to)
	if !fromOK || !toOK {
		hop := Hop{From: from, To: to}
		return HopPort{Needed: true, callees: []string{to}, WouldNotSettle: portWouldNotSettle(ir, cat, hop, onAnyProtocol(ir, cat, hop))}
	}
	var out HopPort
	asked := false
	for _, hop := range asDrawn(ir, lookups, Hop{From: from, To: to}) {
		p := portOfHop(ir, cat, hop, source, dest)
		if p.Needed {
			asked = asked || p.WouldNotSettle == ""
			out.WouldNotSettle = cmp.Or(out.WouldNotSettle, p.WouldNotSettle)
		}
		out.Needed = out.Needed || p.Needed
		if p.WhyNot != "" {
			out.WhyNot = p.WhyNot
		}
		out.Defaults = append(out.Defaults, p.Defaults...)
		if out.DependsOn == "" {
			out.DependsOn, out.Settings = p.DependsOn, p.Settings
		}
		out.callees = append(out.callees, p.callees...)
	}
	out.callees = sortedUnique(out.callees)
	out.Defaults = eachPortOnce(out.Defaults)
	if len(out.Defaults) > 0 {
		out.DependsOn, out.Settings = "", nil
	}
	if asked {
		out.WouldNotSettle = ""
	}
	if out.Needed {
		out.WhyNot = ""
	}
	return out
}

// portOfHop is PortForConnection for one arrow.
func portOfHop(ir *IR, cat ServiceCatalogue, hop Hop, source, dest Node) HopPort {
	check := CheckConnection(cat, hop.question(source, dest))
	run := hopRun{ir: ir, cat: cat, hop: hop, source: source, dest: dest}
	out := HopPort{Defaults: check.Ports}
	openers := []ConnectionOpener{OpenerSource}
	switch check.Verdict {
	case ConnectionPossible:
		ways, _ := waysToCheck(check.Ways, hop)
		if openers = openersOf(ways); onlyALookup(ways) {
			openers = nil
			out.WhyNot = "the name leads to " + dest.ID + ", and whoever looks it up connects there itself"
		}
	case ConnectionNoDocumentedPath, ConnectionNotSupported:
		openers = nil
		out.WhyNot = "the connection itself is the problem, so no port is checked"
	}
	for _, o := range openers {
		callee := dest
		if o == OpenerTarget {
			callee = source
		}
		switch {
		case o == OpenerServiceSide:
			out.WhyNot = "the provider delivers this on its own network, so no port is checked"
		case run.callsProvider(callee):
			out.WhyNot = "calls to " + callee.ID + " go to an address the provider runs, so the design states no port for them"
			if a := run.serviceAddress(callee); a != nil {
				out.WhyNot = fmt.Sprintf("calls to %s go to an address the provider runs, always on port %d", callee.ID, a.Port.Number)
			}
		default:
			out.Needed = true
			out.callees = append(out.callees, callee.ID)
			if len(out.Defaults) == 0 && out.DependsOn == "" {
				out.DependsOn, out.Settings = run.defaultDependsOn(callee)
				for i := range out.Settings {
					if out.Settings[i].End = "target"; o == OpenerTarget {
						out.Settings[i].End = "source"
					}
				}
			}
		}
	}
	if out.Needed {
		out.WhyNot = ""
		if len(out.Defaults) == 0 {
			out.WouldNotSettle = portWouldNotSettle(ir, cat, hop, onAnyProtocol(ir, cat, hop))
		}
	}
	return out
}

// portWouldNotSettle is why stating a port would leave the answer to a hop as open as it is, or "" when a port would
// settle it or nobody can tell. t is the answer without one.
func portWouldNotSettle(ir *IR, cat ServiceCatalogue, hop Hop, t Trace) string {
	switch {
	case t.Connection != nil && t.Connection.Verdict == ConnectionNotAssessable:
		return strings.TrimSuffix(t.Connection.Reason, ".")
	case t.Network != NetworkCouldNotCheck, t.NetworkStep == stepPort:
		return ""
	case t.NetworkStep == stepOpener, t.NetworkStep == stepWays: // the ways it can work get different answers, and a port may make them agree
		run := hopRun{ir: ir, cat: cat, hop: hop}
		run.source, _ = findNode(ir, hop.From)
		run.dest, _ = findNode(ir, hop.To)
		hop.Protocol = t.Protocol
		if slices.ContainsFunc(run.portsToTry(run.source, run.dest), func(p int) bool {
			hop.Port = p
			return !traceUndecidable(CheckHop(ir, cat, hop))
		}) {
			return ""
		}
	}
	return t.NetworkReason
}

// defaultDependsOn says which default port the provider uses for which choice, when the design leaves open the setting
// of callee that decides it, and lists that setting. It is "" when no setting does.
func (r hopRun) defaultDependsOn(callee Node) (string, []MissingSetting) {
	service, choices, doors, _ := r.frontDoors(callee)
	ports := make([][]int, len(doors))
	var every []int
	for i, d := range doors {
		for _, a := range d.takes {
			if a.Port != nil && a.Kind != TrafficManagementAPI {
				ports[i] = append(ports[i], a.Port.Number)
			}
		}
		slices.Sort(ports[i])
		every = append(every, ports[i]...)
	}
	var deciding []int
	var labels []string
	var settings []MissingSetting
	for i, c := range choices {
		decides := false
		for a := range doors {
			for b := a + 1; b < len(doors); b++ {
				decides = decides || (!slices.Equal(ports[a], ports[b]) && differOnlyAt(doors[a].settings, doors[b].settings, i))
			}
		}
		if decides {
			deciding, labels = append(deciding, i), append(labels, c.setting.Label)
			m := MissingSetting{ServiceID: service.ID, Key: c.setting.Key, Label: c.setting.Label}
			for _, v := range c.setting.Values {
				m.Values = append(m.Values, MissingSettingChoice{Value: v.Value, Label: v.Label})
			}
			settings = append(settings, m)
		}
	}
	if len(labels) == 0 {
		return "", nil
	}
	uses := cmp.Or(service.ProviderName, "The provider") + " uses "
	if len(labels) > 1 {
		slices.Sort(every)
		return fmt.Sprintf("%s%s, depending on the %s. Say which ones %s has", uses, portNumbers(slices.Compact(every), "or"), joinWith(labels, "and"), callee.ID), settings
	}

	// One setting decides: name the choices each default port is for.
	setting := choices[deciding[0]].setting
	var order []string
	choicesOf := map[string][]string{}
	for _, v := range setting.Values {
		var numbers []int
		for i, d := range doors {
			if d.settings[deciding[0]] == v.Value {
				numbers = append(numbers, ports[i]...)
			}
		}
		slices.Sort(numbers)
		key := portNumbers(slices.Compact(numbers), "or")
		if len(choicesOf[key]) == 0 && key != "" {
			order = append(order, key)
		}
		choicesOf[key] = append(choicesOf[key], v.Label)
	}
	var parts []string
	for _, key := range order {
		parts = append(parts, key+" for "+joinWith(choicesOf[key], "and"))
	}
	none := ""
	if rest := choicesOf[""]; len(rest) > 0 {
		none = ", and documents no default port for " + joinWith(rest, "or")
	}
	verb := "uses"
	if strings.HasSuffix(setting.Label, "engine") {
		verb = "runs"
	}
	return fmt.Sprintf("%s%s%s. Say which %s %s %s", uses, joinWith(parts, "and"), none, setting.Label, callee.ID, verb), settings
}

func portNumbers(ports []int, last string) string {
	words := make([]string, len(ports))
	for i, p := range ports {
		words[i] = strconv.Itoa(p)
	}
	return joinWith(words, last)
}
