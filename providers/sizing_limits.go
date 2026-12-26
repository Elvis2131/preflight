package providers

import (
	"fmt"
	"slices"
	"strings"
)

// SizingLimit is a size a person can state on the canvas and this service does not take, or takes only in some values.
// The generator leaves such a value out of the code and says so by name.
type SizingLimit struct {
	// Key is the canvas sizing field, and Label the words for it.
	Key   string `yaml:"key"`
	Label string `yaml:"label"`
	// Takes are the values the service does take. Empty means that it takes none.
	Takes []string `yaml:"takes,omitempty"`
	// Why says it in one sentence, for the person whose value is left out.
	Why     string `yaml:"why"`
	URL     string `yaml:"url"`
	Quote   string `yaml:"quote"`
	Checked string `yaml:"checked"`
}

// Accepts reports whether the service takes this value.
func (l SizingLimit) Accepts(value string) bool {
	return slices.Contains(l.Takes, strings.TrimSpace(value))
}

// SizingLimit is the limit this service has on one canvas sizing field.
func (m ResourceMapping) SizingLimit(key string) (SizingLimit, bool) {
	for _, l := range m.SizingLimits {
		if l.Key == key {
			return l, true
		}
	}
	return SizingLimit{}, false
}

func (m ResourceMapping) validateSizingLimits() error {
	seen := map[string]bool{}
	for _, l := range m.SizingLimits {
		if l.Key == "" || l.Label == "" || l.Why == "" || l.URL == "" || l.Quote == "" || l.Checked == "" {
			return fmt.Errorf("mapping %s: a sizing_limits entry requires key, label, why, url, quote and checked", m.ResourceType)
		}
		if seen[l.Key] {
			return fmt.Errorf("mapping %s: sizing_limits names %q twice", m.ResourceType, l.Key)
		}
		seen[l.Key] = true
	}
	return nil
}
