package core

import (
	"fmt"
	"slices"
	"strings"
)

// The protocol step: does the end being called take this protocol at all. Security groups say nothing about it: one
// that allows UDP does not make a service that only takes HTTP requests answer it.
//
// The kinds a record lists travel over TCP, except UDP itself. A service that also takes HTTP/3 lists udp.

// takesProtocol is the transport of each kind of traffic.
var takesProtocol = map[TrafficKind]string{
	TrafficHTTP: "tcp", TrafficHTTPS: "tcp", TrafficTCP: "tcp", TrafficDataAPI: "tcp", TrafficManagementAPI: "tcp", TrafficUDP: "udp",
}

type protocolAnswer int

const (
	protocolUnknown protocolAnswer = iota
	protocolTaken
	protocolRefused
)

// frontDoor is everything a service takes under one combination of its settings.
type frontDoor struct {
	settings connectionWorld
	takes    []AcceptedTraffic
	may      []OptionalTraffic
}

// frontDoors lists what n takes, once for each combination of the settings the design leaves open.
func (r hopRun) frontDoors(n Node) (service CatalogueService, choices []settingChoice, doors []frontDoor, reviewed bool) {
	if n.Service == nil {
		return service, nil, nil, false
	}
	service, ok := r.cat.Service(n.Service.ID)
	if !ok || service.Record == nil {
		return service, nil, nil, false
	}
	e := connectionEvaluation{dst: service, choices: settingChoices("target", service, connectionEndOf(n).Settings)}
	for _, w := range e.worlds() {
		door := frontDoor{settings: w}
		for _, a := range service.Record.Accepts {
			if a.When.holds(e.settings(w, "target")) {
				door.takes = append(door.takes, a)
			}
		}
		for _, o := range service.Record.MayAccept {
			if o.When.holds(e.settings(w, "target")) {
				door.may = append(door.may, o)
			}
		}
		doors = append(doors, door)
	}
	return service, e.choices, doors, true
}

// protocol checks the end being called takes the protocol.
func (r hopRun) protocol(callee Node) TraceStep {
	want := strings.ToUpper(r.hop.Protocol)
	l := stepList{prov: r.prov}
	add := func(decision TraceDecision, reason, rule string) TraceStep {
		l.add(stepProtocol, callee.ID, "check the destination takes this protocol", decision, reason, rule)
		return l.steps[0]
	}
	if !portBased(r.hop.Protocol) {
		return add(TraceNotAssessable, fmt.Sprintf("Preflight only checks TCP and UDP, so it cannot say whether %s takes %q", callee.ID, r.hop.Protocol), "")
	}
	service, choices, doors, reviewed := r.frontDoors(callee)
	if !reviewed {
		if r.documented && r.hop.Protocol == "tcp" {
			reason := "the connection is documented, and is taken to run over TCP: nobody has reviewed what " + callee.ID + " itself takes"
			l.addAs(NewProvenance(KindAssumed, r.prov.Source+":protocol").WithReason(reason), stepProtocol, callee.ID, "check the destination takes this protocol", TraceAllow, reason, "")
			return l.steps[0]
		}
		return add(TraceNotAssessable, "Preflight has not reviewed what "+callee.ID+" takes, so whether it takes "+want+" is not known", "")
	}

	byAnswer := map[protocolAnswer][]frontDoor{}
	var kinds []TrafficKind
	var evidence, support []ConnectionEvidence
	for _, d := range doors {
		answer, taken := r.takes(service, d)
		byAnswer[answer] = append(byAnswer[answer], d)
		for _, a := range d.takes {
			evidence = append(evidence, a.Evidence...)
			if a.Kind != TrafficManagementAPI {
				kinds = append(kinds, a.Kind)
			}
		}
		for _, a := range taken {
			support = append(support, a.Evidence...)
		}
	}
	unreadable := len(doors) == 1 && slices.Contains(doors[0].settings, unknownSetting)
	switch {
	case len(byAnswer[protocolTaken]) == len(doors):
		return add(TraceAllow, service.Name+" takes "+want, firstURL(sortedEvidence(support)))
	case len(byAnswer[protocolRefused]) == len(doors):
		return add(TraceDeny, fmt.Sprintf("%s takes %s, not %s", service.Name, kindsWords(kinds), want), firstURL(sortedEvidence(evidence)))
	case len(byAnswer[protocolUnknown]) == len(doors) && !unreadable:
		if o, ok := r.mayTake(doors[0]); ok {
			return add(TraceNotAssessable, strings.TrimSuffix(o.Because, "."), firstURL(o.Evidence))
		}
		if service.Record.RunsCustomerCode.Yes {
			return add(TraceNotAssessable, "whether "+callee.ID+" takes "+want+" depends on the code you run in it", "")
		}
		return add(TraceNotAssessable, "Preflight has no record of the traffic "+service.Name+" takes", "")
	}
	return add(TraceNotAssessable, r.settingsDecide(callee, service, choices, doors, want), "")
}

