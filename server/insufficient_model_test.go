package server_test

// A design with nothing to follow gets an answer a person can act on, not a printed Go value.

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"preflight/core"
	"preflight/server"
)

func TestAssessCanvas_TooSmallADesign_SaysWhatToAdd(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	dns := core.CanvasNode{ID: "dns1", Type: "dns", Label: "DNS", Capability: map[string]string{}}
	fn := core.CanvasNode{ID: "fn1", Type: "compute", Label: "Function", Capability: map[string]string{}}
	db := core.CanvasNode{ID: "db1", Type: "managed_database", Label: "Database", Capability: map[string]string{}}
	const way, data = "Add an entry point (a DNS record or a load balancer)", "Add a data store (a database, cache, queue or object store)"
	for name, c := range map[string]struct {
		nodes        []core.CanvasNode
		want, absent []string
	}{
		"neither":       {[]core.CanvasNode{fn}, []string{way, data}, nil},
		"no way in":     {[]core.CanvasNode{fn, db}, []string{way}, []string{data}},
		"no data store": {[]core.CanvasNode{dns, fn}, []string{data}, []string{way}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "small", Canvas: core.CanvasDocument{Nodes: c.nodes},
				Workload: &core.Workload{SchemaVersion: "1.7.0", Name: "w", Regions: []string{"eu-west-1"}}})
			var apiErr *server.APIError
			if !errors.As(err, &apiErr) || apiErr.Code != "insufficient_model" || apiErr.Status != http.StatusUnprocessableEntity {
				t.Fatalf("got %v, want insufficient_model", err)
			}
			for _, w := range append(c.want, "This design is too small to check.") {
				if !strings.Contains(apiErr.Message, w) {
					t.Errorf("message %q does not say %q", apiErr.Message, w)
				}
			}
			for _, bad := range append(c.absent, "&{", "[", "entry_point", "stateful", "managed_database", "Threshold", "threshold", "server:") {
				if strings.Contains(apiErr.Message, bad) {
					t.Errorf("message %q contains %q", apiErr.Message, bad)
				}
			}
		})
	}
}
