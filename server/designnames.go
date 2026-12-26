package server

import (
	"reflect"
	"regexp"
	"slices"
	"strings"

	"preflight/core"
	"preflight/ingest"
	"preflight/providers"
)

// core knows a component by its ID, so its reasons say "aws_lb.web" where the drawing says "Public load balancer". An ID
// can also be an ordinary word ("table"), so it is no use looking for one in the text. The design is checked once more
// with a mark after every ID, and only what carries the mark is replaced.

const idMark = "\x00"

// nameComponents puts the names on the drawing into the reasons of an answer. Nothing else in it changes.
func nameComponents(check *core.DesignCheck, canvas core.CanvasDocument, w core.Workload, cat core.ServiceCatalogue, registry providers.Registry) {
	var pairs []string
	for id, name := range namesOnDrawing(canvas) {
		pairs = append(pairs, id+idMark, name)
	}
	marked := core.CheckDesign(ingest.DeriveCanvasIR(markCanvas(canvas), registry), cat, markWorkload(w))
	names := strings.NewReplacer(pairs...)
	putNames(reflect.ValueOf(check).Elem(), reflect.ValueOf(marked), func(plain, marked string) string {
		marked = strings.ReplaceAll(marked, `\x00`, idMark) // as it stands in quoted text
		if strings.ReplaceAll(marked, idMark, "") != plain {
			return plain // not the same sentence, so there is no telling where the IDs are
		}
		return strings.ReplaceAll(names.Replace(marked), idMark, "")
	})
}

// putNames walks one answer and the same answer about the marked design together, and renames the reasons of the first.
func putNames(answer, marked reflect.Value, name func(plain, marked string) string) {
	switch answer.Kind() {
	case reflect.Pointer:
		if !answer.IsNil() && !marked.IsNil() {
			putNames(answer.Elem(), marked.Elem(), name)
		}
	case reflect.Slice:
		for i := range min(answer.Len(), marked.Len()) {
			putNames(answer.Index(i), marked.Index(i), name)
		}
	case reflect.Struct:
		for i := range answer.NumField() {
			field := answer.Field(i)
			if field.Kind() != reflect.String || !strings.HasSuffix(answer.Type().Field(i).Name, "Reason") {
				putNames(field, marked.Field(i), name)
				continue
			}
			// Parts of an answer can belong to the service records, which all requests share. Those hold no ID, so they
			// are never written to.
			if text := name(field.String(), marked.Field(i).String()); text != field.String() {
				field.SetString(text)
			}
		}
	}
}

// aWord is what the canvas takes for an ID when it puts names into a text itself (namesIn in simulationLabels.ts).
var aWord = regexp.MustCompile(`\w(?:[\w.-]*\w)?`)

// namesOnDrawing gives each component the name to use in a sentence. It is the ID when the label is no better: empty,
// used twice, or with the ID of a component in it, which a reader could take for that component.
func namesOnDrawing(canvas core.CanvasDocument) map[string]string {
	ids, labels := map[string]bool{}, map[string]int{}
	for _, n := range canvas.Nodes {
		ids[n.ID] = true
		labels[strings.TrimSpace(n.Label)]++
	}
	names := map[string]string{}
	for _, n := range canvas.Nodes {
		label := strings.TrimSpace(n.Label)
		names[n.ID] = label
		if label == "" || labels[label] > 1 || slices.ContainsFunc(aWord.FindAllString(label, -1), func(word string) bool { return ids[word] }) {
			names[n.ID] = n.ID
		}
	}
	return names
}

func mark(id string) string {
	if id == "" || id == core.JourneyInternetSentinel {
		return id
	}
	return id + idMark
}

// markSteps marks the components of a journey's steps. A step can name several: "a|b".
func markSteps(path []string) []string {
	out := make([]string, len(path))
	for i, step := range path {
		ids := strings.Split(step, core.JourneyParallelSeparator)
		for j, id := range ids {
			ids[j] = mark(strings.TrimSpace(id))
		}
		out[i] = strings.Join(ids, core.JourneyParallelSeparator)
	}
	return out
}

func markCanvas(c core.CanvasDocument) core.CanvasDocument {
	c.Nodes, c.Edges = slices.Clone(c.Nodes), slices.Clone(c.Edges)
	for i := range c.Nodes {
		n := &c.Nodes[i]
		n.ID, n.Routes, n.SecurityGroupRules = mark(n.ID), slices.Clone(n.Routes), slices.Clone(n.SecurityGroupRules)
		for j := range n.Routes {
			n.Routes[j].Target = mark(n.Routes[j].Target)
		}
		for j := range n.SecurityGroupRules {
			n.SecurityGroupRules[j].SourceSecurityGroup = mark(n.SecurityGroupRules[j].SourceSecurityGroup)
		}
	}
	for i := range c.Edges {
		c.Edges[i].From, c.Edges[i].To = mark(c.Edges[i].From), mark(c.Edges[i].To)
	}
	return c
}

func markWorkload(w core.Workload) core.Workload {
	w.Journeys = slices.Clone(w.Journeys)
	for i := range w.Journeys {
		j := &w.Journeys[i]
		j.Path = markSteps(j.Path)
		if j.Fallback != nil {
			f := *j.Fallback
			f.Path, j.Fallback = markSteps(f.Path), &f
		}
		if j.IAMCheck != nil {
			check := *j.IAMCheck
			check.PrincipalID, j.IAMCheck = mark(check.PrincipalID), &check
		}
		ports := make(map[string]int, len(j.HopPorts))
		for step, port := range j.HopPorts {
			ports[markSteps([]string{step})[0]] = port
		}
		j.HopPorts = ports
	}
	return w
}
