package traffic

import (
	"strings"
	"testing"
)

func TestAnswerText(t *testing.T) {
	for body, want := range map[string]string{
		`{"error": "No position of such a vehicle was seen yet."}`:                           "No position of such a vehicle was seen yet.",
		`{"error": {"code": 7, "message": "no such order"}}`:                                 "no such order",
		`{"detail": [{"loc": ["body", "lat"], "msg": "field required"}]}`:                    "field required",
		`{"title": "One or more validation errors occurred.", "status": 400}`:                "One or more validation errors occurred.",
		`{"timestamp": 1, "status": 404, "error": "Not Found", "message": "", "path": "/x"}`: "Not Found",
		`"not here"`:                      "not here",
		`{"ok": false}`:                   "",
		`[]`:                              "",
		`{"a": {"message": "too deep"}}`:  "",
		`{"error": "cut of`:               "",
		"404 page not found\n":            "404 page not found",
		"<!doctype html><title>x</title>": "",
		"\x89PNG\r\n\x1a\n\x00":           "",
		"":                                "",
		"  ":                              "",
		strings.Repeat("ab ", 200):        strings.Repeat("ab ", 80) + "...",
	} {
		if got := AnswerText(body); got != want {
			t.Errorf("%q gave %q, want %q", body, got, want)
		}
	}
}
