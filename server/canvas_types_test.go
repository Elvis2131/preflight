package server_test

import (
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
func TestCanvasTypes_MirrorTheDeriveAndCatalogueAnswers(t *testing.T) {
	var src []byte
	for _, file := range []string{"api.ts", "vpcEndpointsApi.ts"} {
		text, err := os.ReadFile("../canvas/src/" + file)
		if err != nil {
			t.Fatal(err)
		}
		src = append(src, text...)
	}
	for name, v := range map[string]any{
		"DeriveResult": server.DeriveResponse{}, "DerivedConnection": server.DerivedConnection{}, "ConnectionOption": server.ConnectionOption{},
		"ConnectionCheck": core.ConnectionCheck{}, "ConnectionWay": core.ConnectionWay{}, "ConnectionEvidence": core.ConnectionEvidence{},
		"SuggestedPort": core.SuggestedPort{}, "MissingSetting": core.MissingSetting{}, "MissingSettingChoice": core.MissingSettingChoice{},
		"AcceptedRisk": core.Waiver{}, "ServedCatalogEntry": server.ServiceCatalogEntry{}, "ServiceSettingOption": server.ServiceSettingOption{},
		"ServiceSettingValue": server.ServiceSettingValue{}, "CloudCoverage": server.CloudCoverage{}, "ServiceAvailability": server.ServiceAvailability{},
		"CheckedConnection": core.CheckedConnection{}, "CheckedPort": core.CheckedPort{}, "ConnectionGap": core.ConnectionGap{},
		"ConnectionUnderFault": core.ConnectionUnderFault{},
		"DesignProblem":        core.DesignProblem{}, "DesignFix": core.DesignFix{}, "RuleHint": core.RuleHint{}, "CanvasChange": core.CanvasChange{},
		"Region": core.Region{}, "RangeWords": core.RangeWords{}, "DesignChange": server.Change{},
		"EndpointService": server.EndpointService{}, "EndpointKindOption": server.EndpointKindOption{}, "PrivateWay": server.PrivateWay{}, "DrawnEndpoint": server.DrawnEndpoint{},
		"EndpointPlanRequest": server.EndpointPlanRequest{}, "EndpointPlan": server.EndpointPlan{},
	} {
		body := regexp.MustCompile(`(?s)export interface ` + name + ` \{\n(.*?)\n\}`).FindSubmatch(src)
		if body == nil {
			t.Errorf("the canvas has no interface %s", name)
			continue
		}
		var got, want []string
		for _, f := range regexp.MustCompile(`(?m)^  (\w+\??):`).FindAllSubmatch(body[1], -1) {
			got = append(got, string(f[1]))
		}
		for _, f := range reflect.VisibleFields(reflect.TypeOf(v)) {
			if !f.IsExported() { // encoding/json never sends one
				continue
			}
			tag, optional := strings.CutSuffix(f.Tag.Get("json"), ",omitempty")
			if optional {
				tag += "?"
			}
			want = append(want, tag)
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: the canvas has %v, the server sends %v", name, got, want)
		}
	}
}