// takes answers for one combination of settings, with the facts that say yes.
func (r hopRun) takes(service CatalogueService, d frontDoor) (protocolAnswer, []AcceptedTraffic) {
	var taken []AcceptedTraffic
	application := false
	for _, a := range d.takes {
		admin := a.Kind == TrafficManagementAPI
		application = application || !admin
		if takesProtocol[a.Kind] == r.hop.Protocol && (!admin || r.documented) {
			taken = append(taken, a)
		}
	}
	switch {
	case len(taken) > 0:
		return protocolTaken, taken
	case !application, service.Record.RunsCustomerCode.Yes, slices.Contains(d.settings, unknownSetting):
		return protocolUnknown, nil
	}
	if _, ok := r.mayTake(d); ok {
		return protocolUnknown, nil
	}
	return protocolRefused, nil
}

// mayTake finds the traffic this request could be if somebody turned it on. A port nobody stated could be its port.
func (r hopRun) mayTake(d frontDoor) (OptionalTraffic, bool) {
	i := slices.IndexFunc(d.may, func(o OptionalTraffic) bool {
		return takesProtocol[o.Kind] == r.hop.Protocol && (o.Port == r.hop.Port || r.hop.Port < 1)
	})
	if i < 0 {
		return OptionalTraffic{}, false
	}
	return d.may[i], true
}

// settingsDecide names the settings of callee that decide whether it takes the protocol.
func (r hopRun) settingsDecide(callee Node, service CatalogueService, choices []settingChoice, doors []frontDoor, want string) string {
	var labels, why []string
	for i, c := range choices {
		if c.unreviewed != "" {
			return fmt.Sprintf("Preflight has not reviewed %s with the %s %q, so whether it takes %s is not known", service.Name, c.setting.Label, c.unreviewed, want)
		}
		matters := !c.open() && !c.settled()
		for a := range doors {
			for b := a + 1; b < len(doors); b++ {
				x, _ := r.takes(service, doors[a])
				y, _ := r.takes(service, doors[b])
				matters = matters || (x != y && differOnlyAt(doors[a].settings, doors[b].settings, i))
			}
		}
		if !matters {
			continue
		}
		labels = append(labels, "the "+c.setting.Label)
		if reason := unreadSetting(callee, c.setting.Key); reason != "" {
			why = append(why, fmt.Sprintf("The %s is set, but could not be read: %s", c.setting.Label, reason))
		}
	}
	text := fmt.Sprintf("the design does not state %s of %s, and whether it takes %s depends on that", joinWith(labels, "and"), callee.ID, want)
	return strings.Join(append([]string{text}, why...), ". ")
}

// providerAPI reports whether every way to call this service is a call to the provider's own API, which has an
// address outside the design.
func (r hopRun) providerAPI(callee Node) bool {
	_, _, doors, reviewed := r.frontDoors(callee)
	api := false
	for _, d := range doors {
		for _, a := range d.takes {
			if a.Kind != TrafficDataAPI && a.Kind != TrafficManagementAPI {
				return false
			}
			api = api || a.Kind == TrafficDataAPI
		}
	}
	return reviewed && api
}
