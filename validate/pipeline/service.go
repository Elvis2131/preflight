package pipeline

// The local-run service (PC-173): the HTTP surface P1 uses to run the local lab, in P3. P1 never
// drives Docker, OpenTofu or Floci itself (ADR-007 section 6); it asks this service, and reads
// back one ordered stream of events.
//
// One session is one design being kept running locally: its own locallab.Manager (debounce, build
// from empty, keep the last good environment, cancel), the apps stage, and an event log that can
// be replayed from any sequence number, so a reload or a slow reader loses nothing.
//
//	PUT  /v1/local/sessions/{id}/design   submit the wanted design (debounced rebuild)
//	POST /v1/local/sessions/{id}/cancel   stop the running build, keep the last good environment
//	POST /v1/local/sessions/{id}/stop     tear the environment down and forget the session
//	GET  /v1/local/sessions/{id}/events   events after ?after=N, waiting up to ?waitMs for news
//	GET  /v1/local/sessions/{id}/traffic  what is seen of the environment, frames after ?after=N, waiting like events
//	GET  /v1/local/sessions/{id}/state    whether an environment exists, and its outputs
//	POST /v1/local/needs                  what a build needs from this computer and does not find
//
// The service listens on loopback only. Like the Floci connection test, a request must be JSON
// with a custom header; a browser cannot send either cross-origin without a preflight this
// server never approves, so a web page cannot drive it.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"preflight/core"
	"preflight/generate"
	awsprovider "preflight/providers/aws"
	"preflight/validate/appbuild"
	"preflight/validate/apprun"
	"preflight/validate/exportgate"
	"preflight/validate/loadtest"
	"preflight/validate/locallab"
	"preflight/validate/traffic"
)

// maxLogEvents bounds one session's replayable log.
const maxLogEvents = 5000

// SubmitRequest is the body of PUT .../design.
type SubmitRequest struct {
	Canvas core.CanvasDocument `json:"canvas"`
	Region string              `json:"region,omitempty"`
	// ExternalEndpoint is the Floci server the user named (PC-181); empty means Preflight starts
	// its own.
	ExternalEndpoint string `json:"externalEndpoint,omitempty"`
}

// EventsResponse is the body of GET .../events.
type EventsResponse struct {
	Events []locallab.Event `json:"events"`
	// Next is the sequence number to pass as ?after= next time.
	Next int `json:"next"`
	// Gone is set when the session no longer exists (it was stopped).
	Gone bool `json:"gone,omitempty"`
}

// StateResponse is the body of GET .../state.
type StateResponse struct {
	HasEnvironment bool                       `json:"hasEnvironment"`
	Endpoint       string                     `json:"endpoint,omitempty"`
	Outputs        map[string]json.RawMessage `json:"outputs,omitempty"`
}

// Service runs local environments for many sessions.
type Service struct {
	// ExportOptions is the base configuration of export checks (PC-177); the zero value is production.
	ExportOptions exportgate.Options
	// AllowFileRemotes lets an export be pushed to a local repository path. Off in the product.
	AllowFileRemotes bool
	exports          exportgate.Registry

	Debounce time.Duration // default locallab.DefaultDebounce
	LastWord time.Duration // how long Close waits for who follows an environment to hear that it is gone; default 2 s
	// Replaceable for tests; nil means the real ones.
	NewLab      func(runID string, emit func(locallab.Event)) *locallab.Lab
	BuildRunner appbuild.Runner
	RunRunner   apprun.Runner
	NeedsRunner locallab.Runner
	Getenv      func(string) string

	mu       sync.Mutex
	sessions map[string]*session
	leaving  map[string]chan struct{} // sessions that were stopped, until what they had is gone
	untold   map[string]chan struct{} // sessions that Close ends, until who follows them has heard so
	closed   bool                     // Close was called: nothing new is started
}

