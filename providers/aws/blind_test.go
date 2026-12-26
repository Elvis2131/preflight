package aws

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"preflight/core"
)

const blindKey = "testdata/blind/2026-12-25.json"

type blindRow struct {
	ID, From, To, Label, Quote, URL string
	Purpose                         *string
	FromSettings                    map[string]string `json:"from_settings"`
	ToSettings                      map[string]string `json:"to_settings"`
}

// keyWasWrong lists the rows of the blind key that an AWS page proves wrong: the label the row should have had, that
// page, and what it says. The key itself is never edited. A row that Preflight merely disagrees with does not belong
// here. No row has been proved wrong so far.
var keyWasWrong = map[string]struct{ label, url, says string }{}

// What the data scores on the key now, as testdata/blind/README.md publishes it. The people who fixed the data had seen
// the key, so this only guards what was fixed. The blind score is the first one in that file.
const (
	blindRowsRight        = 207
	blindRowsUnsure       = 9
	blindRowsNotCheckable = 50
)

// TestBlindKey asks every row of the key as it was asked the first time. Any warning about a connection AWS documents
// fails, and so does any "possible" on one that it does not. "Could not check" is honest, so it only counts.
func TestBlindKey(t *testing.T) {
	raw, err := os.ReadFile(blindKey)
	if err != nil {
		t.Fatal(err)
	}
	var rows []blindRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	cat := core.NewServiceCatalogue(loadServices(t).AsWritten)
	seen := map[string]bool{}
	right, unsure, unchecked := 0, 0, []string{}
	for _, r := range rows {
		seen[r.ID] = true
		label, url := r.Label, r.URL
		if w, ok := keyWasWrong[r.ID]; ok {
			label, url = w.label, w.url
		}
		q := core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: r.From, Settings: r.FromSettings},
			Target: core.ConnectionEnd{ServiceID: r.To, Settings: r.ToSettings}, Edge: core.EdgeTypeRoutesTo}
		if r.Purpose != nil {
			q.Purpose = *r.Purpose
		}
		switch q.Purpose {
		case "application": // the key's word for what a design calls a request
			q.Purpose = "request"
		case "replication":
			q.Edge = core.EdgeTypeReplicatesTo
		}
		got := core.CheckConnection(cat, q)
		warned := got.Verdict == core.ConnectionNoDocumentedPath || got.Verdict == core.ConnectionNotSupported
		possible := got.Verdict == core.ConnectionPossible
		var documented bool
		switch label {
		case "unsure":
			unsure++
			continue
		case "possible":
			documented = true
		case "no_way_found", "not_supported":
		default:
			t.Fatalf("%s: unknown label %q", r.ID, label)
		}
		switch {
		case documented && warned:
			t.Errorf("%s: false warning. %s -> %s %s: got %s: %s\nAWS documents it: %s\n%s", r.ID, r.From, r.To, q.Purpose, got.Verdict, got.Reason, r.Quote, url)
		case !documented && possible:
			t.Errorf("%s: missed. %s -> %s %s: got possible: %s\nThe key found no way: %s\n%s", r.ID, r.From, r.To, q.Purpose, got.Reason, r.Quote, url)
		case !possible && !warned:
			unchecked = append(unchecked, r.ID)
		default:
			right++
		}
	}
	if right != blindRowsRight || unsure != blindRowsUnsure || len(unchecked) != blindRowsNotCheckable {
		t.Errorf("%d rows right, %d unsure and %d not checkable, but the README says %d, %d and %d. If the change is meant, update both. Not checkable: %s",
			right, unsure, len(unchecked), blindRowsRight, blindRowsUnsure, blindRowsNotCheckable, strings.Join(unchecked, " "))
	}
	for id, w := range keyWasWrong {
		if !seen[id] || w.says == "" || !strings.HasPrefix(w.url, "https://docs.aws.amazon.com/") {
			t.Errorf("%s: name a row of the key, the AWS page that proves it wrong, and what the page says", id)
		}
	}
}
