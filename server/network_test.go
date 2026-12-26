package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/server"
)

func ask[T any](t *testing.T, h http.Handler, method, body string) (T, int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, "/", strings.NewReader(body)))
	var out T
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return out, rec.Code, rec.Body.String()
}

func TestRegions_ComeWithTheirZonesAndTheirPage(t *testing.T) {
	got, code, body := ask[server.RegionsResponse](t, server.ListRegionsHandler(), "GET", "")
	if code != http.StatusOK || got.Source.URL == "" || got.Source.Quote == "" || got.Source.Checked == "" {
		t.Fatalf("%d %s", code, body)
	}
	at := func(id string) core.Region {
		i := slices.IndexFunc(got.Regions, func(r core.Region) bool { return r.ID == id })
		if i < 0 {
			t.Fatalf("no region %s", id)
		}
		return got.Regions[i]
	}
	if r := at("eu-west-1"); r.Name != "Europe (Ireland)" || !slices.Equal(r.Zones, []string{"eu-west-1a", "eu-west-1b", "eu-west-1c"}) || r.ZonesNote == "" {
		t.Errorf("eu-west-1 = %+v, want its three zones and a note that its letters are per account", r)
	}
	if r := at("us-east-2"); r.ZonesNote != "" {
		t.Errorf("AWS names the zones of us-east-2, so there is nothing to note: %q", r.ZonesNote)
	}
}

func TestNextRange_NeedsAKindItKnows(t *testing.T) {
	if _, code, body := ask[core.NextRange](t, server.NextRangeHandler(), "POST", `{"canvas":{"nodes":[],"edges":[]},"kind":"rack"}`); code != http.StatusBadRequest {
		t.Errorf("got %d %s, want 400", code, body)
	}
	got, _, body := ask[core.NextRange](t, server.NextRangeHandler(), "POST", `{"canvas":{"nodes":[],"edges":[]},"kind":"vpc","workload":{"regions":["eu-west-1"],"network_ranges":[{"region":"eu-west-1","cidr":"10.16.0.0/12"}]}}`)
	if got.CIDR != "10.16.0.0/16" || got.AvailabilityZone != "" || got.Says == "" {
		t.Errorf("got %s, want the first /16 of the project's range", body)
	}
}

func TestStarterNetwork_RefusesWhatItCannotDraw(t *testing.T) {
	for _, body := range []string{
		`{"region":"mars-1","range":"10.0.0.0/12","zones":2}`,
		`{"region":"eu-west-1","range":"ten","zones":2}`,
		`{"region":"eu-west-1","range":"10.0.0.0/12","zones":7}`,
	} {
		if _, code, answer := ask[server.StarterNetworkResponse](t, server.StarterNetworkHandler(), "POST", body); code != http.StatusUnprocessableEntity {
			t.Errorf("%s: got %d %s, want 422", body, code, answer)
		}
	}
	got, code, body := ask[server.StarterNetworkResponse](t, server.StarterNetworkHandler(), "POST", `{"region":"eu-west-1","range":"10.0.0.0/12","zones":2,"database_subnets":true}`)
	if code != http.StatusOK || got.Canvas.Validate() != nil {
		t.Fatalf("got %d %s", code, body)
	}
	if v := core.ValidateCanvasPlacement(got.Canvas); len(v) > 0 {
		t.Errorf("the network to begin with breaks a placement rule: %v", v)
	}
}
