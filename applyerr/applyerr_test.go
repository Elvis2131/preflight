package applyerr

import (
	"os"
	"strings"
	"testing"
)

// addresses mirrors generate.Bundle.Addresses for the fixture design.
var addresses = map[string]string{
	"n-subnet-b": "aws_subnet.app_b",
	"n-db-sng":   "aws_db_subnet_group.db",
	"n-route":    "aws_route.public_default",
	"n-web":      "aws_instance.web",
	"n-sg-rule":  "aws_security_group_rule.from_lb",
	"n-logs":     "aws_s3_bucket.logs",
}

func mapFixture(t *testing.T, sensitive []string) []BoxError {
	t.Helper()
	f, err := os.Open("testdata/apply.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, err := Map(f, addresses, sensitive)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestMap_CommonErrorClassesLandOnTheirBox(t *testing.T) {
	got := mapFixture(t, nil)
	want := []struct {
		node  string
		class Class
	}{
		{"n-subnet-b", ClassCIDROverlap},
		{"n-db-sng", ClassSubnetGroupOneAZ},
		{"n-route", ClassRouteTargetMissing}, // linked via snippet context, no address field
		{"n-web", ClassInstanceTypeInvalid},  // indexed address aws_instance.web[0]
		{"n-sg-rule", ClassSGReferenceMissing},
	}
	if len(got) < len(want) {
		t.Fatalf("got %d errors, want at least %d", len(got), len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.NodeID != w.node || g.Class != w.class {
			t.Errorf("error %d: got node=%q class=%q, want node=%q class=%q", i, g.NodeID, g.Class, w.node, w.class)
		}
		if g.Explanation == "" {
			t.Errorf("error %d (%s): no built-in explanation", i, w.class)
		}
		if g.Raw == "" {
			t.Errorf("error %d: raw error dropped", i)
		}
	}
}

func TestMap_OnlyErrorsAreReturned(t *testing.T) {
	// The fixture's version line, non-JSON line and warning are all skipped.
	if got := mapFixture(t, nil); len(got) != 7 {
		t.Fatalf("got %d errors, want 7 (warnings and non-diagnostic lines skipped)", len(got))
	}
}

func TestMap_UnlinkableErrorsAreNotGuessed(t *testing.T) {
	got := mapFixture(t, nil)
	provider, module := got[5], got[6]
	if provider.NodeID != "" {
		t.Errorf("provider error with no address linked to %q; want unlinked", provider.NodeID)
	}
	// module.other.aws_s3_bucket.logs shares a TYPE.NAME suffix with a canvas node but
	// is not one of ours: linking it would be a fuzzy match.
	if module.NodeID != "" {
		t.Errorf("module-qualified address linked to %q; want unlinked", module.NodeID)
	}
	if provider.Class != ClassUnknown || provider.Explanation != "" {
		t.Errorf("unrecognised error got class %q / explanation %q", provider.Class, provider.Explanation)
	}
}

// What Floci 2.2.0 answers when it does not have an operation, as the provider passes it on.
func TestClassify_WhatTheLocalAWSDoesNotHave(t *testing.T) {
	for raw, want := range map[string]Class{
		"creating RDS Proxy (x): operation error RDS: CreateDBProxy, https response error StatusCode: 400, api error UnsupportedOperation: Operation CreateDBProxy is not supported.": ClassNotInLocalAWS,
		"api error InvalidAction: Action BatchGetThings is not supported":                                       ClassNotInLocalAWS,
		"Unsupported: Your requested instance type (m9.x) is not supported in your requested Availability Zone": ClassInstanceTypeInvalid,
		"api error InternalError: something else":                                                               ClassUnknown,
	} {
		if got := classify(raw); got != want {
			t.Errorf("%q = %s, want %s", raw, got, want)
		}
	}
}

// What Floci 2.2.0 answers when an earlier environment left something behind, seen on 2026-12-27.
func TestClassify_WhatIsThereAlready(t *testing.T) {
	for raw, want := range map[string]Class{
		"creating Athena WorkGroup (preflight-reports): operation error Athena: CreateWorkGroup, https response error StatusCode: 400, InvalidRequestException: WorkGroup already exists": ClassNameTaken,
		"api error BucketAlreadyOwnedByYou: Your previous request to create the named bucket succeeded":                                                                                   ClassNameTaken,
		"api error InvalidPermission.Duplicate: the specified rule already exists":                                                                                                        ClassUnknown,
	} {
		if got := classify(raw); got != want {
			t.Errorf("%q = %s, want %s", raw, got, want)
		}
	}
}

func TestExplanations_AreWhatHappenedAndWhatToDo(t *testing.T) {
	for class, text := range explanations {
		if what, todo, ok := strings.Cut(text, ". "); !ok || what == "" || !strings.HasSuffix(todo, ".") {
			t.Errorf("%s: %q; want two sentences", class, text)
		}
	}
}

func TestMap_PlantedSecretsNeverSurvive(t *testing.T) {
	const planted = "hunter2-planted"
	got := mapFixture(t, []string{planted})
	for _, g := range got {
		for _, secret := range []string{planted, "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "AKIAIOSFODNN7EXAMPLE"} {
			if strings.Contains(g.Raw, secret) || strings.Contains(g.Explanation, secret) || strings.Contains(g.Address, secret) {
				t.Errorf("secret %q leaked in %+v", secret, g)
			}
		}
	}
	if !strings.Contains(got[5].Raw, "ExpiredToken") {
		t.Errorf("scrubbing removed the non-secret error text: %q", got[5].Raw)
	}
}

func TestScrubber(t *testing.T) {
	s := NewScrubber([]string{"short", "short-and-longer", ""})
	cases := map[string]string{
		"key AKIAIOSFODNN7EXAMPLE used":             "key [redacted] used",
		"sts ASIAABCDEFGHIJKLMNOP":                  "sts [redacted]",
		`"SecretAccessKey": "abc/def+ghi"`:          `"SecretAccessKey": "[redacted]"`,
		"aws_session_token=FQoGZXIvYXdzEXAMPLE x":   "aws_session_token=[redacted] x",
		"Authorization: Bearer eyJhbGc.payload.sig": "Authorization: Bearer [redacted]",
		"value short-and-longer here":               "value [redacted] here",
		"no secrets in this line":                   "no secrets in this line",
	}
	for in, want := range cases {
		if got := s.Scrub(in); got != want {
			t.Errorf("Scrub(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestScrubCounted(t *testing.T) {
	s := NewScrubber([]string{"hunter2-db"})
	in := "key AKIAIOSFODNN7EXAMPLE\npassword = \"p@ss\"\nAuthorization: Bearer abc.def\n" +
		"-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY-----\nconn hunter2-db"
	out, counts := s.ScrubCounted(in)
	want := map[string]int{"aws_access_key": 1, "password": 1, "bearer_token": 1, "private_key": 1, "sensitive_value": 1}
	for k, n := range want {
		if counts[k] != n {
			t.Errorf("counts[%q] = %d, want %d (all: %v)", k, counts[k], n, counts)
		}
	}
	for _, leak := range []string{"AKIAIOSFODNN7EXAMPLE", "p@ss", "abc.def", "MIIEow", "hunter2-db"} {
		if strings.Contains(out, leak) {
			t.Errorf("secret %q survived scrubbing: %q", leak, out)
		}
	}
	if out != s.Scrub(in) {
		t.Error("ScrubCounted and Scrub disagree on the scrubbed text")
	}
	if _, again := s.ScrubCounted(out); len(again) != 0 {
		t.Errorf("scrubbing scrubbed text counted %v; already-redacted text must not count", again)
	}
}
