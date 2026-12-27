package server

// Code that comes with Preflight for the parts of a template. A folder of samples/ that has a preflight.json says which
// code is for which part, and GET /samples answers with links that are ready to be put on those parts. A press on "Use
// the sample code" is then the same as linking each folder by hand: nothing here builds or runs anything.
//
// The answer says where the folder is on this computer, so only the workspace's own pages may ask for it (WithCORS).

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"preflight/core"
	"preflight/generate"
)

const (
	sampleFile     = "preflight.json"
	maxSampleBytes = 64 << 10
	maxSamples     = 50
	maxSampleParts = 100
	maxSampleTests = 50
	maxSampleText  = 200 // characters of a name or an id
)

// SampleApp is the code for the parts of one template.
type SampleApp struct {
	ID       string       `json:"id"` // the name of its folder
	Name     string       `json:"name"`
	Template string       `json:"template"`
	Parts    []SamplePart `json:"parts"`
	// Tests are for the server alone: they are offered path by path (GET /sessions/{id}/journeys/live).
	Tests []SampleTest `json:"-"`
}

// SampleTest is what to send into one declared journey of the template, so that the code of the sample has something to do.
type SampleTest struct {
	Path string   `json:"path"`           // the id of the journey
	Note string   `json:"note,omitempty"` // what has to be there before, in one sentence
	Send LiveSend `json:"send"`
}

// SamplePart is the code for one part. A part of a design is this one when both ids are the same.
type SamplePart struct {
	NodeID    string             `json:"node_id"`
	ServiceID string             `json:"service_id"`
	AppLink   core.CanvasAppLink `json:"app_link"`
}

// sampleManifest is what preflight.json holds. Paths are relative to its folder.
type sampleManifest struct {
	Name     string `json:"name"`
	Template string `json:"template"`
	Parts    []struct {
		NodeID     string            `json:"node_id"`
		ServiceID  string            `json:"service_id"`
		Dockerfile string            `json:"dockerfile"`
		Context    string            `json:"context"`
		EnvMap     map[string]string `json:"env_map"`
	} `json:"parts"`
	Tests []SampleTest `json:"tests"`
}

// ReadSamples reads every sample with a preflight.json in dir, in the order of their folders. One that is not right is
// left out as a whole, with the reason. No such folder means no samples.
func ReadSamples(dir string) ([]SampleApp, error) {
	samples := []SampleApp{}
	at, err := filepath.Abs(dir)
	if err != nil {
		return samples, err
	}
	root, err := os.OpenRoot(at) // a link in it cannot lead out of it
	if errors.Is(err, fs.ErrNotExist) {
		return samples, nil
	}
	if err != nil {
		return samples, err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return samples, err
	}
	var refused []error
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		s, err := readSample(root, at, e.Name())
		switch {
		case errors.Is(err, fs.ErrNotExist): // a folder of code that belongs to no template
		case err != nil:
			refused = append(refused, fmt.Errorf("%s: %w", filepath.Join(e.Name(), sampleFile), err))
		case len(samples) == maxSamples:
			return samples, errors.Join(append(refused, fmt.Errorf("only the first %d are read", maxSamples))...)
		default:
			samples = append(samples, s)
		}
	}
	return samples, errors.Join(refused...)
}

