package pipeline

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"

	"preflight/validate/exportgate"
)

// ExportGateRequest is the body of POST /v1/local/export/gates: the files of an exported
// repository (text), checked here before they are handed over (PC-177).
type ExportGateRequest struct {
	Files            map[string]string `json:"files"`
	Addresses        map[string]string `json:"addresses"`
	Labels           map[string]string `json:"labels,omitempty"` // node ID -> the name the person gave it
	ExternalEndpoint string            `json:"externalEndpoint,omitempty"`
}

// ExportPushRequest is the body of POST /v1/local/export/push.
type ExportPushRequest struct {
	Files   map[string]string `json:"files"`
	Repo    string            `json:"repo"`
	Branch  string            `json:"branch"`
	Message string            `json:"message,omitempty"`
}

var gateIDRe = regexp.MustCompile(`^eg[0-9]{1,6}$`)

const maxExportFiles, maxExportBytes = 200, 4 << 20

func asBytes(files map[string]string) (map[string][]byte, error) {
	if len(files) == 0 || len(files) > maxExportFiles {
		return nil, errors.New("an export has between 1 and 200 files")
	}
	total := 0
	out := make(map[string][]byte, len(files))
	for k, v := range files {
		total += len(v)
		out[k] = []byte(v)
	}
	if total > maxExportBytes {
		return nil, errors.New("the export is larger than 4 MiB")
	}
	return out, nil
}

func pluginCache() string {
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	dir := filepath.Join(base, "preflight", "plugin-cache")
	if os.MkdirAll(dir, 0o755) != nil {
		return ""
	}
	return dir
}

// StartExportGate begins checking an export and returns its id; read progress with ExportGateState.
func (s *Service) StartExportGate(ctx context.Context, req ExportGateRequest) (string, error) {
	files, err := asBytes(req.Files)
	if err != nil {
		return "", err
	}
	o := s.ExportOptions
	o.Addresses, o.Labels, o.ExternalEndpoint = req.Addresses, req.Labels, req.ExternalEndpoint
	if o.PluginCache == "" {
		o.PluginCache = pluginCache()
	}
	return s.exports.Begin(ctx, files, o)
}

// ExportGateState returns an export check as it stands.
func (s *Service) ExportGateState(id string) (exportgate.Result, error) {
	if !gateIDRe.MatchString(id) {
		return exportgate.Result{}, errors.New("bad export check id")
	}
	r, ok := s.exports.Get(id)
	if !ok {
		return exportgate.Result{}, errors.New("no such export check")
	}
	return r, nil
}

// PushExport commits an export to a new branch of a repository, with the person's own git setup.
func (s *Service) PushExport(ctx context.Context, req ExportPushRequest) error {
	files, err := asBytes(req.Files)
	if err != nil {
		return err
	}
	return exportgate.Push(ctx, files, req.Repo, req.Branch, req.Message, exportgate.PushOptions{AllowFileRemotes: s.AllowFileRemotes})
}
