// Package applyerr turns OpenTofu apply errors into per-box canvas errors (PC-166).
//
// It reads the machine-readable log `tofu apply -json` writes. Each error is linked to a
// canvas node only through the generator's own node -> address map (generate.Bundle.
// Addresses): an exact address match, or nothing. There is no fuzzy fallback; an
// error that cannot be linked is returned with an empty NodeID so the UI can show it as
// unlinked rather than on the wrong box.
//
// All text that leaves this package is scrubbed (NFR-18) before it is returned.
package applyerr

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// BoxError is one apply error, positioned on the canvas where possible.
type BoxError struct {
	// NodeID is the canvas node the error belongs to; empty when it could not be linked.
	NodeID string `json:"node_id,omitempty"`
	// Address is the resource address OpenTofu reported, if any.
	Address string `json:"address,omitempty"`
	// Class is the recognised common-error class, or ClassUnknown.
	Class Class `json:"class"`
	// Explanation is the built-in plain-language explanation; empty for ClassUnknown.
	Explanation string `json:"explanation,omitempty"`
	// Raw is the scrubbed OpenTofu summary and detail, always kept.
	Raw string `json:"raw"`
	// AIExplanation is filled later by PC-167; this package never sets it.
	AIExplanation string `json:"ai_explanation,omitempty"`
}

// tofuLine is the subset of one `tofu -json` log line this package reads.
type tofuLine struct {
	Type       string `json:"type"`
	Diagnostic *struct {
		Severity string `json:"severity"`
		Summary  string `json:"summary"`
		Detail   string `json:"detail"`
		Address  string `json:"address"`
		Snippet  *struct {
			Context string `json:"context"`
		} `json:"snippet"`
	} `json:"diagnostic"`
}

// Map reads a `tofu apply -json` log and returns its errors, in log order.
// addresses is generate.Bundle.Addresses (node ID -> resource address). sensitive holds
// the values of sensitive variables supplied at apply time; they are scrubbed too.
// Lines that are not JSON (tofu can interleave plain output) are skipped.
func Map(log io.Reader, addresses map[string]string, sensitive []string) ([]BoxError, error) {
	nodeByAddr := make(map[string]string, len(addresses))
	for node, addr := range addresses {
		nodeByAddr[addr] = node
	}
	s := NewScrubber(sensitive)

	var out []BoxError
	sc := bufio.NewScanner(log)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var l tofuLine
		if json.Unmarshal(sc.Bytes(), &l) != nil || l.Type != "diagnostic" || l.Diagnostic == nil || l.Diagnostic.Severity != "error" {
			continue
		}
		d := l.Diagnostic
		addr := resourceAddress(d.Address)
		if addr == "" && d.Snippet != nil {
			addr = addressFromContext(d.Snippet.Context)
		}
		raw := d.Summary
		if d.Detail != "" {
			raw += "\n\n" + d.Detail
		}
		class := classify(raw)
		out = append(out, BoxError{
			NodeID:      nodeByAddr[addr],
			Address:     s.Scrub(addr),
			Class:       class,
			Explanation: explanations[class],
			Raw:         s.Scrub(raw),
		})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read apply log: %w", err)
	}
	return out, nil
}

var instanceKey = regexp.MustCompile(`\[[^\]]*\]$`)

// resourceAddress normalises a reported address to the generator's TYPE.NAME form:
// a count/for_each index is dropped. A module-qualified address is left as is, so it
// does not match — the generator emits no modules, so it is not one of ours.
func resourceAddress(a string) string {
	return instanceKey.ReplaceAllString(strings.TrimSpace(a), "")
}

var resourceBlock = regexp.MustCompile(`^resource "([^"]+)" "([^"]+)"$`)

// addressFromContext reads TYPE.NAME from a snippet context such as
// `resource "aws_subnet" "app_a"`, for diagnostics that carry no address field.
func addressFromContext(ctx string) string {
	m := resourceBlock.FindStringSubmatch(strings.TrimSpace(ctx))
	if m == nil {
		return ""
	}
	return m[1] + "." + m[2]
}
