package generate

import (
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
)

const bucketEncryption = "server_side_encryption"

// bucket writes the encryption that the drawing states, which is a resource of its own. The kind is the one AWS uses when nobody
// chooses: "Amazon S3 now applies server-side encryption with Amazon S3 managed keys (SSE-S3) as the base level of encryption
// for every bucket in Amazon S3." (Amazon S3 User Guide, default-bucket-encryption.html, fetched 2026-12-26) So it cannot be
// off either, and a drawing that says so is not followed.
func bucket(c *structCtx, n core.CanvasNode, _ string, _ *hclwrite.Body) {
	switch stated := n.Capability[bucketEncryption]; stated {
	case "":
	case "true":
		addr, _ := c.companionFor("aws_s3_bucket_server_side_encryption_configuration", n.ID)
		config := c.companionAt(addr)
		config.SetAttributeTraversal("bucket", idRef(c.addrs[n.ID]))
		config.AppendNewBlock("rule", nil).Body().AppendNewBlock("apply_server_side_encryption_by_default", nil).Body().
			SetAttributeValue("sse_algorithm", cty.StringVal("AES256"))
	default:
		c.notInCode(n, "Its encryption, "+onOff(stated)+" in the drawing, is not in the code. Amazon S3 encrypts every new object, and that cannot be turned off")
	}
}

// bucketEvents says which services a bucket is drawn to tell about its files. "To enable notifications, add a notification
// configuration that identifies the events that you want Amazon S3 to publish" (Amazon S3 User Guide,
// EventNotifications.html, fetched 2026-12-26). Which events those are is not in a drawing, so it is not written.
//
// An arrow that says nothing about its purpose can also be files that a service fetches. A queue or a topic fetches nothing.
//
// A bus is told in another way, with no events to choose: "After EventBridge is enabled, all events below are sent to EventBridge."
// (EventBridge.html, fetched 2026-12-27) They reach the default bus, and what passes them on is said of the bus (eventRules).
func bucketEvents(c *structCtx, n core.CanvasNode) string {
	var told, needs []string
	toBus := false
	for _, e := range c.edges {
		to := c.nodes[e.To]
		if e.From != n.ID || !carriesData(e.Type) || contains(told, c.name(to.ID)) {
			continue
		}
		switch {
		case e.Purpose != core.PurposeEvent && (e.Purpose != "" || to.Type != core.NodeTypeQueueStream):
		case to.ServiceID == busService:
			toBus = true
		default:
			told = append(told, c.name(to.ID))
		}
	}
	if len(told) > 0 {
		needs = append(needs, "a notification that tells "+listOf(told, "and")+" about its files. The drawing does not say which events that is about")
	}
	if toBus {
		needs = append(needs, "its notifications to Amazon EventBridge turned on. They go to the default bus of the account")
	}
	return sentences(needs)
}
