package core_test

// PC-20's own acceptance criteria, hand-verified: (1) Waiver schema captures who/what
// finding/when/why/against which version/optional expiry — checked structurally below;
// (2) a waived finding displays as accepted in the scorecard, not hidden entirely —
// checked behaviorally via core.ApplyAcceptedRisks; (3) ADR objects link to failure modes and
// controls by ID — checked structurally below. See core/adr.go's own doc comments for
// the full design reasoning (especially Waiver.AgainstVersion being a >= floor, not an
// exact-match gate).

import (
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"preflight/core"
)

func TestWaiverSchemaCapturesRequiredFields(t *testing.T) {
	typ := reflect.TypeOf(core.Waiver{})
	for _, want := range []string{"AcceptedBy", "FindingID", "AcceptedAt", "Reason", "AgainstVersion", "ExpiresAt"} {
		if _, ok := typ.FieldByName(want); !ok {
			t.Errorf("core.Waiver has no %s field", want)
		}
	}
}

func TestADRLinksFailureModesAndControlsByID(t *testing.T) {
	adr := core.ADR{
		ID:                    "adr.1",
		Decision:              "Accept single-AZ RDS in staging",
		Reason:                "Cost outweighs risk for a non-production environment",
		ControlsSatisfied:     []string{"control.rds-storage-encryption"},
		FailureModesAddressed: []string{"finding.zone-kill.eu-west-1a"},
		Provenance:            core.NewProvenance(core.KindStated, "test"),
	}
	if err := adr.Validate(); err != nil {
		t.Fatalf("valid ADR failed schema validation: %v", err)
	}
	// "linked by ID" (PRD §4) means these are plain string IDs, not embedded copies of
	// the objects they reference — checked structurally so a future change back to
	// embedding would fail loudly here, not just get discovered by inspection.
	typ := reflect.TypeOf(core.ADR{})
	for _, name := range []string{"ControlsSatisfied", "FailureModesAddressed"} {
		f, ok := typ.FieldByName(name)
		if !ok {
			t.Fatalf("core.ADR has no %s field", name)
		}
		if f.Type.Kind() != reflect.Slice || f.Type.Elem().Kind() != reflect.String {
			t.Errorf("core.ADR.%s = %s, want []string (linked by ID, not an embedded object)", name, f.Type)
		}
	}
}

func mustWaiver(t *testing.T, findingID string, againstVersion int, expiresAt *string) core.Waiver {
	t.Helper()
	w := core.Waiver{
		AcceptedBy:     "alice@example.com",
		FindingID:      findingID,
		AcceptedAt:     "2026-01-01T00:00:00Z",
		Reason:         "accepted for this quarter's cost/risk trade-off",
		AgainstVersion: againstVersion,
		ExpiresAt:      expiresAt,
	}
	if err := w.Validate(); err != nil {
		t.Fatalf("test waiver failed its own schema validation: %v", err)
	}
	return w
}

func TestWaiverApplies_VersionFloorNotExactMatch(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	w := mustWaiver(t, "finding.x", 3, nil)

	cases := []struct {
		version int
		want    bool
	}{
		{2, false}, // waiver accepted against version 3 says nothing about an earlier version
		{3, true},  // exact match: applies
		{4, true},  // later version: still applies — this is the whole point of the object
		{99, true},
	}
	for _, c := range cases {
		if got := w.Applies(c.version, now); got != c.want {
			t.Errorf("Applies(version=%d) = %v, want %v", c.version, got, c.want)
		}
	}
}

func TestWaiverApplies_Expiry(t *testing.T) {
	future := "2027-01-01T00:00:00Z"
	past := "2025-01-01T00:00:00Z"
	malformed := "not-a-date"
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

	if !mustWaiver(t, "finding.x", 1, nil).Applies(5, now) {
		t.Error("no ExpiresAt should mean never expires")
	}
	if !mustWaiver(t, "finding.x", 1, &future).Applies(5, now) {
		t.Error("a future ExpiresAt should still apply")
	}
	if mustWaiver(t, "finding.x", 1, &past).Applies(5, now) {
		t.Error("a past ExpiresAt should no longer apply")
	}
	if mustWaiver(t, "finding.x", 1, &malformed).Applies(5, now) {
		t.Error("an unparsable ExpiresAt should be treated as expired, not as valid")
	}
}

// Only the warning about a connection can be accepted (ADR-009), so that is what this holds.
func TestApplyAcceptedRisks_MarksAcceptedWithoutHidingEntries(t *testing.T) {
	prov := core.NewProvenance(core.KindDerived, "test")
	const warning = "no_documented_path"
	entry := func(id, status string) core.ScorecardEntry {
		return core.ScorecardEntry{FindingID: id, Status: status, Provenance: prov}
	}
	connection := func(id, status string) core.ConnectionStatus {
		return core.ConnectionStatus{FindingID: id, From: "a", To: "b", Status: status, Provenance: prov}
	}
	ids := map[string]string{
		"finding.connection.waived": warning, "finding.connection.untouched": warning, "finding.connection.expired": warning,
		"finding.connection.future": warning, "finding.connection.red": "unsatisfied",
	}
	sc := core.Scorecard{VersionNumber: 5, Cost: &core.CostReport{SnapshotID: "s"}, Entries: []core.ScorecardEntry{entry("finding.other", "unsatisfied"), entry("finding.fine", "satisfied")}}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		sc.Entries = append(sc.Entries, entry(id, ids[id]))
		sc.Connections = append(sc.Connections, connection(id, ids[id]))
	}
	past := "2025-01-01T00:00:00Z"
	accept := func(id string, version int, expires *string) core.AcceptedRisk {
		return core.AcceptedRisk{Waiver: mustWaiver(t, id, version, expires), From: "a", To: "b"}
	}
	risks := []core.AcceptedRisk{
		accept("finding.connection.waived", 2, nil),
		accept("finding.connection.expired", 1, &past),
		accept("finding.connection.future", 10, nil), // accepted against a version not reached yet
		accept("finding.connection.red", 1, nil),     // never accepted, whatever the store holds
		accept("finding.other", 1, nil),
		accept("finding.fine", 1, nil),
	}
	before := sc.StatusMap()

	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	got := core.ApplyAcceptedRisks(sc, risks, now)

	if len(got.Entries) != len(sc.Entries) {
		t.Fatalf("ApplyAcceptedRisks changed entry count: got %d, want %d — waived findings must display, not be hidden", len(got.Entries), len(sc.Entries))
	}
	want := maps.Clone(before)
	want["finding.connection.waived"] = "accepted"
	if !maps.Equal(got.StatusMap(), want) {
		t.Errorf("statuses %v, want %v", got.StatusMap(), want)
	}
	if !maps.Equal(sc.StatusMap(), before) {
		t.Error("the scorecard passed in was changed")
	}
	if got.Cost == nil {
		t.Error("the cost was dropped")
	}
	for _, e := range got.Entries {
		if (e.Status == "accepted") != (e.Accepted != nil) {
			t.Errorf("%s: status %s, accepted %+v", e.FindingID, e.Status, e.Accepted)
		}
		if a := e.Accepted; a != nil && (a.AcceptedBy != "alice@example.com" || a.Reason == "" || a.AcceptedAt != "2026-01-01T00:00:00Z" || a.Status != warning) {
			t.Errorf("the acceptance does not say who, why, when and what: %+v", a)
		}
	}

	if err := got.Validate(); err != nil {
		t.Fatalf("scorecard with waivers applied failed schema validation: %v", err)
	}
}
