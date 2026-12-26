// PC-108: GET /templates and GET /templates/{id} expose the reference-architecture
// template library (golden/templates) to the workspace. These are pure reads of
// checked-in DATA: loading a template into the canvas and assessing it goes through the
// ordinary POST /sessions/{id}/canvas path — there is deliberately no "assess template"
// endpoint, so no template-specific code path can exist.
package server

import (
	"fmt"
	"net/http"
	"slices"
	"sync"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/ingest"
)

// TemplateEntry is one entry of the template list: the template, and how much of it Preflight can check as it ships.
type TemplateEntry struct {
	templates.Meta
	// Status is what testing the design says.
	Status core.DesignStatus `json:"status"`
	// Label and Note are there when only a part of the design can be checked: a few words for a list, and a sentence.
	Label string `json:"label,omitempty"`
	Note  string `json:"note,omitempty"`
}

// templateEntries tests every template once. They are part of the program, so the answer does not change while it runs.
var templateEntries = sync.OnceValues(func() ([]TemplateEntry, error) {
	registry, err := loadMergedRegistry()
	if err != nil {
		return nil, err
	}
	cat, err := serviceCatalogue()
	if err != nil {
		return nil, err
	}
	list, err := templates.List()
	if err != nil {
		return nil, err
	}
	out := make([]TemplateEntry, 0, len(list))
	for _, meta := range list {
		t, err := templates.Load(meta.ID)
		if err != nil {
			return nil, err
		}
		res, err := ingest.IngestCanvas(t.Canvas, registry, 1)
		if err != nil {
			return nil, err
		}
		if res.IR == nil {
			return nil, fmt.Errorf("server: template %q is too small to test", meta.ID)
		}
		out = append(out, templateEntry(meta, core.CheckDesign(res.IR, cat, t.Workload)))
	}
	return out, nil
})

func templateEntry(meta templates.Meta, check core.DesignCheck) TemplateEntry {
	e := TemplateEntry{Meta: meta, Status: check.Status}
	if check.Status != core.DesignNotAllChecked {
		return e
	}
	e.Label = "partly checkable"
	e.Note = "Preflight cannot check everything in this design yet."
	if all := len(check.Connections); check.Counts.Works < all {
		e.Note = fmt.Sprintf("Preflight cannot fully check %d of the %d connections in this design yet. Testing the design says why for each one.", all-check.Counts.Works, all)
	}
	return e
}

// ListTemplatesHandler serves GET /templates.
func ListTemplatesHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, err := templateEntries()
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, list)
	}
}

// GetTemplateHandler serves GET /templates/{id}: the template's canvas document,
// workload, and UI-only layout.
func GetTemplateHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		list, err := templateEntries()
		if err != nil {
			writeError(w, err)
			return
		}
		at := slices.IndexFunc(list, func(e TemplateEntry) bool { return e.ID == id })
		if at < 0 {
			writeError(w, newAPIError(http.StatusNotFound, "template_not_found", "server: no template %q", id))
			return
		}
		t, err := templates.Load(id)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, struct {
			Meta TemplateEntry `json:"meta"` // in place of the template's own
			templates.Template
		}{list[at], t})
	}
}
