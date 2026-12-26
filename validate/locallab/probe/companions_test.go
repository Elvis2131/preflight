package probe_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"preflight/providers"
	"preflight/validate/locallab/probe"
)

// A type is untried (untried_locally in providers/aws) or its answer is recorded, never both.
func TestUntriedTypesAreNotRecorded(t *testing.T) {
	cov, err := probe.Load(coveragePath)
	if err != nil {
		t.Fatal(err)
	}
	aws, _ := registries(t)
	for rt := range aws.UntriedLocally() {
		if o, ok := cov.Services[rt]; ok {
			t.Errorf("%s is recorded as %s: take its untried_locally entry away", rt, o.Level)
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

// companionProbes are the probes of the companions, and Aurora's, which is like them: one call, and what came of it.
func companionProbes() []probe.Probe {
	return slices.DeleteFunc(probe.All(), func(p probe.Probe) bool {
		return !slices.Contains(companions, p.ResourceTypes[0]) && p.ResourceTypes[0] != "aws_rds_cluster"
	})
}

func TestCompanionProbes_NeverClaimMoreThanAnAcceptedCall(t *testing.T) {
	probes := companionProbes()
	if len(probes) != len(companions)+1 {
		t.Fatalf("%d probes for %d companions and Aurora", len(probes), len(companions))
	}
	s, _ := answers(t)
	for rt, o := range probe.RunAll(context.Background(), probe.NewClient(s.URL, nil), probes) {
		if o.Level != providers.LocalAPIOnly || strings.Contains(o.Evidence, "did not complete") {
			t.Errorf("%s = %+v; an accepted call is api_only, and never more", rt, o)
		}
	}
	s, _ = answers(t, "CreateDBCluster", "CreateTargetGroup", "CreateInstanceProfile", "policy", "event-source-mappings")
	for rt, o := range probe.RunAll(context.Background(), probe.NewClient(s.URL, nil), probes) {
		if o.Level != providers.LocalNotEmulated || !strings.Contains(o.Evidence, "Floci refuses") {
			t.Errorf("%s = %+v; a refused call is not_emulated", rt, o)
		}
	}
}
