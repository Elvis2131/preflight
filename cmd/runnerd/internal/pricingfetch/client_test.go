package pricingfetch

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A slow line takes longer than the limit for the whole of a price list, and that is no reason to give up. Silence is.
func TestClient_WaitsForWhatArrivesSlowly_AndNotForWhatDoesNotArrive(t *testing.T) {
	const silence = 200 * time.Millisecond
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/no-answer" {
			<-release
			return
		}
		for range 8 {
			io.WriteString(w, "x")
			w.(http.Flusher).Flush()
			time.Sleep(silence / 4)
		}
		if r.URL.Path == "/stops" {
			<-release
		}
	}))
	defer srv.Close()
	defer close(release)
	client := Client{Silence: silence}

	resp, err := client.Get(srv.URL + "/slow")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if b, err := io.ReadAll(resp.Body); err != nil || len(b) != 8 {
		t.Errorf("a slow download gave %q, %v", b, err)
	}
	stops, err := client.Get(srv.URL + "/stops")
	if err != nil {
		t.Fatal(err)
	}
	defer stops.Body.Close()
	if b, err := io.ReadAll(stops.Body); !errors.Is(err, errSilent) || len(b) != 8 {
		t.Errorf("a download that stopped gave %q, %v", b, err)
	}
	if _, err := client.Get(srv.URL + "/no-answer"); !errors.Is(err, errSilent) { //nolint:bodyclose // there is none
		t.Errorf("a server that does not answer gave %v", err)
	}
}
