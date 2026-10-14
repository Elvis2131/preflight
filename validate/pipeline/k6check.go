package pipeline

import (
	"bytes"
	"context"
	"strings"
	"time"

	"preflight/applyerr"
	"preflight/validate/appbuild"
	"preflight/validate/apprun"
	"preflight/validate/loadtest"
)

// K6CheckResult is the answer to "Test image" in Settings.
type K6CheckResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	Image   string `json:"image,omitempty"`
}

// CheckK6Image makes sure the load generator image can be run: it is looked for locally and pulled if
// it is not there. The image is validated first; nothing is run from it.
func (s *Service) CheckK6Image(ctx context.Context, image string) K6CheckResult {
	if why := loadtest.ValidImage(image); why != "" {
		return K6CheckResult{OK: false, Message: "That is not an image Preflight will run (" + why + ").", Image: image}
	}
	rr := s.RunRunner
	if rr == nil {
		rr = apprun.ExecRunner{}
	}
	run := func(timeout time.Duration, args ...string) (string, error) {
		cctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		var out bytes.Buffer
		err := rr.Run(cctx, "", appbuild.DockerEnv(), &out, "docker", args...)
		return applyerr.NewScrubber(nil).Scrub(strings.TrimSpace(out.String())), err
	}
	if _, err := run(30*time.Second, "image", "inspect", "--format", "{{.Id}}", image); err == nil {
		return K6CheckResult{OK: true, Message: "The image is available on this machine.", Image: image}
	}
	if out, err := run(6*time.Minute, "pull", "--quiet", image); err != nil {
		if len(out) > 300 {
			out = out[len(out)-300:]
		}
		msg := "The image could not be pulled. Check the name, the tag and that Docker can reach its registry."
		if out != "" {
			msg += " Docker said: " + out
		}
		return K6CheckResult{OK: false, Message: msg, Image: image}
	}
	return K6CheckResult{OK: true, Message: "The image was pulled and can be used.", Image: image}
}
