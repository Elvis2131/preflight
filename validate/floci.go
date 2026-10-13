package validate

import (
	_ "embed"
	"strings"
)

// flociRef is the one place the Rung 2 engine's image is pinned (ADR-007 §1, PC-163):
// an exact tag AND the multi-arch index digest Docker Hub published for it, never
// `latest`. CI's "start pinned floci" step reads this same file, so the version CI
// logs and the version local-lab code (PC-179) starts cannot drift apart. Upgrading
// Floci is a reviewed one-line change to floci.ref.
//
//go:embed floci.ref
var flociRef string

// FlociImage returns the pinned Floci image reference, "repo:tag@sha256:digest".
func FlociImage() string { return strings.TrimSpace(flociRef) }

// FlociVersion returns the pinned image's tag ("2.2.0"). The local lab's identity check
// (PC-179) requires the running Floci to report exactly this version.
func FlociVersion() string {
	ref := FlociImage()
	_, tag, _ := strings.Cut(ref, ":")
	tag, _, _ = strings.Cut(tag, "@")
	return tag
}
