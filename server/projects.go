package server

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	"preflight/core"
)

// A project is a design with a name that the server keeps: the drawing with its places, the workload with the name, the
// region and the ranges of addresses, and what is typed but not finished. Its id is the id of its session, so tests,
// reports, scenarios and accepted warnings belong to it. A session without a project is one of an agent, or from before
// projects; it stays as it is and is not listed.

// Project is one project with all it holds.
type Project struct {
	ID string `json:"id"`
	// Revision counts the changes. Whoever saves sends the one they read.
	Revision  int    `json:"revision"`
	CreatedAt string `json:"created_at"`
	ChangedAt string `json:"changed_at"`
	// LatestVersion is the newest version a test made, 0 when nothing was tested.
	LatestVersion int `json:"latest_version"`
	// Content is a ProjectContent exactly as it was sent, with every field this server does not know.
	Content json.RawMessage `json:"content"`
	// LeftOut says what of a save was not stored, and why.
	LeftOut []LeftOut `json:"left_out,omitempty"`
}

// ProjectContent is what the server reads of a project's content. It stores the text it was sent, not this.
type ProjectContent struct {
	Workload core.Workload       `json:"workload"`
	Canvas   core.CanvasDocument `json:"canvas"`
	// Layout is where each part stands on the drawing, by id. It is a view and decides nothing.
	Layout map[string]ProjectPlace `json:"layout,omitempty"`
	// View and Draft are the browser's own: which drawing the places are for, and what is typed but not finished.
	View  json.RawMessage `json:"view,omitempty"`
	Draft json.RawMessage `json:"draft,omitempty"`
}

// ProjectPlace is where a part stands on the drawing.
type ProjectPlace struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width,omitempty"`
	Height float64 `json:"height,omitempty"`
	// Placed says that a part of the network was put on the drawing by hand.
	Placed bool `json:"placed,omitempty"`
}

// LeftOut is a part of a design whose link to an app was not stored.
type LeftOut struct {
	NodeID string `json:"node_id"`
	Name   string `json:"name"`
	Why    string `json:"why"`
}

// ProjectSummary is a project in the list.
type ProjectSummary struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Regions   []string `json:"regions"`
	ChangedAt string   `json:"changed_at"`
	// Parts are what is drawn and where, for a small picture. Network says whether its VPCs and subnets are on the drawing.
	Parts   []ProjectPart `json:"parts"`
	Network bool          `json:"network"`
}

type ProjectPart struct {
	Type      core.NodeType `json:"type"`
	ServiceID string        `json:"service_id,omitempty"`
	X         float64       `json:"x"`
	Y         float64       `json:"y"`
	Width     float64       `json:"width,omitempty"`
	Height    float64       `json:"height,omitempty"`
	Placed    bool          `json:"placed,omitempty"`
}

// projectChanged says that somebody else saved a newer revision. now is the project as it is.
type projectChanged struct{ now Project }

func (projectChanged) Error() string {
	return "This project was changed somewhere else since it was read. Nothing was saved."
}

func errNoProject(id string) error {
	return newAPIError(http.StatusNotFound, "project_not_found", "server: there is no project %s", id)
}

