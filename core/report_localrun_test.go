package core_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"preflight/core"
	"preflight/golden/localrun"
)

func reportWithLocalRun(t *testing.T, session string) core.Report {
	t.Helper()
	return buildGoldenReportForHTML(t, session).WithLocalRun(localrun.Sample())
}

func TestGoldenReportWithLocalRun_JSONAndHTMLAreByteIdentical(t *testing.T) {
	r := reportWithLocalRun(t, "golden")
	got, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("../golden/fixtures/aws.report.localrun.json")
	if err != nil {
		t.Fatalf("%v (run `go run ./cmd/gen-golden-fixtures`)", err)
	}
	if string(got)+"\n" != string(want) {
		t.Fatal("golden/fixtures/aws.report.localrun.json is stale — regenerate with `go run ./cmd/gen-golden-fixtures` and hand-verify the diff")
	}
	html, err := core.RenderReportHTML(r)
	if err != nil {
		t.Fatal(err)
	}
	wantHTML, _ := os.ReadFile("../golden/fixtures/aws.report.localrun.html")
	if html != string(wantHTML) {
		t.Fatal("golden/fixtures/aws.report.localrun.html is stale — regenerate with `go run ./cmd/gen-golden-fixtures`")
	}
	// Negative control: a different session must not match.
	other, _ := json.MarshalIndent(reportWithLocalRun(t, "deliberately-different"), "", "  ")
	if string(other)+"\n" == string(want) {
		t.Fatal("the byte comparison does not discriminate")
	}
}

func TestLocalRun_TheDisclaimerIsInTheJSONAndTheHTML_AndTheTitleThePDFCarries(t *testing.T) {
	r := reportWithLocalRun(t, "golden")
	b, _ := json.Marshal(r)
	var back struct {
		LocalRun struct {
			Disclaimer string `json:"disclaimer"`
			Tier       string `json:"tier"`
			AsOf       string `json:"as_of"`
		} `json:"local_run"`
	}
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(back.LocalRun.Disclaimer, "not an AWS performance figure") || back.LocalRun.Tier != "functional" || back.LocalRun.AsOf == "" {
		t.Errorf("JSON: %+v", back.LocalRun)
	}
	html, _ := core.RenderReportHTML(r)
	if !strings.Contains(html, "not an AWS performance figure") || !strings.Contains(html, `data-local-run-disclaimer="true"`) {
		t.Error("the HTML lacks the local-run disclaimer")
	}
	// The PDF is this HTML printed, and a PDF's title is stored as plain text, so it is where a test can see the label.
	if !strings.Contains(html, "<title>Architecture Assurance Report — payments-api v1 (includes local-run results: measured on your machine, not AWS performance figures)</title>") {
		t.Error("the page title does not carry the local-run label")
	}
	// Without a local run, none of it appears.
	plain, _ := core.RenderReportHTML(buildGoldenReportForHTML(t, "golden"))
	if strings.Contains(plain, "Local run") || strings.Contains(plain, "measured on your machine") {
		t.Error("a report with no local run mentions one")
	}
}

func TestLocalRun_EveryItemTracesToAStoredRecord_AnOrphanIsCaught(t *testing.T) {
	s := localrun.Sample()
	if missing := s.UnreferencedLocalRecords(); len(missing) != 0 {
		t.Fatalf("the sample cites records it does not list: %v", missing)
	}
	for name, mutate := range map[string]func(*core.ReportLocalRun){
		"a fault":      func(s *core.ReportLocalRun) { s.Faults[0].RecordID = "ft99" },
		"a load test":  func(s *core.ReportLocalRun) { s.LoadTests[0].RecordID = "ld99" },
		"a journey":    func(s *core.ReportLocalRun) { s.Journeys[0].RecordID = "jr99" },
		"evidence":     func(s *core.ReportLocalRun) { s.Hypotheses[0].EvidenceRecordID = "ft99" },
		"the sent run": func(s *core.ReportLocalRun) { s.Hypotheses[0].SentRunID = "run-9999" },
		"the build":    func(s *core.ReportLocalRun) { s.Build.RecordID = "events@999" },
	} {
		c := localrun.Sample()
		mutate(&c)
		if len(c.UnreferencedLocalRecords()) == 0 {
			t.Errorf("an orphan %s was not caught", name)
		}
	}
}

func TestLocalRun_UntestedHypothesesAreListedNotDropped_AndStatusFollowsTheEvidence(t *testing.T) {
	r := reportWithLocalRun(t, "golden")
	var untested, decided int
	for _, h := range r.LocalRun.Hypotheses {
		switch h.Status {
		case "not_yet_confirmed":
			untested++
			if h.Evidence != "" || h.EvidenceRecordID != "" {
				t.Errorf("an untested hypothesis carries evidence: %+v", h)
			}
		case "confirmed", "not_confirmed":
			decided++
			if h.Evidence == "" || h.EvidenceRecordID == "" {
				t.Errorf("a decided hypothesis has no evidence record: %+v", h)
			}
		}
		if h.Provenance.Kind != core.KindLLMReasoned || h.Provenance.Validate() != nil {
			t.Errorf("a hypothesis is not llm_reasoned: %+v", h.Provenance)
		}
	}
	if untested != 1 || decided != 2 {
		t.Errorf("untested=%d decided=%d; the sample has one of each kind and every one must be listed", untested, decided)
	}
	html, _ := core.RenderReportHTML(r)
	if !strings.Contains(html, "AI suspected — not yet confirmed (untested)") {
		t.Error("the HTML does not show the untested hypothesis as such")
	}
}

func TestLocalRun_TheSectionAddsNoVerdictOfItsOwn_AndTheReportStillValidates(t *testing.T) {
	r := reportWithLocalRun(t, "golden")
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if r.LocalRun.Provenance.Kind != core.KindDerived {
		t.Errorf("provenance = %+v", r.LocalRun.Provenance)
	}
	// The rest of the report is exactly what it was without the section.
	plain := buildGoldenReportForHTML(t, "golden")
	a, _ := json.Marshal(plain)
	r.LocalRun = nil
	b, _ := json.Marshal(r)
	if string(a) != string(b) {
		t.Error("attaching the local run changed the rest of the report")
	}
}
