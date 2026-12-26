package server

// Export the design as an infrastructure repository (PC-177), P1's side. The repository is built
// from the SAME generated bundle the local lab applies (exporters/repo), then checked in P3 before
// it is handed over: under OpenTofu and Terraform, with a linter, and applied to a fresh local AWS.
// A failed check withholds the repository entirely. A check that could not run at all is reported
// as "not verified" and needs the person's explicit acknowledgement; a part of the design the
// generator could not emit is listed as omitted and needs it too. What the repository would hold
// can be asked for beforehand (planOnly), so that a person knows it before anything runs.
//
// Nothing here holds a credential. Pushing to a git remote is done by the runner with the person's
// own git setup, and the address is refused if it carries a username or password.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"preflight/core"
	"preflight/exporters/repo"
	"preflight/generate"
	"preflight/ingest"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
)

// ExportRequest is the body of POST /sessions/{id}/export/repo.
type ExportRequest struct {
	Canvas  core.CanvasDocument `json:"canvas"`
	Name    string              `json:"name,omitempty"`
	Version int                 `json:"version_number,omitempty"`
	// AcknowledgeOmitted: the person has seen the parts of the design the generator could not emit.
	AcknowledgeOmitted bool `json:"acknowledgeOmitted,omitempty"`
	// PlanOnly asks what the repository would hold and lack. Nothing is checked and nothing is kept.
	PlanOnly bool `json:"planOnly,omitempty"`
}