type session struct {
	id  string
	mgr *locallab.Manager
	log *eventLog
	// before is closed when the session of this id before this one is gone; nil without one.
	before <-chan struct{}

	mu sync.Mutex
	// faultMu allows one fault test at a time (the proxy is shared).
	faultMu sync.Mutex
	loads   *loadtest.Registry
	// live is the newest finished environment's description, for journeys (PC-172).
	live *LiveEnv
	// news is closed when live changes, and when the session ends (tell).
	news chan struct{}
}

// setLive takes over a finished environment. Whoever waits for traffic of the one before is woken.
func (ss *session) setLive(l *LiveEnv) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	ss.live = l
	ss.tell()
}

// tell wakes whoever waits for traffic. ss.mu is held.
func (ss *session) tell() {
	close(ss.news)
	ss.news = make(chan struct{})
}

// eventLog is an append-only, replayable event list with a wake-up for waiting readers.
type eventLog struct {
	mu     sync.Mutex
	events []locallab.Event
	notify chan struct{}
	closed bool
	read   bool // somebody follows it, or did
}

func newEventLog() *eventLog { return &eventLog{notify: make(chan struct{})} }

func (l *eventLog) add(e locallab.Event) {
	l.mu.Lock()
	l.events = append(l.events, e)
	if len(l.events) > maxLogEvents {
		l.events = l.events[len(l.events)-maxLogEvents:]
	}
	close(l.notify)
	l.notify = make(chan struct{})
	l.mu.Unlock()
}

func (l *eventLog) close() {
	l.mu.Lock()
	l.closed = true
	close(l.notify)
	l.notify = make(chan struct{})
	l.mu.Unlock()
}

func (l *eventLog) wasRead() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.read
}

// after returns events with Seq > after and the channel to wait on for more.
func (l *eventLog) after(after int) ([]locallab.Event, <-chan struct{}, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.read = true
	var out []locallab.Event
	for _, e := range l.events {
		if e.Seq > after {
			out = append(out, e)
		}
	}
	return out, l.notify, l.closed
}

var sessionIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,100}$`)

func (s *Service) session(id string, create bool) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions == nil {
		s.sessions = map[string]*session{}
	}
	if ss, ok := s.sessions[id]; ok || !create || s.closed {
		return ss
	}
	log := newEventLog()
	mgr := locallab.NewManager("local-"+id, log.add)
	if s.Debounce > 0 {
		mgr.Debounce = s.Debounce
	}
	if s.NewLab != nil {
		mgr.NewLab = s.NewLab
	}
	ss := &session{id: id, mgr: mgr, log: log, news: make(chan struct{})}
	if gone, ok := s.leaving[id]; ok {
		ss.before, mgr.After = gone, gone
	}
	s.sessions[id] = ss
	return ss
}

// Submit validates and records the wanted design for a session; the manager rebuilds after the
// debounce. It returns an error for a design that cannot be built at all, before anything starts.
func (s *Service) Submit(id string, req SubmitRequest) error {
	if !sessionIDRe.MatchString(id) {
		return errors.New("the session id is not usable")
	}
	if v := core.ValidateCanvasAppLinks(req.Canvas); len(v) > 0 {
		return fmt.Errorf("invalid app link: %s", v[0].String())
	}
	if req.ExternalEndpoint != "" {
		if _, err := awsprovider.NormalizeFlociEndpoint(req.ExternalEndpoint); err != nil {
			return err
		}
	}
	registry, err := awsprovider.Load()
	if err != nil {
		return err
	}
	bundle, err := generate.Generate(req.Canvas, registry)
	if err != nil {
		return fmt.Errorf("the design cannot be generated: %w", err)
	}
	if len(bundle.Addresses) == 0 {
		return errors.New("the design has nothing the local environment can build yet")
	}
	region := req.Region
	if region == "" {
		region = "us-east-1"
	}
	ss := s.session(id, true)
	if ss == nil {
		return errors.New("Preflight is being stopped")
	}
	ss.mgr.SetExternalEndpoint(req.ExternalEndpoint)
	ss.mgr.Submit(locallab.Design{
		Bundle:         bundle,
		FunctionImages: functionImages(req.Canvas, bundle),
		Stage: &AppsStage{Doc: req.Canvas, Bundle: bundle, Region: region,
			BuildRunner: s.BuildRunner, RunRunner: s.RunRunner, Getenv: s.Getenv,
			OnLive: ss.setLive},
	})
	return nil
}

// Cancel stops the running build of a session, keeping its last good environment.
func (s *Service) Cancel(ctx context.Context, id string) error {
	ss := s.session(id, false)
	if ss == nil {
		return nil
	}
	return ss.mgr.Cancel(ctx)
}

// Stop tears a session's environment down and forgets it.
func (s *Service) Stop(ctx context.Context, id string) error {
	s.mu.Lock()
	ss := s.sessions[id]
	if ss == nil {
		s.mu.Unlock()
		return nil
	}
	delete(s.sessions, id)
	gone := make(chan struct{})
	if s.leaving == nil {
		s.leaving = map[string]chan struct{}{}
	}
	s.leaving[id] = gone
	s.mu.Unlock()
	defer s.left(ss, gone)
	ss.mu.Lock()
	ss.tell() // the session is not to be found any more
	if ss.loads != nil {
		ss.loads.CancelAll() // a load test must not outlive the containers it hits
	}
	ss.mu.Unlock()
	err := ss.mgr.Close(ctx)
	ss.log.close()
	return err
}

// left says that what ss had is gone, once that is also true of the session before it.
func (s *Service) left(ss *session, gone chan struct{}) {
	say := func() {
		s.mu.Lock()
		if s.leaving[ss.id] == gone {
			delete(s.leaving, ss.id)
		}
		s.mu.Unlock()
		close(gone)
	}
	if ss.before == nil {
		say()
		return
	}
	go func() {
		<-ss.before
		say()
	}()
}

// Close stops every session and the check of an export, all at the same time, and takes no new ones. It waits for them until ctx ends,
// and then a little for who follows them: the process ends after this, and a question that comes later gets no answer at all.
func (s *Service) Close(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	s.untold = map[string]chan struct{}{}
	ids := make([]string, 0, len(s.sessions))
	for id, ss := range s.sessions {
		ids = append(ids, id)
		if ss.log.wasRead() {
			s.untold[id] = make(chan struct{})
		}
	}
	untold := slices.Collect(maps.Values(s.untold))
	leaving := slices.Collect(maps.Values(s.leaving))
	s.mu.Unlock()
	errs := make([]error, len(ids)+2)
	var wg sync.WaitGroup
	wg.Go(func() { errs[len(ids)] = s.exports.Close(ctx) })
	wg.Go(func() {
		for _, gone := range leaving {
			select {
			case <-gone:
			case <-ctx.Done():
				errs[len(ids)+1] = ctx.Err()
			}
		}
	})
	for i, id := range ids {
		wg.Go(func() { errs[i] = s.Stop(ctx, id) })
	}
	wg.Wait()
	lctx, cancel := context.WithTimeout(ctx, cmp.Or(s.LastWord, 2*time.Second))
	defer cancel()
	for _, heard := range untold {
		select {
		case <-heard:
		case <-lctx.Done():
		}
	}
	return errors.Join(errs...)
}

// told notes that who follows a session gets to hear that it is gone.
func (s *Service) told(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.untold[id]; ok {
		delete(s.untold, id)
		close(c)
	}
}

// Events returns the session's events after `after`, waiting up to `wait` for the first new one.
func (s *Service) Events(ctx context.Context, id string, after int, wait time.Duration) EventsResponse {
	ss := s.session(id, false)
	if ss == nil {
		s.told(id)
		return EventsResponse{Events: []locallab.Event{}, Next: after, Gone: true}
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		evs, notify, closed := ss.log.after(after)
		if len(evs) > 0 || closed || wait <= 0 {
			next := after
			if len(evs) > 0 {
				next = evs[len(evs)-1].Seq
			}
			if evs == nil {
				evs = []locallab.Event{}
			}
			gone := closed && len(evs) == 0
			if gone {
				s.told(id)
			}
			return EventsResponse{Events: evs, Next: next, Gone: gone}
		}
		select {
		case <-notify:
		case <-timer.C:
			return EventsResponse{Events: []locallab.Event{}, Next: after}
		case <-ctx.Done():
			return EventsResponse{Events: []locallab.Event{}, Next: after}
		}
	}
}

// Traffic returns what was seen of the session's environment after frame `after`, waiting up to `wait` for the first news. While there is
// no environment it waits for one, and says so when none came. When a new environment takes the place of the one before, the answer
// begins anew with its first frame.
func (s *Service) Traffic(ctx context.Context, id string, after int64, wait time.Duration) traffic.Feed {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		ss := s.session(id, false)
		if ss == nil {
			return traffic.Feed{Frames: []traffic.Frame{}, Next: after, Gone: true}
		}
		ss.mu.Lock()
		live, news := ss.live, ss.news
		ss.mu.Unlock()
		if live != nil && live.Traffic != nil {
			feed := feedUntil(ctx, news, live.Traffic, after)
			if len(feed.Frames) > 0 {
				return feed
			}
			if !feed.Gone { // nothing new, or another environment
				select {
				case <-news:
					if ctx.Err() == nil {
						continue
					}
				default:
				}
				return feed
			}
		}
		notReady := traffic.Feed{Frames: []traffic.Frame{{At: time.Now(), Reset: true}}}
		if after != 0 {
			return notReady // it followed an environment that is not there any more, and hears so at once
		}
		select {
		case <-news:
		case <-ctx.Done():
			notReady.Frames[0].At = time.Now()
			return notReady
		}
	}
}

// feedUntil asks a watch for news until ctx ends or stop is closed.
func feedUntil(ctx context.Context, stop <-chan struct{}, w *traffic.Watch, after int64) traffic.Feed {
	end, _ := ctx.Deadline()
	wait := time.Until(end)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	return w.Feed(ctx, after, wait)
}

// State reports whether the session has an environment and its outputs.
func (s *Service) State(id string) StateResponse {
	ss := s.session(id, false)
	if ss == nil {
		return StateResponse{}
	}
	res := ss.mgr.Current()
	if res == nil {
		return StateResponse{}
	}
	return StateResponse{HasEnvironment: true, Endpoint: res.Endpoint, Outputs: res.Outputs}
}

// ---- HTTP ------------------------------------------------------------------------

// Handler returns the service's routes, to be mounted on the runner's loopback listener.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	guard := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get(locallab.RunnerHeader) != "1" {
				http.Error(w, "missing "+locallab.RunnerHeader, http.StatusForbidden)
				return
			}
			if r.Method != http.MethodGet && r.Header.Get("Content-Type") != "application/json" {
				http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
				return
			}
			if id := r.PathValue("id"); id != "" && !sessionIDRe.MatchString(id) {
				http.Error(w, "bad session id", http.StatusBadRequest)
				return
			}
			h(w, r)
		}
	}
	writeJSON := func(w http.ResponseWriter, code int, v any) {
		b, err := json.Marshal(v)
		if err != nil { // never a success status with an empty body
			http.Error(w, "the result could not be sent: "+err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write(append(b, '\n'))
	}
	mux.HandleFunc("POST /v1/local/needs", guard(func(w http.ResponseWriter, r *http.Request) {
		var req locallab.NeedsRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, locallab.CheckNeeds(r.Context(), s.NeedsRunner, nil, "", req))
	}))
	mux.HandleFunc("PUT /v1/local/sessions/{id}/design", guard(func(w http.ResponseWriter, r *http.Request) {
		var req SubmitRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&req); err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		if err := s.Submit(r.PathValue("id"), req); err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]bool{"accepted": true})
	}))
	mux.HandleFunc("POST /v1/local/sessions/{id}/cancel", guard(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Minute) // also when nobody waits for the answer any more
		defer cancel()
		if err := s.Cancel(ctx, r.PathValue("id")); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "the cancel did not finish cleanly"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"cancelled": true})
	}))
	mux.HandleFunc("POST /v1/local/sessions/{id}/stop", guard(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Minute) // also when nobody waits for the answer any more
		defer cancel()
		if err := s.Stop(ctx, r.PathValue("id")); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "teardown did not finish cleanly"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"stopped": true})
	}))
	mux.HandleFunc("GET /v1/local/sessions/{id}/events", guard(func(w http.ResponseWriter, r *http.Request) {
		after, _ := strconv.Atoi(r.URL.Query().Get("after"))
		waitMs, _ := strconv.Atoi(r.URL.Query().Get("waitMs"))
		if waitMs > 30000 {
			waitMs = 30000
		}
		writeJSON(w, http.StatusOK, s.Events(r.Context(), r.PathValue("id"), after, time.Duration(waitMs)*time.Millisecond))
	}))
	mux.HandleFunc("GET /v1/local/sessions/{id}/traffic", guard(func(w http.ResponseWriter, r *http.Request) {
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		waitMs, _ := strconv.Atoi(r.URL.Query().Get("waitMs"))
		waitMs = min(max(waitMs, 0), 30000)
		writeJSON(w, http.StatusOK, s.Traffic(r.Context(), r.PathValue("id"), after, time.Duration(waitMs)*time.Millisecond))
	}))
	mux.HandleFunc("GET /v1/local/sessions/{id}/state", guard(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.State(r.PathValue("id")))
	}))
	mux.HandleFunc("POST /v1/local/sessions/{id}/journeys", guard(func(w http.ResponseWriter, r *http.Request) {
		var req JourneysRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		resp, err := s.RunJourneys(ctx, r.PathValue("id"), req)
		if err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, resp)
	}))
	mux.HandleFunc("POST /v1/local/sessions/{id}/faults", guard(func(w http.ResponseWriter, r *http.Request) {
		var req FaultRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Minute)
		defer cancel()
		res, err := s.RunFault(ctx, r.PathValue("id"), req)
		if err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))
	mux.HandleFunc("POST /v1/local/sessions/{id}/loadtests", guard(func(w http.ResponseWriter, r *http.Request) {
		var req LoadRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		runID, err := s.StartLoad(r.Context(), r.PathValue("id"), req)
		if err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"runId": runID})
	}))
	mux.HandleFunc("GET /v1/local/sessions/{id}/loadtests/{runId}", guard(func(w http.ResponseWriter, r *http.Request) {
		res, err := s.LoadState(r.PathValue("id"), r.PathValue("runId"))
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))
	mux.HandleFunc("POST /v1/local/sessions/{id}/loadtests/{runId}/cancel", guard(func(w http.ResponseWriter, r *http.Request) {
		if err := s.CancelLoad(r.PathValue("id"), r.PathValue("runId")); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"cancelled": true})
	}))
	mux.HandleFunc("POST /v1/local/export/gates", guard(func(w http.ResponseWriter, r *http.Request) {
		var req ExportGateRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&req); err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		id, err := s.StartExportGate(r.Context(), req)
		if err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"gateId": id})
	}))
	mux.HandleFunc("GET /v1/local/export/gates/{gid}", guard(func(w http.ResponseWriter, r *http.Request) {
		res, err := s.ExportGateState(r.PathValue("gid"))
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))
	mux.HandleFunc("POST /v1/local/export/push", guard(func(w http.ResponseWriter, r *http.Request) {
		var req ExportPushRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&req); err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		if err := s.PushExport(ctx, req); err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"pushed": true})
	}))
	mux.HandleFunc("POST /v1/local/k6/check", guard(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Image string `json:"image"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 7*time.Minute)
		defer cancel()
		writeJSON(w, http.StatusOK, s.CheckK6Image(ctx, req.Image))
	}))
	mux.HandleFunc("POST /v1/local/code/snippets", guard(func(w http.ResponseWriter, r *http.Request) {
		var req SnippetRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&req); err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		writeJSON(w, http.StatusOK, s.Snippets(ctx, req))
	}))
	return mux
}
