package providers

import (
	"bytes"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ArgumentWords are the plain words for the arguments a local build can miss a value for. They are data
// of the provider (CLAUDE.md §18): an argument has the provider's name.
type ArgumentWords struct {
	Else      ArgumentWord            `yaml:"anything_else"`
	Arguments map[string]ArgumentWord `yaml:"arguments"`
}

// ArgumentWord is what is missing, and what to do about it.
type ArgumentWord struct {
	Missing string `yaml:"missing"`
	Todo    string `yaml:"todo"`
	// For has other words for one resource type. What it leaves empty stays as it is for the others.
	For map[string]ArgumentWord `yaml:"for"`
}

// ParseArgumentWords reads the file and refuses one that has no words for something it names.
func ParseArgumentWords(raw []byte) (ArgumentWords, error) {
	var w ArgumentWords
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&w); err != nil {
		return w, fmt.Errorf("argument words: %w", err)
	}
	if w.Else.Missing == "" || w.Else.Todo == "" {
		return w, fmt.Errorf("argument words: anything_else needs both sentences")
	}
	for arg, word := range w.Arguments {
		if word.Missing == "" || word.Todo == "" {
			return w, fmt.Errorf("argument words: %s needs both sentences", arg)
		}
	}
	return w, nil
}

// Of gives the words for an argument of a resource type. An argument inside a block is found by its last
// words, the longest first, so "route_0_nat_gateway_id" is a nat_gateway_id and not a gateway_id.
func (w ArgumentWords) Of(resourceType, argument string) ArgumentWord {
	word := w.Else
	for rest := argument; rest != ""; {
		if found, ok := w.Arguments[rest]; ok {
			word = found
			break
		}
		_, rest, _ = strings.Cut(rest, "_")
	}
	own := word.For[resourceType]
	if own.Missing == "" {
		own.Missing = word.Missing
	}
	if own.Todo == "" {
		own.Todo = word.Todo
	}
	own.For = nil
	return own
}
