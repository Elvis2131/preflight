// Package llmendpoint is the one place the rules for a user-chosen language-model endpoint live
// (settings panel). P1 uses it to check what a person typed before storing it; P2 (the reason
// worker, which holds the keys) uses it again before sending anything anywhere, because P2 never
// trusts the caller. It is pure: no I/O, no network, no key.
//
// The rule that matters is about the key. NVIDIA's key (NVIDIA_API_KEY) is only ever sent to
// NVIDIA's own host. Any other endpoint needs its own key, and the settings hold only the NAME of
// the environment variable that carries it, which must start with PREFLIGHT_LLM_KEY_. So a typo,
// a pasted URL or a hostile page cannot make the NVIDIA key (or any other variable of the worker's
// environment) travel to an address the person typed. The key itself is never stored, shown or logged.
package llmendpoint

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// DefaultBaseURL is NVIDIA's hosted OpenAI-compatible endpoint (ADR-005).
const DefaultBaseURL = "https://integrate.api.nvidia.com/v1"

// DefaultKeyEnv is the environment variable that holds NVIDIA's key. It is never a valid KeyEnv for
// a custom endpoint.
const DefaultKeyEnv = "NVIDIA_API_KEY"

// KeyEnvPrefix is what the name of a custom endpoint's key variable must start with.
const KeyEnvPrefix = "PREFLIGHT_LLM_KEY_"

// Config is a person's choice. The zero value means "NVIDIA, the default model".
type Config struct {
	BaseURL string `json:"baseUrl,omitempty"`
	Model   string `json:"model,omitempty"`
	// KeyEnv names the environment variable of the reason worker that holds this endpoint's key.
	// Empty is right for NVIDIA's host and for an endpoint on this machine.
	KeyEnv string `json:"keyEnv,omitempty"`
}

// Kind says where the endpoint is.
type Kind string

const (
	KindNVIDIA Kind = "nvidia" // NVIDIA's hosted API; the NVIDIA key is used
	KindLocal  Kind = "local"  // on this machine; no key leaves the machine
	KindCustom Kind = "custom" // another remote host, with its own key variable
)

var (
	modelRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,100}$`)
	keyEnvRe = regexp.MustCompile(`^` + KeyEnvPrefix + `[A-Z0-9_]{1,40}$`)
)

// nvidiaHost is the only host the NVIDIA key may be sent to.
func nvidiaHost() string {
	u, _ := url.Parse(DefaultBaseURL)
	return u.Hostname()
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Normalize checks c and returns it cleaned (trimmed, no trailing slash) with its Kind. An error is
// a reason in words a person can act on.
func Normalize(c Config) (Config, Kind, error) {
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	c.Model = strings.TrimSpace(c.Model)
	c.KeyEnv = strings.TrimSpace(c.KeyEnv)

	if c.Model != "" && !modelRe.MatchString(c.Model) {
		return Config{}, "", errors.New("The model name may use letters, digits and . _ : / - only.")
	}
	if c.BaseURL == "" {
		if c.KeyEnv != "" {
			return Config{}, "", errors.New("A key variable only applies to an endpoint you name. Leave it empty to use NVIDIA's.")
		}
		return c, KindNVIDIA, nil
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return Config{}, "", errors.New("Use an address like https://host/v1.")
	}
	if u.User != nil {
		return Config{}, "", errors.New("Remove the username and password from the address. Keys are set by variable name, never typed here.")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return Config{}, "", errors.New("The address cannot carry a query or fragment.")
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil && (ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast()) {
		return Config{}, "", fmt.Errorf("%s is not an address a language model runs at (link-local or unspecified).", host)
	}
	switch {
	case strings.EqualFold(host, nvidiaHost()):
		if u.Scheme != "https" {
			return Config{}, "", errors.New("NVIDIA's endpoint is https only.")
		}
		if c.KeyEnv != "" {
			return Config{}, "", errors.New("NVIDIA's endpoint always uses the worker's NVIDIA key. Leave the key variable empty.")
		}
		return c, KindNVIDIA, nil
	case isLoopback(host):
		if c.KeyEnv != "" && !keyEnvRe.MatchString(c.KeyEnv) {
			return Config{}, "", fmt.Errorf("A key variable must be named %s followed by capitals, digits or _.", KeyEnvPrefix+"...")
		}
		return c, KindLocal, nil
	}
	if u.Scheme != "https" {
		return Config{}, "", errors.New("A remote endpoint must use https. Plain http is only allowed on this machine.")
	}
	if c.KeyEnv == "" {
		return Config{}, "", fmt.Errorf("A remote endpoint needs its own key. Give the name of the variable that holds it, starting with %s.", KeyEnvPrefix)
	}
	if c.KeyEnv == DefaultKeyEnv {
		return Config{}, "", errors.New("NVIDIA's key is only ever sent to NVIDIA. Use a variable of its own for this endpoint.")
	}
	if !keyEnvRe.MatchString(c.KeyEnv) {
		return Config{}, "", fmt.Errorf("The key variable must be named %s followed by capitals, digits or _.", KeyEnvPrefix+"...")
	}
	return c, KindCustom, nil
}

// IsDefault reports whether c is NVIDIA with its default model: nothing to send, nothing to store.
func (c Config) IsDefault() bool { return c == Config{} }
