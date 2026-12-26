package server

import (
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
)

// WithCanvas also serves the built canvas (canvas/dist) from dir, so the engine and its page can share one address, as
// they do in the container image. Only a GET or HEAD for a file that is in dir is answered here; everything else goes to
// api, so no API answer changes. It fails if dir holds no built canvas.
func WithCanvas(dir string, api http.Handler) (http.Handler, error) {
	root, err := os.OpenRoot(dir) // a link in dir cannot lead out of it
	if err != nil {
		return nil, fmt.Errorf("the canvas folder: %w", err)
	}
	files := root.FS()
	if _, err := fs.Stat(files, "index.html"); err != nil {
		return nil, fmt.Errorf("the canvas folder %s holds no built canvas (run `npm run build` in canvas/): %w", dir, err)
	}
	page := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead || !isCanvasFile(files, r.URL.Path) {
			api.ServeHTTP(w, r)
			return
		}
		// Vite puts a hash of the content in the name of every file under assets/. The other names stay the same from
		// one version to the next, so the browser has to ask again.
		cache := "no-cache"
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			cache = "public, max-age=31536000, immutable"
		}
		w.Header().Set("Cache-Control", cache)
		page.ServeHTTP(w, r)
	}), nil
}

func isCanvasFile(files fs.FS, urlPath string) bool {
	if urlPath == "/" {
		return true
	}
	name := strings.TrimPrefix(urlPath, "/")
	if name != strings.TrimPrefix(path.Clean(urlPath), "/") {
		return false
	}
	info, err := fs.Stat(files, name)
	return err == nil && info.Mode().IsRegular()
}
