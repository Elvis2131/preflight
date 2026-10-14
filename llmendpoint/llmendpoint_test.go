package llmendpoint_test

import (
	"strings"
	"testing"

	"preflight/llmendpoint"
)

func TestNormalize_AcceptsTheShapesPeopleReallyUse(t *testing.T) {
	for name, tc := range map[string]struct {
		in   llmendpoint.Config
		kind llmendpoint.Kind
	}{
		"the default":                   {llmendpoint.Config{}, llmendpoint.KindNVIDIA},
		"a different NVIDIA model":      {llmendpoint.Config{Model: "meta/llama-3.1-70b-instruct"}, llmendpoint.KindNVIDIA},
		"NVIDIA's own host":             {llmendpoint.Config{BaseURL: "https://integrate.api.nvidia.com/v1/"}, llmendpoint.KindNVIDIA},
		"ollama on this machine":        {llmendpoint.Config{BaseURL: "http://127.0.0.1:11434/v1", Model: "llama3"}, llmendpoint.KindLocal},
		"localhost":                     {llmendpoint.Config{BaseURL: "http://localhost:1234/v1"}, llmendpoint.KindLocal},
		"a remote gateway with its key": {llmendpoint.Config{BaseURL: "https://llm.corp.example/v1", Model: "m", KeyEnv: "PREFLIGHT_LLM_KEY_CORP"}, llmendpoint.KindCustom},
	} {
		got, kind, err := llmendpoint.Normalize(tc.in)
		if err != nil || kind != tc.kind {
			t.Errorf("%s: kind=%s err=%v, want %s", name, kind, err, tc.kind)
		}
		if strings.HasSuffix(got.BaseURL, "/") {
			t.Errorf("%s: trailing slash kept: %q", name, got.BaseURL)
		}
	}
}

func TestNormalize_NeverLetsAKeyTravelToAnAddressSomeoneTyped(t *testing.T) {
	for name, in := range map[string]llmendpoint.Config{
		"NVIDIA's key to another host":      {BaseURL: "https://evil.example/v1", KeyEnv: "NVIDIA_API_KEY"},
		"any variable to another host":      {BaseURL: "https://evil.example/v1", KeyEnv: "AWS_SECRET_ACCESS_KEY"},
		"a prefixed name with bad letters":  {BaseURL: "https://evil.example/v1", KeyEnv: "PREFLIGHT_LLM_KEY_lower"},
		"a remote host with no key at all":  {BaseURL: "https://llm.example/v1"},
		"a key variable on NVIDIA's host":   {BaseURL: "https://integrate.api.nvidia.com/v1", KeyEnv: "PREFLIGHT_LLM_KEY_X"},
		"a key variable with no address":    {KeyEnv: "PREFLIGHT_LLM_KEY_X"},
		"a loopback address with a bad key": {BaseURL: "http://127.0.0.1:1/v1", KeyEnv: "HOME"},
	} {
		if _, _, err := llmendpoint.Normalize(in); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestNormalize_RefusesUnsafeAddresses(t *testing.T) {
	for name, in := range map[string]llmendpoint.Config{
		"plain http to a remote host": {BaseURL: "http://llm.example/v1", KeyEnv: "PREFLIGHT_LLM_KEY_X"},
		"http to NVIDIA":              {BaseURL: "http://integrate.api.nvidia.com/v1"},
		"credentials in the address":  {BaseURL: "https://user:pass@llm.example/v1", KeyEnv: "PREFLIGHT_LLM_KEY_X"},
		"the metadata address":        {BaseURL: "http://169.254.169.254/latest", KeyEnv: "PREFLIGHT_LLM_KEY_X"},
		"an unspecified address":      {BaseURL: "http://0.0.0.0:80/v1"},
		"a query":                     {BaseURL: "https://llm.example/v1?x=1", KeyEnv: "PREFLIGHT_LLM_KEY_X"},
		"a fragment":                  {BaseURL: "https://llm.example/v1#x", KeyEnv: "PREFLIGHT_LLM_KEY_X"},
		"not a URL":                   {BaseURL: "llm.example"},
		"another scheme":              {BaseURL: "ftp://llm.example/v1"},
		"a model with a space":        {Model: "a b"},
		"a model starting with -":     {Model: "-rf"},
	} {
		if _, _, err := llmendpoint.Normalize(in); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestIsDefault(t *testing.T) {
	if !(llmendpoint.Config{}).IsDefault() || (llmendpoint.Config{Model: "x"}).IsDefault() {
		t.Error("IsDefault")
	}
}
