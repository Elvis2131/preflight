package server_test

import (
	"cmp"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/server"
)

// The canvas repeats these shapes by hand. A field one side lacks fails silently there: it is just undefined.
func TestCanvasTypes_MirrorTheTraceAndFlowAnswers(t *testing.T) {
	src, err := os.ReadFile("../canvas/src/api.ts")
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]any{
		"JourneyHopFlow": core.JourneyHopFlow{}, "ConnectionCheck": core.ConnectionCheck{}, "ConnectionWay": core.ConnectionWay{},
		"SuggestedPort": core.SuggestedPort{}, "FlowHop": server.FlowHop{}, "FlowPath": server.FlowPath{}, "PathsTruncated": server.PathsTruncated{},
		"FlowPathsResponse": server.FlowPathsResponse{}, "FlowCheckResponse": server.FlowCheckResponse{}, "PortUsed": server.PortUsed{},
	} {
		body := regexp.MustCompile(`(?s)export interface ` + name + ` \{\n(.*?)\n\}`).FindSubmatch(src)
		if body == nil {
			t.Errorf("api.ts has no interface %s", name)
			continue
		}
		var got, want []string
		for _, f := range regexp.MustCompile(`(?m)^  (\w+)\??:`).FindAllSubmatch(body[1], -1) {
			got = append(got, string(f[1]))
		}
		for _, f := range reflect.VisibleFields(reflect.TypeOf(v)) {
			if !f.IsExported() { // encoding/json never sends one
				continue
			}
			tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			want = append(want, cmp.Or(tag, f.Name))
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: api.ts has %v, the server sends %v", name, got, want)
		}
	}
}
