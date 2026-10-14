package codeprivacy

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// PC-170: "No code in Preflight's own logs or storage beyond the user-visible sent-snippet
// log." The packages that handle snippets must not log or print at all; the only place code is
// written is the SaveRun they are handed. Enforced on the real imports and calls, not by review.
func TestCodePrivacyPackages_NeverLogOrPrint(t *testing.T) {
	var files []string
	for _, dir := range []string{".", "provider"} {
		m, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		files = append(files, m...)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		af, err := parser.ParseFile(fset, f, src, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range af.Imports {
			switch p := strings.Trim(imp.Path.Value, `"`); p {
			case "log", "log/slog", "os", "io/ioutil", "database/sql":
				t.Errorf("%s imports %q — the code-privacy packages may not log or write files", f, p)
			}
		}
		for _, banned := range []string{"fmt.Print", "fmt.Fprint(os.", "println(", "log."} {
			if strings.Contains(string(src), banned) {
				t.Errorf("%s contains %q", f, banned)
			}
		}
		checked++
	}
	if checked < 4 {
		t.Fatalf("checked %d files; the test is not looking at the packages", checked)
	}
}
