package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/server"
)

// offersOf asks as the canvas does, and gives the offers by the id of their journey.
func offersOf(t *testing.T, store *server.Store, version int) map[string]server.TestOffer {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /sessions/{id}/journeys/live", server.TestOffersHandler(store, "../samples"))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/sessions/s/journeys/live?version="+strconv.Itoa(version), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	var got server.TestOffers
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	declared := mustVersion(t, store, version).Workload.Journeys
	out := map[string]server.TestOffer{}
	for i, o := range got.Offers {
		if o.ID != declared[i].ID || !reflect.DeepEqual(o.Path, declared[i].Path) || o.Name == "" {
			t.Errorf("offer %d is %s, the journey is %s", i, o.ID, declared[i].ID)
		}
		out[o.ID] = o
	}
	if len(out) != len(declared) {
		t.Errorf("%d offers for %d journeys", len(out), len(declared))
	}
	return out
}

// built is a template that was assessed and given to the runner, with the code of a sample when it is named.
func built(t *testing.T, store *server.Store, template, sample string) int {
	t.Helper()
	version := assessedDir(t, store, "../golden/templates/"+template)
	tpl, err := templates.Load(template)
	if err != nil {
		t.Fatal(err)
	}
	doc := tpl.Canvas
	doc.Nodes = append([]core.CanvasNode(nil), doc.Nodes...)
	samples, err := server.ReadSamples("../samples")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range samples {
		for _, p := range s.Parts {
			for i := range doc.Nodes {
				if s.ID == sample && doc.Nodes[i].ID == p.NodeID {
					doc.Nodes[i].AppLink = &p.AppLink
				}
			}
		}
	}
	if err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: doc}); err != nil {
		t.Fatal(err)
	}
	return version
}

// Every test in samples/ is for a journey of its template and fits what goes into it, so it is what the canvas is offered.
func TestOffers_EveryTestOfASampleIsOffered(t *testing.T) {
	samples, err := server.ReadSamples("../samples")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range samples {
		if len(s.Tests) == 0 {
			t.Errorf("%s has no test", s.ID)
		}
		store := localStore(t, &fakeLocalRunner{})
		offers := offersOf(t, store, built(t, store, s.Template, s.ID))
		for _, test := range s.Tests {
			if o := offers[test.Path]; o.From != "sample" || o.Note != test.Note || !reflect.DeepEqual(o.Send, test.Send) || o.NodeID == "" || o.NodeName == "" {
				t.Errorf("%s: the journey %s is offered %+v", s.ID, test.Path, o)
			}
		}
	}
}

func TestOffers_WhereATestGoesInAndWhatItSends(t *testing.T) {
	store := localStore(t, &fakeLocalRunner{})
	version := assessedDir(t, store, "../golden/templates/fleet-tracking")
	for id, o := range offersOf(t, store, version) {
		if o.Kind != "none" || !strings.Contains(o.WhyNot, "Build this design") {
			t.Errorf("%s before a build: %+v", id, o)
		}
	}

	// Without code: messages where something takes them, and nothing where only code could.
	version = built(t, store, "fleet-tracking", "")
	offers := offersOf(t, store, version)
	for id, want := range map[string]server.TestOffer{
		"position": {Kind: "message", NodeID: "aws_service:iot-core.gateway", NodeName: "Vehicle gateway (IoT Core)", TopicLabel: "MQTT topic", From: "default",
			Send: server.LiveSend{Messages: []string{`{"test": true}`}, Topic: "test"}},
		"history": {Kind: "message", NodeID: "aws_kinesis_stream.telemetry", NodeName: "Telemetry stream (Kinesis)", From: "default",
			Send: server.LiveSend{Messages: []string{`{"test": true}`}}},
		"open_map": {Kind: "none", From: "default", WhyNot: "Nothing on this path can take a test on your computer. Link code to one of its parts, and build again.",
			Send: server.LiveSend{Method: "GET", Path: "/"}},
	} {
		got := offers[id]
		want.ID, want.Name, want.Path = got.ID, got.Name, got.Path
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s\n got %+v\nwant %+v", id, got, want)
		}
	}

	// With code, a path that the sample says nothing about gets a plain request.
	offers = offersOf(t, store, built(t, store, "fleet-tracking", "fleet-tracking"))
	if o := offers["plan_trip"]; o.Kind != "request" || o.NodeID != "aws_eks_cluster.services" || o.From != "default" || !reflect.DeepEqual(o.Send, server.LiveSend{Method: "GET", Path: "/"}) {
		t.Errorf("plan_trip: %+v", o)
	}
}

