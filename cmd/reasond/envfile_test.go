package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseEnvFile(t *testing.T) {
	got := parseEnvFile(strings.NewReader("# c\n\nexport PREFLIGHT_LLM_KEY_CLAUDE='sk-a b'\nNVIDIA_API_KEY=\"nv\"\nBARE=x=y\nnoequals\n=novalue\n"))
	want := map[string]string{"PREFLIGHT_LLM_KEY_CLAUDE": "sk-a b", "NVIDIA_API_KEY": "nv", "BARE": "x=y"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
}

func TestApplyEnvFile_AllowlistAndRealEnvWins(t *testing.T) {
	env := map[string]string{"NVIDIA_API_KEY": "from-env"}
	vals := map[string]string{
		"PREFLIGHT_LLM_KEY_CLAUDE": "k1",
		"NVIDIA_API_KEY":           "from-file",
		"PATH":                     "/evil",
		"AWS_SECRET_ACCESS_KEY":    "x",
		"PREFLIGHT_LLM_KEY_":       "bare-prefix",
		"PREFLIGHT_REASON_MODEL":   "",
	}
	set := applyEnvFile(vals, func(k string) string { return env[k] }, func(k, v string) error { env[k] = v; return nil })
	if env["PREFLIGHT_LLM_KEY_CLAUDE"] != "k1" || env["NVIDIA_API_KEY"] != "from-env" {
		t.Errorf("env = %v", env)
	}
	for _, bad := range []string{"PATH", "AWS_SECRET_ACCESS_KEY", "PREFLIGHT_LLM_KEY_", "PREFLIGHT_REASON_MODEL"} {
		if _, ok := env[bad]; ok {
			t.Errorf("%s must not be loaded from the file", bad)
		}
	}
	if len(set) != 1 || set[0] != "PREFLIGHT_LLM_KEY_CLAUDE" {
		t.Errorf("set = %v", set)
	}
}

func TestHTTPStatusRE_FindsTheStatusInAClientError(t *testing.T) {
	m := httpStatusRE.FindStringSubmatch(`reason: chat completions returned HTTP 400: {"error":{}}`)
	if m == nil || m[1] != "400" {
		t.Errorf("match = %v", m)
	}
}