func (s *Store) migrateProjects() error {
	if _, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS projects (
	session_id   TEXT PRIMARY KEY REFERENCES sessions(id),
	revision     INTEGER NOT NULL,
	content_json TEXT NOT NULL,
	created_at   TEXT NOT NULL,
	changed_at   TEXT NOT NULL
)`); err != nil {
		return fmt.Errorf("server: migrate projects: %w", err)
	}
	return nil
}

const selectProject = `SELECT p.revision, p.content_json, p.created_at, p.changed_at,
	COALESCE((SELECT MAX(version_number) FROM versions v WHERE v.session_id = p.session_id), 0) FROM projects p WHERE p.session_id = ?`

func readProject(row *sql.Row, id string) (Project, error) {
	p, content := Project{ID: id}, ""
	if err := row.Scan(&p.Revision, &content, &p.CreatedAt, &p.ChangedAt, &p.LatestVersion); errors.Is(err, sql.ErrNoRows) {
		return p, errNoProject(id)
	} else if err != nil {
		return p, fmt.Errorf("server: read project %s: %w", id, err)
	}
	p.Content = json.RawMessage(content)
	return p, nil
}

// GetProject reads one project.
func (s *Store) GetProject(id string) (Project, error) {
	return readProject(s.db.QueryRow(selectProject, id), id)
}

// projectTime has a fixed length, so that times sort as text.
func projectTime() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000Z") }

// CreateProject stores a new project. A caller may choose the id. The same project sent again is the one that is there.
func (s *Store) CreateProject(id string, content json.RawMessage) (Project, error) {
	if id == "" {
		id = rand.Text()
	}
	content, left, err := readContent(content, nil)
	if err != nil {
		return Project{}, err
	}
	if err := s.EnsureSession(id); err != nil {
		return Project{}, err
	}
	at := projectTime()
	res, err := s.db.Exec(`INSERT OR IGNORE INTO projects (session_id, revision, content_json, created_at, changed_at) VALUES (?, 1, ?, ?, ?)`, id, string(content), at, at)
	if err != nil {
		return Project{}, fmt.Errorf("server: create project: %w", err)
	}
	p, err := s.GetProject(id)
	if err != nil {
		return Project{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 && !bytes.Equal(p.Content, content) {
		return Project{}, newAPIError(http.StatusConflict, "project_exists", "server: there is another project with the id %s", id)
	}
	p.LeftOut = left
	return p, nil
}

// SaveProject stores what a project holds now. revision is the one the caller read. When the project has another one by
// now, nothing is stored and the error holds the project as it is, unless it holds the very same already: then an answer
// got lost and the caller sent it again.
func (s *Store) SaveProject(id string, revision int, content json.RawMessage) (Project, error) {
	sent := content
	content, left, err := readContent(sent, nil)
	if errors.As(err, new(invalidProject)) {
		// What was wrong already when it was stored, by a version that knew less, is no reason not to store the rest.
		if had, e := s.GetProject(id); e != nil {
			return Project{}, e
		} else if known, e := problemsOf(had.Content); e == nil {
			content, left, err = readContent(sent, known)
		}
	}
	if err != nil {
		return Project{}, err
	}
	_, err = s.db.Exec(`UPDATE projects SET revision = revision + 1, content_json = ?, changed_at = ? WHERE session_id = ? AND revision = ? AND content_json <> ?`,
		string(content), projectTime(), id, revision, string(content))
	if err != nil {
		return Project{}, fmt.Errorf("server: save project %s: %w", id, err)
	}
	now, err := s.GetProject(id)
	if err != nil {
		return Project{}, err
	}
	if !bytes.Equal(now.Content, content) {
		return Project{}, projectChanged{now}
	}
	now.LeftOut = left
	return now, nil
}

// problemsOf is what is wrong with the details of a stored project.
func problemsOf(stored json.RawMessage) ([]FieldProblem, error) {
	var content ProjectContent
	if err := json.Unmarshal(stored, &content); err != nil {
		return nil, err
	}
	check, err := checkedProject(content.Workload)
	return check.Fields, err
}

// readContent checks what a project is to hold. It gives back the text to store: the same, without spaces between the
// fields, and without a link to an app that looks as if it held a password. The problems that are known already are not
// said again.
func readContent(sent json.RawMessage, known []FieldProblem) (json.RawMessage, []LeftOut, error) {
	var content ProjectContent
	var parts map[string]json.RawMessage
	if err := cmp.Or(json.Unmarshal(sent, &parts), json.Unmarshal(sent, &content)); err != nil {
		return nil, nil, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid project: %s", err)
	}
	if parts["canvas"] == nil || parts["workload"] == nil {
		return nil, nil, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid project: content needs a canvas and a workload")
	}
	if check, err := checkedProject(content.Workload); err != nil {
		return nil, nil, err
	} else if fields := slices.DeleteFunc(check.Fields, func(f FieldProblem) bool { return slices.Contains(known, f) }); len(fields) > 0 {
		return nil, nil, invalidProject{fields}
	}
	var left []LeftOut
	for _, v := range core.ValidateCanvasAppLinks(content.Canvas) {
		if v.Rule != core.AppLinkSecret || slices.ContainsFunc(left, func(l LeftOut) bool { return l.NodeID == v.ResourceID }) {
			continue
		}
		name := v.ResourceID
		for _, n := range content.Canvas.Nodes {
			if n.ID == v.ResourceID && n.Label != "" {
				name = n.Label
			}
		}
		left = append(left, LeftOut{NodeID: v.ResourceID, Name: name, Why: "The link to the app looks as if it holds a password or a token, so the link was not saved: " + v.Message + "."})
	}
	if len(left) > 0 {
		var err error
		if sent, err = withoutAppLinks(sent, left); err != nil {
			return nil, nil, err
		}
	}
	var out bytes.Buffer
	if err := json.Compact(&out, sent); err != nil {
		return nil, nil, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid project: %s", err)
	}
	return out.Bytes(), left, nil
}

// withoutAppLinks takes the links of these parts out of the text and leaves everything else as it was sent.
func withoutAppLinks(sent json.RawMessage, left []LeftOut) (json.RawMessage, error) {
	var content, canvas map[string]json.RawMessage
	var nodes []map[string]json.RawMessage
	if err := json.Unmarshal(sent, &content); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(content["canvas"], &canvas); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(canvas["nodes"], &nodes); err != nil {
		return nil, err
	}
	for _, n := range nodes {
		var id string
		if json.Unmarshal(n["id"], &id) == nil && slices.ContainsFunc(left, func(l LeftOut) bool { return l.NodeID == id }) {
			delete(n, "app_link")
		}
	}
	var err error
	if canvas["nodes"], err = json.Marshal(nodes); err != nil {
		return nil, err
	}
	if content["canvas"], err = json.Marshal(canvas); err != nil {
		return nil, err
	}
	return json.Marshal(content)
}

// ListProjects lists all projects, the one changed last first.
func (s *Store) ListProjects() ([]ProjectSummary, error) {
	rows, err := s.db.Query(`SELECT session_id, content_json, changed_at FROM projects ORDER BY changed_at DESC, session_id`)
	if err != nil {
		return nil, fmt.Errorf("server: list projects: %w", err)
	}
	defer rows.Close()
	out := []ProjectSummary{}
	for rows.Next() {
		var content string
		p := ProjectSummary{Regions: []string{}, Parts: []ProjectPart{}, Network: true}
		if err := rows.Scan(&p.ID, &content, &p.ChangedAt); err != nil {
			return nil, fmt.Errorf("server: list projects: %w", err)
		}
		// One that cannot be read whole is still listed, so that it can be found.
		var holds ProjectContent
		_ = json.Unmarshal([]byte(content), &holds)
		view := struct {
			Network *bool `json:"network"`
		}{&p.Network}
		_ = json.Unmarshal(holds.View, &view) // without a view the network is on the drawing
		p.Name = holds.Workload.Name
		p.Regions = append(p.Regions, holds.Workload.Regions...)
		for _, n := range holds.Canvas.Nodes {
			at := holds.Layout[n.ID]
			p.Parts = append(p.Parts, ProjectPart{Type: n.Type, ServiceID: n.ServiceID, X: at.X, Y: at.Y, Width: at.Width, Height: at.Height, Placed: at.Placed})
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeleteProject takes a project away with everything that belongs to its session.
func (s *Store) DeleteProject(ctx context.Context, id string) error {
	if _, err := s.GetProject(id); err != nil {
		return err
	}
	if s.localActive(id) {
		_ = s.StopLocal(ctx, id) // a runner that does not answer does not keep a project from being deleted
	}
	// Every table that says which session a row is of, so that one added later is not forgotten. Read before the
	// transaction: one that begins by reading cannot wait for its turn to write, it is refused.
	tables, err := textsOf(s.db.QueryContext(ctx, `SELECT m.name FROM sqlite_master m JOIN pragma_table_info(m.name) c ON c.name = 'session_id' WHERE m.type = 'table' ORDER BY m.name`))
	if err != nil {
		return fmt.Errorf("server: delete project %s: %w", id, err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("server: delete project %s: %w", id, err)
	}
	defer func() { _ = tx.Rollback() }() // does nothing after the commit
	for _, table := range tables {
		if _, err := tx.Exec(`DELETE FROM "`+table+`" WHERE session_id = ?`, id); err != nil {
			return fmt.Errorf("server: delete project %s: %w", id, err)
		}
	}
	for _, q := range []string{
		`DELETE FROM settings WHERE instr(key, ':') > 0 AND (substr(key, instr(key, ':') + 1) = ?1 OR substr(key, instr(key, ':') + 1, length(?1) + 1) = ?1 || ':')`, // "kind:session" and "kind:session:run", never a setting of the app
		`DELETE FROM sessions WHERE id = ?1`,
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return fmt.Errorf("server: delete project %s: %w", id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("server: delete project %s: %w", id, err)
	}
	return nil
}

func textsOf(rows *sql.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return nil, err
		}
		out = append(out, text)
	}
	return out, rows.Err()
}

// ---- HTTP --------------------------------------------------------------------------------------------------------

// ProjectRequest is the body of POST /projects and PUT /projects/{id}.
type ProjectRequest struct {
	// ID is for a new project only, and may be left out.
	ID string `json:"id,omitempty"`
	// Revision is for a save only: the one the project was read at.
	Revision int             `json:"revision,omitempty"`
	Content  json.RawMessage `json:"content"`
}

// largestProject is far more than a drawing needs.
const largestProject = 32 << 20

func readProjectRequest(w http.ResponseWriter, r *http.Request) (req ProjectRequest, err error) {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, largestProject)).Decode(&req); err != nil {
		return req, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err)
	}
	return req, nil
}

// projectRefusal is the body of an answer that says why a project was not saved.
type projectRefusal struct {
	errorBody
	// Fields says what is wrong with which field, with invalid_project.
	Fields []FieldProblem `json:"fields,omitempty"`
	// Project is the project as it is now, with project_changed.
	Project *Project `json:"project,omitempty"`
}

func answerProject(w http.ResponseWriter, status int, p Project, err error) {
	var changed projectChanged
	var invalid invalidProject
	switch {
	case errors.As(err, &changed):
		writeJSONStatus(w, http.StatusConflict, projectRefusal{errorBody: errorBody{Code: "project_changed", Message: changed.Error()}, Project: &changed.now})
	case errors.As(err, &invalid):
		writeJSONStatus(w, http.StatusUnprocessableEntity, projectRefusal{errorBody: errorBody{Code: "invalid_project", Message: invalid.Error()}, Fields: invalid.fields})
	case err != nil:
		writeError(w, err)
	default:
		writeJSONStatus(w, status, p)
	}
}

// ListProjectsHandler serves GET /projects.
func ListProjectsHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, err := store.ListProjects()
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, list)
	}
}

// CreateProjectHandler serves POST /projects.
func CreateProjectHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req, err := readProjectRequest(w, r)
		if err != nil {
			writeError(w, err)
			return
		}
		p, err := store.CreateProject(req.ID, req.Content)
		answerProject(w, http.StatusCreated, p, err)
	}
}

// GetProjectHandler serves GET /projects/{id}.
func GetProjectHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := store.GetProject(r.PathValue("id"))
		answerProject(w, http.StatusOK, p, err)
	}
}

// SaveProjectHandler serves PUT /projects/{id}.
func SaveProjectHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req, err := readProjectRequest(w, r)
		if err != nil {
			writeError(w, err)
			return
		}
		p, err := store.SaveProject(r.PathValue("id"), req.Revision, req.Content)
		answerProject(w, http.StatusOK, p, err)
	}
}

// DeleteProjectHandler serves DELETE /projects/{id}.
func DeleteProjectHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if err := store.DeleteProject(r.Context(), r.PathValue("id")); err != nil {
			writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