func readSample(root *os.Root, at, id string) (SampleApp, error) {
	none := SampleApp{}
	dir, err := root.OpenRoot(id)
	if err != nil {
		return none, err
	}
	defer dir.Close()
	if info, err := dir.Stat(sampleFile); err != nil {
		return none, err
	} else if !info.Mode().IsRegular() || info.Size() > maxSampleBytes {
		return none, fmt.Errorf("it is no file of at most %d KB", maxSampleBytes>>10)
	}
	f, err := dir.Open(sampleFile)
	if err != nil {
		return none, err
	}
	defer f.Close()
	var m sampleManifest
	dec := json.NewDecoder(io.LimitReader(f, maxSampleBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return none, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return none, errors.New("there is something after the end of the JSON")
	}
	if !sampleText(m.Name) || !sampleText(m.Template) {
		return none, errors.New("name and template must be there, in one short line each")
	}
	if len(m.Parts) == 0 || len(m.Parts) > maxSampleParts {
		return none, fmt.Errorf("it must have 1 to %d parts", maxSampleParts)
	}
	out := SampleApp{ID: id, Name: m.Name, Template: m.Template}
	source := core.CanvasAppSource{Kind: "local", Path: filepath.Join(at, id)}
	seen := map[string]bool{}
	for i, p := range m.Parts {
		if !sampleText(p.NodeID) || !sampleText(p.ServiceID) {
			return none, fmt.Errorf("part %d: node_id and service_id must be there, in one short line each", i+1)
		}
		if seen[p.NodeID] {
			return none, fmt.Errorf("part %d: %s is there twice", i+1, p.NodeID)
		}
		seen[p.NodeID] = true
		link := core.CanvasAppLink{Source: source, Dockerfile: p.Dockerfile, Context: p.Context, EnvMap: p.EnvMap}
		// The rules every link of a design is held to: paths that stay in the folder, and names a variable may have.
		if wrong := core.ValidateCanvasAppLinks(core.CanvasDocument{Nodes: []core.CanvasNode{{ID: p.NodeID, Type: core.NodeTypeCompute, AppLink: &link}}}); len(wrong) > 0 {
			return none, errors.New(wrong[0].String())
		}
		if info, err := dir.Stat(p.Dockerfile); err != nil || !info.Mode().IsRegular() {
			return none, fmt.Errorf("part %d: the Dockerfile is not in the folder", i+1)
		}
		if info, err := dir.Stat(filepath.Clean(p.Context)); err != nil || !info.IsDir() {
			return none, fmt.Errorf("part %d: the build context is no folder in the folder of the sample", i+1)
		}
		out.Parts = append(out.Parts, SamplePart{NodeID: p.NodeID, ServiceID: p.ServiceID, AppLink: link})
	}
	if err := checkSampleTests(m.Tests); err != nil {
		return none, err
	}
	out.Tests = m.Tests
	return out, nil
}

func checkSampleTests(tests []SampleTest) error {
	if len(tests) > maxSampleTests {
		return fmt.Errorf("it must have at most %d tests", maxSampleTests)
	}
	seen := map[string]bool{}
	for i, t := range tests {
		if !sampleText(t.Path) || t.Note != "" && !sampleText(t.Note) {
			return fmt.Errorf("test %d: path must be there, and a note is at most %d characters, in one line each", i+1, maxSampleText)
		}
		if seen[t.Path] {
			return fmt.Errorf("test %d: %s is there twice", i+1, t.Path)
		}
		seen[t.Path] = true
		if !t.Send.fits(generate.EntryRequest, "") && !t.Send.fits(generate.EntryMessage, "") {
			return fmt.Errorf("test %d: send must have a method and a path, or messages", i+1)
		}
		if err := checkSend(t.Send); err != nil {
			return fmt.Errorf("test %d: %w", i+1, err)
		}
	}
	return nil
}

func sampleText(s string) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= maxSampleText && !strings.ContainsFunc(s, unicode.IsControl)
}

// ListSamplesHandler serves GET /samples. What is wrong with a sample is for whoever wrote it, so it goes to the log.
func ListSamplesHandler(dir string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		samples, err := ReadSamples(dir)
		if err != nil {
			log.Printf("samples: not offered: %v", err)
		}
		writeJSON(w, samples)
	}
}

func samplesAPI() map[string]any {
	return map[string]any{"get": map[string]any{
		"summary":     "The code that comes with Preflight for the parts of a template",
		"description": "Each part has a link that can be put on the part of a design with the same node and service id. The code stays where it is on this computer. The list is empty where Preflight has no folder with samples, as in its container image.",
		"responses":   map[string]any{"200": jsonAnswer("The samples, in the order of their folders", map[string]any{"type": "array", "items": reflectSchema(SampleApp{})})},
	}}
}