// ExportStep mirrors exportgate.Step (P1 may not import validate/).
type ExportStep struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Tool       string `json:"tool,omitempty"`
	Status     string `json:"status"` // running | passed | failed | not_verified
	Detail     string `json:"detail,omitempty"`
	Todo       string `json:"todo,omitempty"`
	Output     string `json:"output,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
}

type exportGate struct {
	Done       bool         `json:"done"`
	Steps      []ExportStep `json:"steps"`
	Passed     bool         `json:"passed"`
	Unverified []string     `json:"unverified"`
}

// Export statuses.
const (
	ExportPlanned            = "planned"                          // the answer to planOnly
	ExportNeedsOmittedAck    = "needs_acknowledgement"            // parts of the design are not in the repository
	ExportChecking           = "checking"                         // the gate is running
	ExportFailed             = "failed"                           // a check failed; nothing can be exported
	ExportNeedsUnverifiedAck = "needs_unverified_acknowledgement" // every check that ran passed, but some could not run
	ExportReady              = "ready"
)

// ExportView is what the canvas shows.
type ExportView struct {
	ID     string `json:"id,omitempty"`
	Status string `json:"status"`
	// Included are the parts of the design the repository holds.
	Included []ExportPart           `json:"included"`
	Omitted  []generate.Unsupported `json:"omitted"`
	// OpenValues are the values the person fills in before the code can be used.
	OpenValues []repo.OpenValue `json:"openValues"`
	Steps      []ExportStep     `json:"steps"`
	Unverified []string         `json:"unverified"`
	Checks     []string         `json:"checks"`
	Files      []string         `json:"files"`
}

// ExportPart is one part of the design.
type ExportPart struct {
	NodeID    string `json:"node_id"`
	ServiceID string `json:"service_id"`
}

type exportRecord struct {
	id, gateID string
	session    string
	files      map[string][]byte
	plan       ExportView // what is in the repository and what is not
	ackUnverif bool
	final      *exportGate
}

type exportState struct {
	mu   sync.Mutex
	n    int
	recs map[string]*exportRecord
	ord  []string
}

func (s *Store) exportsState() *exportState {
	s.exportMu.Lock()
	defer s.exportMu.Unlock()
	if s.exportSt == nil {
		s.exportSt = &exportState{recs: map[string]*exportRecord{}}
	}
	return s.exportSt
}

func fileNames(files map[string][]byte) []string {
	out := make([]string, 0, len(files))
	for k := range files {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// zonesShort lists the parts whose subnets are in too few zones, or not one in each. Their code is valid and a local AWS builds
// it, so nothing but this says before the deployment that the provider refuses it.
func zonesShort(doc core.CanvasDocument, b generate.Bundle, reg providers.Registry) ([]generate.Unsupported, error) {
	doc, assumed := asDeployed(doc, reg)
	problems, _, err := designProblems(doc, nil)
	if err != nil {
		return nil, err
	}
	services := map[string]string{}
	for _, n := range doc.Nodes {
		services[n.ID] = n.ServiceID
	}
	var out []generate.Unsupported
	for _, p := range problems {
		if p.Code != core.ProblemTooFewZones || len(p.About) == 0 || b.Addresses[p.About[0]] == "" {
			continue
		}
		id := p.About[0]
		out = append(out, generate.Unsupported{NodeID: id, ServiceID: services[id], Reason: "other subnets. " + p.Title + ". " + p.Why + assumed[id], Incomplete: true})
	}
	return out, nil
}

// asDeployed is the design with what the provider takes for a setting that the code does not state, and a sentence about each,
// by the ID of its part. The design leaves the setting open. A deployment of its code does not.
func asDeployed(doc core.CanvasDocument, reg providers.Registry) (core.CanvasDocument, map[string]string) {
	says := map[string]string{}
	doc.Nodes = slices.Clone(doc.Nodes)
	for i := range doc.Nodes {
		n := &doc.Nodes[i]
		mapping, _ := reg.Lookup(n.ServiceID)
		stated := ingest.CanvasServiceSettings(*n, mapping)
		for _, s := range mapping.ServiceSettings {
			if s.Default == "" || s.TrueWhenListed || stated[s.Key] != "" {
				continue
			}
			settings := map[string]string{s.Key: s.Default}
			for k, v := range stated {
				settings[k] = v
			}
			n.ServiceSettings, stated = settings, settings
			says[n.ID] += " The drawing does not state its " + strings.ReplaceAll(s.Key, "_", " ") + ", and AWS then takes " + s.Default + "."
		}
	}
	return doc, says
}

// StartExport builds the repository and starts checking it.
func (s *Store) StartExport(ctx context.Context, sessionID string, in ExportRequest) (ExportView, error) {
	reg, err := awsprovider.Load()
	if err != nil {
		return ExportView{}, newAPIError(http.StatusInternalServerError, "provider_load_failed", "server: %s", err.Error())
	}
	bundle, err := generate.Generate(in.Canvas, reg)
	if err != nil {
		return ExportView{}, newAPIError(http.StatusUnprocessableEntity, "cannot_generate", "Preflight could not turn this design into code: %s", err.Error())
	}
	short, err := zonesShort(in.Canvas, bundle, reg)
	if err != nil {
		return ExportView{}, newAPIError(http.StatusInternalServerError, "provider_load_failed", "server: %s", err.Error())
	}
	bundle.Incomplete = append(bundle.Incomplete, short...)
	r, err := repo.Build(in.Canvas, bundle, repo.Meta{Name: in.Name, SessionID: sessionID, Version: in.Version})
	switch {
	case errors.Is(err, repo.ErrNothingToExport) && in.PlanOnly:
		r.Omitted = bundle.Unsupported // an answer too: this is why there is nothing to export
	case errors.Is(err, repo.ErrNothingToExport):
		return ExportView{}, newAPIError(http.StatusUnprocessableEntity, "nothing_to_export", "Preflight cannot write any part of this design as code yet, so there is nothing to export.")
	case err != nil:
		return ExportView{}, newAPIError(http.StatusUnprocessableEntity, "cannot_generate", "Preflight could not turn this design into code: %s", err.Error())
	}
	view := ExportView{Status: ExportChecking, Included: []ExportPart{}, Omitted: nonNilUnsupported(r.Omitted), OpenValues: append([]repo.OpenValue{}, r.Open...), Steps: []ExportStep{}, Unverified: []string{}, Checks: nonNil(r.Checks), Files: fileNames(r.Files)}
	labels := map[string]string{}
	for _, n := range in.Canvas.Nodes {
		if _, ok := bundle.Addresses[n.ID]; ok {
			view.Included = append(view.Included, ExportPart{NodeID: n.ID, ServiceID: n.ServiceID})
			labels[n.ID] = n.Label
		}
	}
	sort.Slice(view.Included, func(i, j int) bool { return view.Included[i].NodeID < view.Included[j].NodeID })
	if in.PlanOnly {
		view.Status = ExportPlanned
		return view, nil
	}
	if len(r.Omitted) > 0 && !in.AcknowledgeOmitted {
		view.Status = ExportNeedsOmittedAck
		return view, nil
	}
	settings, _ := s.GetFlociSettings()
	external := ""
	if settings.Mode == FlociExternal {
		external = settings.Endpoint
	}
	text := make(map[string]string, len(r.Files))
	for k, v := range r.Files {
		text[k] = string(v)
	}
	resp, err := s.runnerReq(ctx, http.MethodPost, "/v1/local/export/gates", map[string]any{"files": text, "addresses": bundle.Addresses, "labels": labels, "externalEndpoint": external})
	if err != nil {
		return ExportView{}, err
	}
	defer resp.Body.Close()
	var out struct {
		GateID string `json:"gateId"`
		Error  string `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != http.StatusAccepted || out.GateID == "" {
		if out.Error == "" {
			out.Error = "Preflight could not start to check the code."
		}
		return ExportView{}, newAPIError(http.StatusUnprocessableEntity, "export_check_not_started", "%s", out.Error)
	}
	st := s.exportsState()
	st.mu.Lock()
	st.n++
	id := "ex" + strconv.Itoa(st.n)
	st.recs[id] = &exportRecord{id: id, gateID: out.GateID, session: sessionID, files: r.Files, plan: view}
	st.ord = append(st.ord, id)
	for len(st.ord) > 8 {
		delete(st.recs, st.ord[0])
		st.ord = st.ord[1:]
	}
	st.mu.Unlock()
	view.ID = id
	return view, nil
}

