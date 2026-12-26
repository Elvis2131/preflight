package generate

import (
	"preflight/core"
)

// bucketEvents says which services a bucket is drawn to tell about its files. "To enable notifications, add a notification
// configuration that identifies the events that you want Amazon S3 to publish" (Amazon S3 User Guide,
// EventNotifications.html, fetched 2026-12-26). Which events those are is not in a drawing, so it is not written.
//
// An arrow that says nothing about its purpose can also be files that a service fetches. A queue or a topic fetches nothing.
func bucketEvents(c *structCtx, n core.CanvasNode) string {
	var told []string
	for _, e := range c.edges {
		to := c.nodes[e.To]
		if e.From != n.ID || !carriesData(e.Type) || contains(told, c.name(to.ID)) {
			continue
		}
		if e.Purpose == core.PurposeEvent || e.Purpose == "" && to.Type == core.NodeTypeQueueStream {
			told = append(told, c.name(to.ID))
		}
	}
	if len(told) == 0 {
		return ""
	}
	return "a notification that tells " + listOf(told, "and") + " about its files. The drawing does not say which events that is about"
}
