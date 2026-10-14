package appbuild

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"preflight/applyerr"
	"preflight/codeprivacy"
)

// Limits on what ReadSource reads: enough for the code of one service, never a whole monorepo.
const (
	maxSourceFiles    = 2000
	maxSourceFileSize = 256 << 10
)

// skipDirs never hold the app's own code.
var skipDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "venv": true, ".venv": true, "__pycache__": true,
	"dist": true, "build": true, "target": true, ".idea": true, ".vscode": true,
}

// ReadSource resolves one box's source exactly as a build would (a local folder, or a clone
// with the token named by token_env) and reads the files keep accepts, as repo-relative paths
// with forward slashes. It is for code analysis (PC-171): files that normally hold secrets are
// never read into memory at all, symlinks are not followed, and nothing outside the source root
// is read. The returned contents are raw: the privacy gate scrubs what is sent.
func (b *Builder) ReadSource(ctx context.Context, spec Spec, keep func(rel string) bool) (map[string]string, error) {
	b.defaults()
	token := ""
	if spec.Link.Source.Kind == "github" && spec.Link.Source.TokenEnv != "" {
		token = b.Getenv(spec.Link.Source.TokenEnv)
	}
	sensitive := []string{}
	if token != "" {
		sensitive = append(sensitive, token)
	}
	scrub := applyerr.NewScrubber(sensitive)
	tail := &tailBuffer{max: 50}
	root, cleanup, code, detail := b.resolveSource(ctx, spec, token, scrub, tail, func(Phase, string) {})
	if cleanup != nil {
		defer cleanup()
	}
	if code != "" {
		return nil, &BuildError{NodeID: spec.NodeID, Code: code, Detail: scrub.Scrub(detail)}
	}
	files := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // an unreadable entry is skipped, not fatal
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			if p != root && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".") && d.Name() != ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() { // symlinks and devices are not followed
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if codeprivacy.SensitivePath(rel) != "" || (keep != nil && !keep(rel)) {
			return nil
		}
		if len(files) >= maxSourceFiles {
			return filepath.SkipAll
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		buf, err := io.ReadAll(io.LimitReader(f, maxSourceFileSize+1))
		if err != nil || len(buf) > maxSourceFileSize {
			return nil
		}
		files[rel] = string(buf)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}
