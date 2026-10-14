package codeanalysis_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"preflight/applyerr"
	"preflight/codeanalysis"
	"preflight/codeprivacy"
	"preflight/core"
)

func readRepo(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	root := filepath.Join("testdata", dir)
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		b, _ := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		files[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

type fakeProvider struct {
	answer string
	got    codeprivacy.ProviderRequest
	called int
}

func (f *fakeProvider) Kind() codeprivacy.ProviderKind { return codeprivacy.ProviderLocal }
func (f *fakeProvider) Destination() string            { return "http://127.0.0.1:1/v1" }
func (f *fakeProvider) Complete(_ context.Context, r codeprivacy.ProviderRequest) (string, error) {
	f.called++
	f.got = r
	return f.answer, nil
}

func gateFor(p *fakeProvider, consent bool) (*codeprivacy.Gate, *[]codeprivacy.SentRun) {
	d := codeprivacy.Disclosure{Version: "v", Provider: codeprivacy.ProviderLocal, Destination: "http://127.0.0.1:1/v1"}
	var runs []codeprivacy.SentRun
	return &codeprivacy.Gate{
		Provider: p, Disclosure: d,
		Consent: func(context.Context, string) (codeprivacy.Consent, error) {
			if !consent {
				return codeprivacy.Consent{}, nil
			}
			return codeprivacy.Consent{Granted: true, Provider: d.Provider, Destination: d.Destination, DisclosureVersion: d.Version}, nil
		},
		SaveRun:  func(_ context.Context, r codeprivacy.SentRun) error { runs = append(runs, r); return nil },
		Scrubber: applyerr.NewScrubber(nil),
	}, &runs
}

func TestSelect_FindsTheTopicsInTheSeededRepo_AndNeverASensitiveFile(t *testing.T) {
	files := readRepo(t, "seeded")
	files[".env"] = "DB_PASSWORD=hunter2hunter2\nrequests.get(url)\n"
	files["config/prod.tfvars"] = "requests.get(x)"
	cands := codeanalysis.Select("api", files, 20)
	got := map[codeanalysis.Pattern]map[string]bool{}
	for _, c := range cands {
		if got[c.Pattern] == nil {
			got[c.Pattern] = map[string]bool{}
		}
		got[c.Pattern][c.Snippet.Path] = true
		if strings.Contains(c.Snippet.Path, ".env") || strings.HasSuffix(c.Snippet.Path, ".tfvars") {
			t.Errorf("a file that holds secrets was selected: %s", c.Snippet.Path)
		}
		if lines := c.Snippet.EndLine - c.Snippet.StartLine + 1; lines > 40 {
			t.Errorf("%s spans %d lines; a snippet is a window, not a file", c.Snippet.Path, lines)
		}
		if c.Snippet.Purpose == "" {
			t.Errorf("snippet without a purpose: %+v", c.Snippet)
		}
	}
	for pat, file := range map[codeanalysis.Pattern]string{
		codeanalysis.NoTimeout: "app/client.py", codeanalysis.RetryWithoutBackoff: "app/worker.py",
		codeanalysis.OversizedPool: "app/db.py", codeanalysis.NPlusOne: "app/orders.py",
	} {
		if !got[pat][file] {
			t.Errorf("no %s snippet from %s; got %v", pat, file, got)
		}
	}
	again := codeanalysis.Select("api", files, 20)
	a, _ := json.Marshal(cands)
	b, _ := json.Marshal(again)
	if string(a) != string(b) {
		t.Error("Select is not deterministic")
	}
}

func TestSelect_RespectsTheLimitAndGivesEveryTopicAShare(t *testing.T) {
	files := readRepo(t, "seeded")
	cands := codeanalysis.Select("api", files, 4)
	if len(cands) != 4 {
		t.Fatalf("got %d candidates, want 4", len(cands))
	}
	pats := map[codeanalysis.Pattern]bool{}
	for _, c := range cands {
		pats[c.Pattern] = true
	}
	if len(pats) < 3 {
		t.Errorf("only %d topics represented in %v; one noisy topic crowded the others out", len(pats), pats)
	}
}

func sentFrom(cands []codeanalysis.Candidate) []codeprivacy.SentSnippet {
	var out []codeprivacy.SentSnippet
	for i, c := range cands {
		out = append(out, codeprivacy.SentSnippet{Seq: i + 1, Path: c.Snippet.Path, StartLine: c.Snippet.StartLine, EndLine: c.Snippet.EndLine, Purpose: c.Snippet.Purpose, Content: c.Snippet.Content})
	}
	return out
}

func TestParse_AcceptsCitedFindings_AndEveryOneStartsUnconfirmedWithLLMProvenance(t *testing.T) {
	sent := []codeprivacy.SentSnippet{{Path: "app/client.py", StartLine: 1, EndLine: 12, Content: "x"}}
	ans := "Here you go:\n```json\n" + `{"hypotheses":[{"pattern":"no_timeout","title":"Payment call has no timeout","explanation":"The POST to the payments service can wait forever.","citations":[{"path":"app/client.py","start_line":7,"end_line":8}]}]}` + "\n```"
	hs, rej, err := codeanalysis.Parse(ans, "api", "run-1", sent, "m")
	if err != nil || len(rej) != 0 || len(hs) != 1 {
		t.Fatalf("hs=%v rej=%v err=%v", hs, rej, err)
	}
	h := hs[0]
	if h.Status != codeanalysis.NotYetConfirmed || h.Label != "AI suspected — not yet confirmed" || h.Provenance.Kind != core.KindLLMReasoned || h.Provenance.Validate() != nil {
		t.Errorf("hypothesis = %+v", h)
	}
	if h.CheckKind != codeanalysis.CheckFaultSlowDependency || h.CheckDetail == "" || h.NodeID != "api" || h.RunID != "run-1" {
		t.Errorf("how to check / links = %+v", h)
	}
	hs2, _, _ := codeanalysis.Parse(ans, "api", "run-2", sent, "m")
	if hs2[0].ID != h.ID {
		t.Error("the same finding must keep its id across runs, so a test result still finds it")
	}
}

func TestParse_RejectsEveryKindOfBadCitation(t *testing.T) {
	sent := []codeprivacy.SentSnippet{{Path: "app/client.py", StartLine: 5, EndLine: 12, Content: "x"}}
	one := func(pattern, expl, cite string) string {
		return `{"hypotheses":[{"pattern":"` + pattern + `","title":"t","explanation":"` + expl + `","citations":[` + cite + `]}]}`
	}
	cases := map[string]string{
		"a file that was not sent":          one("no_timeout", "e", `{"path":"app/other.py","start_line":6,"end_line":7}`),
		"lines before the snippet":          one("no_timeout", "e", `{"path":"app/client.py","start_line":1,"end_line":6}`),
		"lines after the snippet":           one("no_timeout", "e", `{"path":"app/client.py","start_line":10,"end_line":30}`),
		"an inverted range":                 one("no_timeout", "e", `{"path":"app/client.py","start_line":9,"end_line":6}`),
		"no citation":                       one("no_timeout", "e", ``),
		"a pattern that is not on the list": one("memory_leak", "e", `{"path":"app/client.py","start_line":6,"end_line":7}`),
		"prose naming an unsent file":       one("no_timeout", "see secrets_loader.py for why", `{"path":"app/client.py","start_line":6,"end_line":7}`),
	}
	for name, ans := range cases {
		hs, rej, err := codeanalysis.Parse(ans, "api", "r", sent, "m")
		if err != nil || len(hs) != 0 || len(rej) != 1 {
			t.Errorf("%s: hs=%v rej=%v err=%v; want the finding rejected", name, hs, rej, err)
		}
	}
	if _, _, err := codeanalysis.Parse("no json here", "api", "r", sent, "m"); err == nil {
		t.Error("an answer with no JSON was accepted")
	}
}

func TestParse_OneBadFindingDoesNotTakeTheGoodOnesWithIt(t *testing.T) {
	sent := []codeprivacy.SentSnippet{{Path: "a.py", StartLine: 1, EndLine: 20, Content: "x"}}
	ans := `{"hypotheses":[
	 {"pattern":"no_timeout","title":"t","explanation":"e","citations":[{"path":"a.py","start_line":2,"end_line":3}]},
	 {"pattern":"n_plus_one","title":"t","explanation":"e","citations":[{"path":"zzz.py","start_line":2,"end_line":3}]}]}`
	hs, rej, _ := codeanalysis.Parse(ans, "api", "r", sent, "m")
	if len(hs) != 1 || len(rej) != 1 || hs[0].Pattern != codeanalysis.NoTimeout {
		t.Errorf("hs=%v rej=%v", hs, rej)
	}
}

func TestAnalyse_WithoutConsentNothingIsSentAndThereAreNoHypotheses(t *testing.T) {
	p := &fakeProvider{answer: `{"hypotheses":[]}`}
	gate, runs := gateFor(p, false)
	cands := codeanalysis.Select("api", readRepo(t, "seeded"), 20)
	res, err := codeanalysis.Analyse(context.Background(), gate, "s", "api", "m", cands)
	if err == nil || p.called != 0 || len(res.Hypotheses) != 0 || res.Refused == nil || res.Refused.Code != codeprivacy.CodeConsentRequired {
		t.Fatalf("err=%v called=%d res=%+v; want a consent refusal and nothing sent", err, p.called, res)
	}
	if len(*runs) != 1 || len((*runs)[0].Snippets) != 0 {
		t.Errorf("the refusal must be logged with no snippets: %+v", *runs)
	}
}

func TestAnalyse_WithConsentSendsScrubbedSnippets_LogsThemFirst_AndCitesOnlyWhatWasSent(t *testing.T) {
	files := readRepo(t, "seeded")
	files["app/client.py"] += "\nAPI_TOKEN = 'ghp_PLANTEDtoken1234567890abcdef'\nrequests.get(PAYMENTS_URL)\n"
	cands := codeanalysis.Select("api", files, 20)
	p := &fakeProvider{}
	gate, runs := gateFor(p, true)
	p.answer = `{"hypotheses":[
	  {"pattern":"no_timeout","title":"Payment call can hang","explanation":"No timeout is set.","citations":[{"path":"app/client.py","start_line":8,"end_line":9}]},
	  {"pattern":"retry_without_backoff","title":"Fixed one-second retry","explanation":"Retries forever at a fixed delay.","citations":[{"path":"app/worker.py","start_line":8,"end_line":12}]},
	  {"pattern":"oversized_pool","title":"Pool of 500","explanation":"Could exhaust the database.","citations":[{"path":"app/db.py","start_line":5,"end_line":7}]},
	  {"pattern":"n_plus_one","title":"Query per order","explanation":"One query per order.","citations":[{"path":"app/orders.py","start_line":9,"end_line":10}]},
	  {"pattern":"no_timeout","title":"made up","explanation":"x","citations":[{"path":"app/missing.py","start_line":1,"end_line":2}]}]}`
	res, err := codeanalysis.Analyse(context.Background(), gate, "s", "api", "m", cands)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hypotheses) != 4 || len(res.Rejected) != 1 {
		t.Fatalf("hypotheses=%d rejected=%v; want the four cited findings and the invented one rejected", len(res.Hypotheses), res.Rejected)
	}
	for _, s := range p.got.Snippets {
		if strings.Contains(s.Content, "PLANTED") {
			t.Errorf("a planted token reached the provider in %s", s.Path)
		}
	}
	if len(*runs) == 0 || len((*runs)[0].Snippets) == 0 {
		t.Fatal("the run was not logged before the send")
	}
	for _, h := range res.Hypotheses {
		if h.RunID != res.Run.RunID || h.Status != codeanalysis.NotYetConfirmed {
			t.Errorf("hypothesis %+v", h)
		}
	}
}

func TestApply_OnlyARealObservedTestResultChangesAHypothesis(t *testing.T) {
	sent := []codeprivacy.SentSnippet{{Path: "a.py", StartLine: 1, EndLine: 20, Content: "x"}}
	hs, _, _ := codeanalysis.Parse(`{"hypotheses":[{"pattern":"no_timeout","title":"t","explanation":"e","citations":[{"path":"a.py","start_line":2,"end_line":3}]}]}`, "api", "r", sent, "m")
	h := hs[0]
	now := time.Now()

	// Nothing applied: still unconfirmed, however many times it is looked at.
	same, refused := codeanalysis.Apply(hs, nil)
	if same[0].Status != codeanalysis.NotYetConfirmed || len(refused) != 0 {
		t.Fatalf("no result must change nothing: %+v %v", same[0], refused)
	}

	// An LLM-reasoned "result" is refused.
	forged := codeanalysis.TestResult{HypothesisID: h.ID, Kind: h.CheckKind, Outcome: codeanalysis.OutcomeConfirmed, At: now,
		Provenance: core.NewProvenance(core.KindLLMReasoned, "reason/m").WithReason("I re-read my own output")}
	if out, refused := codeanalysis.Apply(hs, []codeanalysis.TestResult{forged}); out[0].Status != codeanalysis.NotYetConfirmed || len(refused) != 1 {
		t.Errorf("a result the model wrote was accepted: %+v %v", out[0], refused)
	}
	// A real result for a different kind of test is refused.
	wrong := codeanalysis.NewTestResult(h.ID, codeanalysis.CheckLoadSoak, codeanalysis.OutcomeConfirmed, "d", "locallab:k6")
	if out, refused := codeanalysis.Apply(hs, []codeanalysis.TestResult{wrong}); out[0].Status != codeanalysis.NotYetConfirmed || len(refused) != 1 {
		t.Errorf("a result for another kind of test decided this hypothesis: %+v %v", out[0], refused)
	}
	// An unknown hypothesis is refused.
	if _, refused := codeanalysis.Apply(hs, []codeanalysis.TestResult{codeanalysis.NewTestResult("hyp-nope", h.CheckKind, codeanalysis.OutcomeConfirmed, "d", "x")}); len(refused) != 1 {
		t.Error("a result for no hypothesis was accepted")
	}
	// Inconclusive changes nothing.
	inc := codeanalysis.NewTestResult(h.ID, h.CheckKind, codeanalysis.OutcomeInconclusive, "the dependency never slowed", "locallab:toxiproxy")
	if out, _ := codeanalysis.Apply(hs, []codeanalysis.TestResult{inc}); out[0].Status != codeanalysis.NotYetConfirmed {
		t.Error("an inconclusive test decided the hypothesis")
	}
	// A real result decides it, in either direction; the input slice is not modified.
	ok := codeanalysis.NewTestResult(h.ID, h.CheckKind, codeanalysis.OutcomeConfirmed, "requests hung for 30s", "locallab:toxiproxy")
	out, refused := codeanalysis.Apply(hs, []codeanalysis.TestResult{ok})
	if out[0].Status != codeanalysis.Confirmed || len(refused) != 0 || hs[0].Status != codeanalysis.NotYetConfirmed {
		t.Errorf("confirmed: %+v refused=%v original=%v", out[0], refused, hs[0].Status)
	}
	if tier := *out[0].Result.Provenance.EvidenceTier; tier != core.EvidenceTierFunctional {
		t.Errorf("a local test result is typed %v, want functional (I5)", tier)
	}
	no := codeanalysis.NewTestResult(h.ID, h.CheckKind, codeanalysis.OutcomeNotConfirmed, "returned in 2s", "locallab:toxiproxy")
	if out, _ := codeanalysis.Apply(hs, []codeanalysis.TestResult{no}); out[0].Status != codeanalysis.NotConfirmed {
		t.Errorf("not_confirmed: %+v", out[0])
	}
}

func TestEveryPatternHasAFixedLocalTest(t *testing.T) {
	for _, p := range codeanalysis.AllPatterns {
		if k, d, ok := codeanalysis.CheckFor(p); !ok || k == "" || d == "" {
			t.Errorf("pattern %s has no local test", p)
		}
	}
	if _, _, ok := codeanalysis.CheckFor("made_up"); ok {
		t.Error("an unknown pattern has a test")
	}
}