// Linking code is only advised where a part of the path can have code. A path that ends at a load balancer has none.
func TestOffers_LinkingCodeIsOnlyAdvisedWhereItCanBeDone(t *testing.T) {
	const nothing, link = "Nothing on this path can take a test on your computer.", " Link code to one of its parts, and build again."
	store := localStore(t, &fakeLocalRunner{})
	offers := offersOf(t, store, built(t, store, "simple-aws-network", ""))
	for id, want := range map[string]string{"simple_web": nothing, "simple_app": nothing + link, "simple_data": nothing + link} {
		if o := offers[id]; o.Kind != "none" || o.WhyNot != want {
			t.Errorf("%s: %s %q, want %q", id, o.Kind, o.WhyNot, want)
		}
	}
}

// The design comes from what is stored when the process was restarted since the build, and so does what was sent the last time.
func TestOffers_AfterARestart_AndWhatWasSentTheLastTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	open := func() *server.Store {
		store, err := server.OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	store := open()
	fr := &fakeLocalRunner{}
	store.AttachRunner(fr.serve(t).URL)
	version := built(t, store, "local-orders-api", "orders-api")
	record := func(payload string) {
		t.Helper()
		if _, err := store.AddLocalRecord("s", "journey", json.RawMessage(payload)); err != nil {
			t.Fatal(err)
		}
	}
	record(`{"journeyId": "checkout", "hops": []}`) // from before it was kept
	store.Close()

	store = open()
	defer store.Close()
	if o := offersOf(t, store, version)["checkout"]; o.From != "sample" || o.NodeID != "aws_lambda_function.api" || o.NodeName != "Orders API" {
		t.Errorf("after a restart: %+v", o)
	}
	for _, c := range []struct{ sent, from, path string }{
		{`{"method": "GET", "path": "/", "port": 0}`, "sample", "/orders"}, // the guess, from before the code was there
		{`{"method": "GET", "path": "/orders/7", "port": 0}`, "last", "/orders/7"},
		{`{"method": "", "path": "", "port": 0, "messages": ["x"]}`, "sample", "/orders"}, // the part took messages then
	} {
		record(`{"journeyId": "checkout", "hops": [], "request": ` + c.sent + `}`)
		if o := offersOf(t, store, version)["checkout"]; o.From != c.from || o.Send.Path != c.path || (o.Sample != nil) != (c.from == "last") || o.Sample != nil && o.Sample.Path != "/orders" {
			t.Errorf("after %s: %+v", c.sent, o)
		}
	}
	if o := offersOf(t, store, version)["order_record"]; o.From != "sample" {
		t.Errorf("the other journey got it too: %+v", o)
	}
}

func TestOffers_AskedForAVersionThatIsNotThere(t *testing.T) {
	store := settingsStore(t)
	h := server.TestOffersHandler(store, "../samples")
	for query, status := range map[string]int{"": 400, "?version=x": 400, "?version=0": 400, "?version=7": 404} {
		req := httptest.NewRequest("GET", "/x"+query, nil)
		req.SetPathValue("id", "s")
		rec := httptest.NewRecorder()
		h(rec, req)
		if rec.Code != status {
			t.Errorf("%q = %d %s, want %d", query, rec.Code, rec.Body, status)
		}
	}
}
