package server

// Settings: the k6 load generator. k6 runs as a container on the same Docker as the app containers
// (it reaches them by name on their private network; a port they open is open on this computer only), so the setting is the
// IMAGE it runs from: the pinned default, a newer tag, or the person's own registry mirror. Running k6
// on another machine is not offered: it could not reach the app containers.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// DefaultK6Image is the pinned image load tests use unless the person chooses another. A test in
// validate/pipeline keeps it equal to the runner's own constant.
const DefaultK6Image = "grafana/k6:2.3.0"

const k6SettingKey = "k6"

// K6Settings is what is stored.
type K6Settings struct {
	Image string `json:"image,omitempty"`
}

var k6ImageRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*(:[0-9]{1,5})?(/[a-z0-9][a-z0-9._-]*)*(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?(@sha256:[a-f0-9]{64})?$`)

// ValidK6Image reports why an image reference cannot be used, in words, or "". An image must name a
// tag or a digest: a floating "latest" would make a load test depend on the day it ran. The runner
// checks the same rule again before it starts anything.
func ValidK6Image(img string) string {
	img = strings.TrimSpace(img)
	switch {
	case img == "":
		return "Name an image, like grafana/k6:2.3.0."
	case len(img) > 300 || strings.HasPrefix(img, "-") || strings.ContainsAny(img, " \t\r\n\\'\"`$;&|<>()"):
		return "That is not an image reference."
	case strings.Contains(img, ".."):
		return "That is not an image reference."
	case !k6ImageRe.MatchString(img):
		return "Use an image reference like registry.example.com/team/k6:1.2.3 (lowercase, no spaces)."
	}
	last := img[strings.LastIndex(img, "/")+1:]
	if !strings.Contains(last, ":") && !strings.Contains(img, "@sha256:") {
		return "Give a tag or a digest (like :2.3.0 or @sha256:...). A floating latest would make a load test depend on the day it ran."
	}
	if strings.HasSuffix(last, ":latest") {
		return "Give a fixed tag or a digest, not latest."
	}
	return ""
}

// K6SettingsView is what the screen gets.
type K6SettingsView struct {
	Image        string   `json:"image"`
	DefaultImage string   `json:"defaultImage"`
	IsDefault    bool     `json:"isDefault"`
	Notes        []string `json:"notes"`
}

// K6Image returns the image load tests use: the person's, if stored and still valid, else the default.
func (s *Store) K6Image() string {
	if raw, ok := s.getSetting(k6SettingKey); ok {
		var st K6Settings
		if json.Unmarshal([]byte(raw), &st) == nil && st.Image != "" && ValidK6Image(st.Image) == "" {
			return strings.TrimSpace(st.Image)
		}
	}
	return DefaultK6Image
}

// SetK6Image validates and stores img; the default image (or empty) clears the setting.
func (s *Store) SetK6Image(img string) (string, error) {
	img = strings.TrimSpace(img)
	if img == "" || img == DefaultK6Image {
		b, _ := json.Marshal(K6Settings{})
		return DefaultK6Image, s.putSetting(k6SettingKey, string(b))
	}
	if why := ValidK6Image(img); why != "" {
		return "", newAPIError(http.StatusUnprocessableEntity, "invalid_k6_image", "%s", why)
	}
	b, _ := json.Marshal(K6Settings{Image: img})
	return img, s.putSetting(k6SettingKey, string(b))
}

func k6View(img string) K6SettingsView {
	v := K6SettingsView{Image: img, DefaultImage: DefaultK6Image, IsDefault: img == DefaultK6Image}
	v.Notes = []string{
		"k6 runs as a container on this machine's Docker, next to your app containers, because it reaches them by name on their private network. Running it on another machine is not offered.",
	}
	if !v.IsDefault {
		v.Notes = append(v.Notes, "A different image runs as code on the apps' private network, with the same reach as the default. Use one you trust.")
	}
	return v
}

// K6Check is the answer to "Test image".
type K6Check struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	Image   string `json:"image,omitempty"`
}

func (s *Store) checkK6(ctx context.Context) (K6Check, error) {
	if s.runner == nil {
		return K6Check{}, newAPIError(http.StatusServiceUnavailable, "runner_unavailable", "server: testing the image needs the runner (PREFLIGHT_RUNNERD_URL is not set)")
	}
	body, _ := json.Marshal(map[string]string{"image": s.K6Image()})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.runner.url+"/v1/local/k6/check", bytes.NewReader(body))
	if err != nil {
		return K6Check{}, newAPIError(http.StatusServiceUnavailable, "runner_unavailable", "server: the runner address is not valid")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Preflight-Runner", "1")
	resp, err := (&http.Client{Timeout: 7 * time.Minute}).Do(req) // a first pull can be slow
	if err != nil {
		return K6Check{}, newAPIError(http.StatusServiceUnavailable, "runner_unavailable", "server: the runner is not reachable")
	}
	defer resp.Body.Close()
	var out K6Check
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&out) != nil {
		return K6Check{}, newAPIError(http.StatusBadGateway, "runner_error", "server: the runner did not give a usable answer")
	}
	return out, nil
}

// GetK6SettingsHandler serves GET /settings/k6.
func GetK6SettingsHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSONStatus(w, http.StatusOK, k6View(store.K6Image()))
	}
}

// PutK6SettingsHandler serves PUT /settings/k6 with {"image"}.
func PutK6SettingsHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in K6Settings
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", `server: body must be {"image":"..."}`))
			return
		}
		img, err := store.SetK6Image(in.Image)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, k6View(img))
	}
}

// CheckK6Handler serves POST /settings/k6/check: the runner makes sure the saved image can be run.
func CheckK6Handler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out, err := store.checkK6(r.Context())
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, out)
	}
}
