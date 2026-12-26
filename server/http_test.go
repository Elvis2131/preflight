package server

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteJSON_AValueThatCannotBeEncodedIsA500WithABody(t *testing.T) {
	for _, code := range []int{http.StatusOK, http.StatusAccepted} {
		rec := httptest.NewRecorder()
		writeJSONStatus(rec, code, map[string]any{"utilisation": math.Inf(1)})
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", rec.Code)
		}
		var body errorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Code != "encoding_failed" || body.Message == "" {
			t.Errorf("body = %q, want a structured error", rec.Body.String())
		}
	}
}

func TestWriteJSON_BytesMatchTheEncoder(t *testing.T) {
	v := map[string]string{"a": "<b> & c"}
	var want strings.Builder
	if err := json.NewEncoder(&want).Encode(v); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	writeJSON(rec, v)
	if rec.Code != http.StatusOK || rec.Body.String() != want.String() || rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("got %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

// Encoding straight into the response sends a 200 before the encoder can fail, so no handler does it.
func TestNoHandlerEncodesStraightIntoTheResponse(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no source files: %v", err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(src), "json.NewEncoder(w)") {
			t.Errorf("%s encodes straight into the response; use writeJSON", f)
		}
	}
}