func nonNil(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func nonNilUnsupported(in []generate.Unsupported) []generate.Unsupported {
	if in == nil {
		return []generate.Unsupported{}
	}
	return in
}

func (s *Store) exportRec(sessionID, id string) (*exportRecord, error) {
	st := s.exportsState()
	st.mu.Lock()
	defer st.mu.Unlock()
	rec := st.recs[id]
	if rec == nil || rec.session != sessionID {
		return nil, newAPIError(http.StatusNotFound, "export_not_found", "This export is no longer there. Export the design again.")
	}
	return rec, nil
}

func (rec *exportRecord) status() string {
	g := rec.final
	switch {
	case g == nil || !g.Done:
		return ExportChecking
	case !g.Passed:
		return ExportFailed
	case len(g.Unverified) > 0 && !rec.ackUnverif:
		return ExportNeedsUnverifiedAck
	}
	return ExportReady
}

// GetExport returns an export as it stands, asking the runner while it is still being checked.
func (s *Store) GetExport(ctx context.Context, sessionID, id string) (ExportView, error) {
	rec, err := s.exportRec(sessionID, id)
	if err != nil {
		return ExportView{}, err
	}
	st := s.exportsState()
	st.mu.Lock()
	final := rec.final
	st.mu.Unlock()
	var g exportGate
	if final != nil {
		g = *final
	} else {
		resp, err := s.runnerReq(ctx, http.MethodGet, "/v1/local/export/gates/"+rec.gateID, nil)
		if err != nil {
			return ExportView{}, err
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound { // the runner keeps its checks in memory
			g = exportGate{Done: true, Steps: []ExportStep{{ID: "interrupted", Label: "The check of the code", Status: "failed",
				Detail: "Preflight no longer has the result of this check. That happens when it is started again while a check runs.", Todo: "Check the code again."}}}
		} else if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&g) != nil {
			return ExportView{}, newAPIError(http.StatusBadGateway, "runner_error", "Preflight could not read how the check of the code is going.")
		}
		if g.Done {
			st.mu.Lock()
			rec.final = &g
			st.mu.Unlock()
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	v := rec.plan
	v.ID, v.Status, v.Steps, v.Unverified = id, rec.status(), g.Steps, g.Unverified
	if v.Steps == nil {
		v.Steps = []ExportStep{}
	}
	if v.Unverified == nil {
		v.Unverified = []string{}
	}
	if rec.status() == ExportFailed {
		v.Files = []string{} // nothing is handed over
	}
	return v, nil
}

// AcknowledgeExport records that the person has seen which checks could not run.
func (s *Store) AcknowledgeExport(sessionID, id string) error {
	rec, err := s.exportRec(sessionID, id)
	if err != nil {
		return err
	}
	st := s.exportsState()
	st.mu.Lock()
	defer st.mu.Unlock()
	if rec.final == nil || !rec.final.Done {
		return newAPIError(http.StatusConflict, "export_not_checked", "The code is still being checked.")
	}
	if !rec.final.Passed {
		return newAPIError(http.StatusConflict, "export_failed", "A check failed, so this export cannot be handed over.")
	}
	rec.ackUnverif = true
	return nil
}

// exportFiles returns the files of an export that may be handed over, or why not.
func (s *Store) exportFiles(sessionID, id string) (map[string][]byte, error) {
	rec, err := s.exportRec(sessionID, id)
	if err != nil {
		return nil, err
	}
	st := s.exportsState()
	st.mu.Lock()
	defer st.mu.Unlock()
	switch rec.status() {
	case ExportReady:
		return rec.files, nil
	case ExportFailed:
		return nil, newAPIError(http.StatusConflict, "export_failed", "A check failed, so nothing is exported.")
	case ExportNeedsUnverifiedAck:
		return nil, newAPIError(http.StatusConflict, "export_unverified", "Some checks could not run. Say that you want to export without them.")
	}
	return nil, newAPIError(http.StatusConflict, "export_not_checked", "The code is still being checked.")
}

// ExportZip returns the repository as a zip: sorted, with fixed timestamps, so the same design
// gives the same bytes.
func (s *Store) ExportZip(sessionID, id string) ([]byte, error) {
	files, err := s.exportFiles(sessionID, id)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range fileNames(files) {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)}
		h.SetMode(0o644)
		w, err := zw.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(files[name]); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// PushExportRepo commits the export to a new branch of a repository the person names.
func (s *Store) PushExportRepo(ctx context.Context, sessionID, id, repoAddr, branch string) error {
	files, err := s.exportFiles(sessionID, id)
	if err != nil {
		return err
	}
	text := make(map[string]string, len(files))
	for k, v := range files {
		text[k] = string(v)
	}
	resp, err := s.runnerReqFor(ctx, runnerLong, http.MethodPost, "/v1/local/export/push", map[string]any{"files": text, "repo": repoAddr, "branch": branch, "message": fmt.Sprintf("Infrastructure exported from Preflight (%s)", id)})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		if e.Error == "" {
			e.Error = "The push failed."
		}
		return newAPIError(http.StatusUnprocessableEntity, "push_failed", "%s", e.Error)
	}
	return nil
}

// ---- handlers ---------------------------------------------------------------------------

// StartExportHandler serves POST /sessions/{id}/export/repo.
func StartExportHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in ExportRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&in); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err.Error()))
			return
		}
		v, err := store.StartExport(r.Context(), r.PathValue("id"), in)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, v)
	}
}

// GetExportHandler serves GET /sessions/{id}/export/repo/{exportId}.
func GetExportHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := store.GetExport(r.Context(), r.PathValue("id"), r.PathValue("exportId"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, v)
	}
}

// AcknowledgeExportHandler serves POST /sessions/{id}/export/repo/{exportId}/acknowledge.
func AcknowledgeExportHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := store.AcknowledgeExport(r.PathValue("id"), r.PathValue("exportId")); err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]bool{"acknowledged": true})
	}
}

// DownloadExportHandler serves GET /sessions/{id}/export/repo/{exportId}/download.zip.
func DownloadExportHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, err := store.ExportZip(r.PathValue("id"), r.PathValue("exportId"))
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="infrastructure.zip"`)
		_, _ = w.Write(b)
	}
}

// PushExportHandler serves POST /sessions/{id}/export/repo/{exportId}/push.
func PushExportHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Repo   string `json:"repo"`
			Branch string `json:"branch"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err.Error()))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Minute)
		defer cancel()
		if err := store.PushExportRepo(ctx, r.PathValue("id"), r.PathValue("exportId"), in.Repo, in.Branch); err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]bool{"pushed": true})
	}
}
