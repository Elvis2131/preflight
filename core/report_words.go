package core

import (
	"fmt"
	"regexp"
	"strings"
)

// The words of the printed report. The JSON keeps the contract's own values and ids. The page says them in plain words,
// the ones the Report screen uses, and lists the ids once, in its appendix.
var reportWords = map[string]string{
	"satisfied":               "met",
	"partial":                 "partly met",
	"unsatisfied":             "not met",
	"applicable":              "applies",
	"not_assessable":          "couldn't be checked",
	OutcomeTradeOff:           "missed, but only nice to have",
	StatusNoDocumentedPath:    "no documented way (warning)",
	StatusAccepted:            "accepted warning",
	StatusNotCheckedAsTraffic: "not part of the test",

	string(ClassificationAssessable):    "yes",
	string(ClassificationPartial):       "only in part",
	string(ClassificationNotAssessable): "no",

	"availability.target":      "Availability",
	"rpo_seconds":              "Data you can afford to lose (RPO, in seconds)",
	"rto_seconds":              "Time to recover (RTO, in seconds)",
	CostBudgetRequirementID:    "Monthly budget (USD)",
	string(PriorityHard):       "must have",
	string(PriorityPreference): "nice to have",

	"improvement":   "better",
	"regression":    "worse",
	"new_risk":      "new risk",
	"resolved_risk": "risk gone",
	"unchanged":     "no change",

	TrafficAllJourneysFlow:    "traffic still flows on every traffic path",
	TrafficSomeJourneysBroken: "the fault breaks or weakens some traffic paths",
	TrafficAllJourneysBroken:  "the fault breaks every traffic path",
	VerdictUnaffected:         "no data store loses its connection",
	VerdictDegraded:           "some data stores lose their connection",
	VerdictTotalOutage:        "no entry point is left, or every data store is cut off",

	string(CostUnknown):                "no price",
	string(UsageCostNATDataProcessing): "data through a NAT gateway",
	string(UsageCostInternetEgress):    "data to the internet",
	string(UsageCostCrossAZTransfer):   "data between zones",
	string(UsageCostLBDataProcessed):   "data through a load balancer",
}

// inWords gives the words for a value of the contract. One it has no words for is shown as it is, never dropped.
func inWords(v any) string {
	text := fmt.Sprint(v)
	if words, ok := reportWords[text]; ok {
		return words
	}
	return plainReason(text)
}

// standardName writes the id of a compliance framework as a name, "SOC 2" for soc2.
func standardName(f ComplianceFramework) string {
	return strings.ToUpper(standardNumber.ReplaceAllString(strings.ReplaceAll(string(f), "_", " "), "$1 $2"))
}

var (
	standardNumber = regexp.MustCompile(`([a-z])(\d)`)
	quoted         = regexp.MustCompile(`"[^"]*"`)
	journeyWord    = regexp.MustCompile(`\b(?:declared )?journey`)
	counted        = regexp.MustCompile(`\b\d+ \w+\(s\)`)
	inBrackets     = regexp.MustCompile(` \((?:[a-z]+(?:_[a-z]+)+|(?:PC|ADR)-\d+[^)]*)\)`)
)

// plainReason says a sentence of the engine in the page's words: a journey is a traffic path there, and a code in
// brackets is left out. A name in quotes stays as it is.
func plainReason(text string) string {
	plain := func(s string) string {
		s = strings.NewReplacer("journey's path", "traffic path", "capacity_unknown: ", "", " — cost_unknown, never a default", "", " — cost_unknown", "", " -> ", " → ").Replace(s)
		s = strings.ReplaceAll(journeyWord.ReplaceAllString(s, "traffic path"), "Journey", "Traffic path")
		s = counted.ReplaceAllStringFunc(inBrackets.ReplaceAllString(s, ""), func(n string) string {
			what := strings.TrimSuffix(n, "(s)")
			if strings.HasPrefix(n, "1 ") {
				return what
			}
			return what + "s"
		})
		return s
	}
	var b strings.Builder
	at := 0
	for _, span := range quoted.FindAllStringIndex(text, -1) {
		b.WriteString(plain(text[at:span[0]]) + text[span[0]:span[1]])
		at = span[1]
	}
	return b.String() + plain(text[at:])
}

// journeyName is what the workload calls a journey, or its id.
func (r Report) journeyName(id string) string {
	if name := r.journeyNames[id]; name != "" {
		return name
	}
	return id
}

// findingName is the title of a finding of this version, or its id: the change table also has findings that are gone.
func (r Report) findingName(id string) string {
	for _, f := range r.FailureModes.Findings {
		if f.ID != id {
			continue
		}
		// A rule that is checked for each component has one title for all of them.
		if about := f.Dimensions.AffectedComponents; len(about) == 1 && !strings.Contains(f.Title, about[0]) {
			return plainReason(f.Title) + ": " + about[0]
		}
		return plainReason(f.Title)
	}
	return strings.ReplaceAll(strings.TrimPrefix(id, "finding."), "_", " ")
}

func (r Report) namesOf(journeys []string) string {
	names := make([]string, len(journeys))
	for i, id := range journeys {
		names[i] = r.journeyName(id)
	}
	return strings.Join(names, ", ")
}
