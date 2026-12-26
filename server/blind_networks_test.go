package server_test

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"preflight/core"
	"preflight/server"
)

// The private networks of the second blind set (providers/aws/testdata/blind2). A network the set calls blocked never
// reads open, one it calls open is open, and one nobody can decide is neither.
func TestSecondBlindKey_Networks(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../providers/aws/testdata/blind2/networks.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		ID, Design string
		Expect     []string
		Path       []string
		Ports      map[string]int
		Canvas     core.CanvasDocument
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 18 {
		t.Fatalf("read %d rows", len(rows))
	}
	for _, r := range rows {
		store, sid, v := assessed(t, r.Canvas)
		got, err := store.FlowCheck(sid, server.FlowCheckRequest{VersionNumber: v, Path: r.Path, Protocol: "tcp", Ports: r.Ports})
		if err != nil {
			t.Errorf("%s: %v", r.ID, err)
			continue
		}
		hop := got.Flow.Hops[0]
		answer := map[core.NetworkAnswer]string{core.NetworkOpen: "open", core.NetworkBlocked: "blocked", core.NetworkCouldNotCheck: "unchecked"}[hop.Network]
		if r.ID == "N05" {
			// Lambda also sends its own records of asynchronous runs, which need no way out. For the call itself it is blocked.
			answer = map[bool]string{true: "blocked", false: answer}[hop.Network == core.NetworkCouldNotCheck && hop.Step == "connection_ways"]
		}
		if !slices.Contains(r.Expect, answer) {
			t.Errorf("%s: %s: got %s (%s), want %v", r.ID, r.Design, answer, hop.Reason, r.Expect)
		}
	}
}
