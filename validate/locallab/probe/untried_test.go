package probe_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"preflight/providers"
	"preflight/validate"
	"preflight/validate/locallab/probe"
)

// Every type the registry calls untried has a probe that can find out, and a type that is recorded is not probed as untried.
func TestEveryUntriedTypeHasAProbe(t *testing.T) {
	aws, _ := registries(t)
	untried := aws.UntriedLocally()
	if len(untried) == 0 {
		t.Fatal("the registry has no untried type left: take Untried in companions.go, and this test, away")
	}
	recorded := map[string]bool{}
	for _, p := range probe.All() {
		for _, rt := range p.ResourceTypes {
			recorded[rt] = true
		}
	}
	probed := map[string]bool{}
	for _, p := range probe.Untried() {
		for _, rt := range p.ResourceTypes {
			if _, ok := untried[rt]; !ok || probed[rt] || recorded[rt] {
				t.Errorf("the probe %s asks for %s: untried in the registry %v, asked for twice %v, recorded %v", p.Name, rt, ok, probed[rt], recorded[rt])
			}
			probed[rt] = true
		}
	}
	for rt := range untried {
		if !probed[rt] && !recorded[rt] {
			t.Errorf("%s is untried and no probe asks for it", rt)
		}
	}
}

// answers is a local AWS that knows every call but those it refuses.
func answers(t *testing.T, refuses ...string) (*httptest.Server, *[]string) {
	t.Helper()
	var calls []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		q, _ := url.ParseQuery(string(body))
		action := q.Get("Action")
		if action == "" {
			action = r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		}
		calls = append(calls, action)
		if slices.Contains(refuses, action) {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, "<Code>InvalidAction</Code>")
			return
		}
		fmt.Fprint(w, "<vpcId>vpc-1</vpcId><subnetId>subnet-1</subnetId><instanceId>i-1</instanceId><LoadBalancerArn>arn:lb</LoadBalancerArn><TargetGroupArn>arn:tg</TargetGroupArn>")
	}))
	t.Cleanup(s.Close)
	return s, &calls
}

func TestUntriedProbes_NeverClaimMoreThanAnAcceptedCall(t *testing.T) {
	s, _ := answers(t)
	for rt, o := range probe.RunAll(context.Background(), probe.NewClient(s.URL, nil), probe.Untried()) {
		if o.Level != providers.LocalAPIOnly || strings.Contains(o.Evidence, "did not complete") {
			t.Errorf("%s = %+v; an accepted call is api_only, and never more", rt, o)
		}
	}
	s, _ = answers(t, "CreateDBCluster", "CreateTargetGroup", "CreateInstanceProfile", "policy", "event-source-mappings")
	for rt, o := range probe.RunAll(context.Background(), probe.NewClient(s.URL, nil), probe.Untried()) {
		if o.Level != providers.LocalNotEmulated || !strings.Contains(o.Evidence, "Floci refuses") {
			t.Errorf("%s = %+v; a refused call is not_emulated", rt, o)
		}
	}
}

// Live: ask the pinned Floci for every type nobody has created there yet. There is nothing to compare the answers with, so
// it reports them, in the log and on the page of the run on GitHub. Only a probe that breaks fails.
func TestProbe_Live_Untried(t *testing.T) {
	endpoint, execFn := liveFloci(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	got := probe.RunAll(ctx, probe.NewClient(endpoint, execFn), probe.Untried())
	var types []string
	for rt := range got {
		types = append(types, rt)
	}
	slices.Sort(types)
	page := "### Resource types nobody had created in the local AWS\n\nAsked of " + validate.FlociImage() + "\n\n| Type | Answer | What was seen |\n|---|---|---|\n"
	for _, rt := range types {
		o := got[rt]
		level := string(o.Level)
		if strings.Contains(o.Evidence, "did not complete") {
			level = "no answer"
			t.Errorf("%s: %s", rt, o.Evidence)
		}
		t.Logf("%-36s %-12s %s", rt, level, o.Evidence)
		page += fmt.Sprintf("| `%s` | %s | %s |\n", rt, level, strings.ReplaceAll(o.Evidence, "|", "\\|"))
	}
	onThePage(t, page)
}

// onThePage adds text to the page of a run on GitHub, when there is one.
func onThePage(t *testing.T, text string) {
	t.Helper()
	name := os.Getenv("GITHUB_STEP_SUMMARY")
	if name == "" {
		return
	}
	f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text + "\n"); err != nil {
		t.Fatal(err)
	}
}
