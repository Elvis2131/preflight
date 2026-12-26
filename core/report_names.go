package core

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// NamesOfParts takes the names a drawing gives its parts, by id, and returns those worth showing: a part without a name of
// its own keeps its id, and one whose name another part has, or has as its id, gets its id behind it.
func NamesOfParts(labels map[string]string) map[string]string {
	uses := map[string]int{}
	for _, name := range labels {
		uses[strings.TrimSpace(name)]++
	}
	names := map[string]string{}
	for id, name := range labels {
		name = strings.TrimSpace(name)
		_, isAnID := labels[name]
		switch {
		case name == "" || name == id:
		case uses[name] > 1 || isAnID:
			names[id] = fmt.Sprintf("%s (%s)", name, id)
		default:
			names[id] = name
		}
	}
	return names
}

// WithNames gives the printed page the names of the parts, from NamesOfParts. The JSON keeps the ids.
func (r Report) WithNames(names map[string]string) Report {
	r.partNames = names
	return r
}

var (
	idOrQuoted   = regexp.MustCompile(`"[^"]+"|\w(?:[\w./-]*\w)?`)
	ordinaryWord = regexp.MustCompile(`^[a-z]+$`)
	beforePath   = regexp.MustCompile(`(?i)\b(?:journey|traffic path) $`)
	afterArticle = regexp.MustCompile(`(?i)(?:\b(?:an?|the|one|each|every|its|their|no|any|this|another|same)|'s) $`)
)

// named writes the name of a part where text has its id as a whole word. An id that is an ordinary word stays where the
// sentence uses that word, "in a subnet", and so does what stands in quotes unless all of it is an id. In quotes behind
// "traffic path" stands the id of a path, which gets the name the workload gives it. The canvas does the same (namesIn in canvas/src/simulationLabels.ts).
func (r Report) named(text string) string {
	if name := r.partNames[text]; name != "" {
		return name
	}
	var b strings.Builder
	at := 0
	for _, span := range idOrQuoted.FindAllStringIndex(text, -1) {
		word := text[span[0]:span[1]]
		name := r.partNames[strings.Trim(word, `"`)]
		if word[0] == '"' && beforePath.MatchString(text[:span[0]]) {
			name = r.journeyNames[strings.Trim(word, `"`)]
		}
		if name == "" || word == JourneyInternetSentinel || (ordinaryWord.MatchString(word) && afterArticle.MatchString(text[:span[0]])) {
			continue
		}
		if word[0] == '"' {
			name = `"` + name + `"`
		}
		b.WriteString(text[at:span[0]] + name)
		at = span[1]
	}
	return b.String() + text[at:]
}

// plain is a sentence of the engine in the page's words, with the names of the parts.
func (r Report) plain(text string) string { return r.named(plainReason(text)) }

// words is a value of the contract in the page's words. It may name a part.
func (r Report) words(v any) string { return r.named(inWords(v)) }

type namedPart struct{ Name, ID string }

// namedParts lists the parts that have a name of their own, in the order of their names.
func (r Report) namedParts() []namedPart {
	var parts []namedPart
	for id, name := range r.partNames {
		parts = append(parts, namedPart{name, id})
	}
	slices.SortFunc(parts, func(a, b namedPart) int { return strings.Compare(a.Name+"\x00"+a.ID, b.Name+"\x00"+b.ID) })
	return parts
}
