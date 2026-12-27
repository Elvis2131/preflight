package generate

import (
	"slices"
	"strings"

	"preflight/core"
)

// What a role has to allow. The code writes who may use a role. What the role may do is not in a drawing, only what it is for:
// the arrows of the services that use it. So no policy is written, and the export says what one is needed for.

// work is what a service that uses a role does with it, by the drawing.
type work struct {
	calls    []string    // the parts it calls that let it in by the permissions of its role
	pods     []string    // the same for a cluster, whose pods call them. The role of the cluster is not theirs
	policies [][2]string // what it does besides, and the policy AWS keeps for that
	// waits are the resources of this code that AWS makes only for a role that has its policy already.
	waits []string
}

func (c *structCtx) workOf(user core.CanvasNode) work {
	var w work
	needs := c.registry[roleService].RolePermissions
	if needs == nil {
		return w
	}
	guarded := func(id string) bool {
		for _, s := range needs.CallsTo {
			if s.Service == c.nodes[id].ServiceID {
				return true
			}
		}
		return false
	}
	call := func(id string) {
		if name := c.name(id); guarded(id) && !contains(w.calls, name) {
			w.calls = append(w.calls, name)
		}
	}
	policy := func(what, name string) {
		if p := [2]string{what, name}; !slices.Contains(w.policies, p) {
			w.policies = append(w.policies, p)
		}
	}
	for _, p := range needs.Policies {
		if p.Service == user.ServiceID && p.Always {
			// "The cluster IAM role is a service role that Amazon EKS assumes to manage AWS resources on your behalf." (Amazon EKS
			// User Guide, cluster-iam-role.html, fetched 2026-12-27)
			policy("manages AWS resources for itself", p.Policy)
			w.waits = append(w.waits, "cluster")
		}
		if p.Service == user.ServiceID && p.InNetwork && c.inNetwork(user) {
			// "To attach a Lambda function to an Amazon VPC in your AWS account, Lambda needs permissions to create and manage the
			// network interfaces it uses" (AWS Lambda Developer Guide, configuration-vpc.html, fetched 2026-12-26)
			policy("stands in a network", p.Policy)
			w.waits = append(w.waits, "function")
		}
	}
	for _, e := range c.edges {
		switch {
		case !carriesData(e.Type):
		case e.From == user.ID:
			call(e.To)
		case e.To == user.ID:
			from, started := c.nodes[e.From], false
			for _, p := range needs.Policies {
				if p.Service == user.ServiceID && p.Reads == from.ServiceID && p.Reads != "" && c.startsFunction(from, e) {
					policy("reads "+c.name(from.ID), p.Policy)
					started = true
					if (from.ServiceID == queueService || from.ServiceID == streamService) && !contains(w.waits, "trigger") { // the trigger of a table is not in the code
						w.waits = append(w.waits, "trigger")
					}
				}
			}
			// An arrow shows where data goes. What stands in a queue, a table or a bucket goes to who asks for it. A function
			// is not asked for anything: it is the one that calls.
			if !started && askedFor[wireKind[from.ServiceID]] && (e.Purpose != core.PurposeEvent || from.Type == core.NodeTypeQueueStream) {
				call(from.ID)
			}
		}
	}
	if user.ServiceID == clusterService {
		w.pods, w.calls = w.calls, nil
	}
	return w
}

// roleNeeds is what the role in the code still lacks. "By default, users and roles have no permissions." (Amazon S3 User Guide,
// security-iam.html, fetched 2026-12-26)
func roleNeeds(c *structCtx, n core.CanvasNode) string {
	var says, waits []string
	for _, e := range c.edges {
		if e.To != n.ID || e.Type != core.EdgeTypeAuthenticatesVia {
			continue
		}
		name, w := c.name(e.From), c.workOf(c.nodes[e.From])
		if len(w.calls) > 0 {
			says = append(says, name+" uses "+listOf(w.calls, "and"))
		}
		for _, p := range w.policies {
			says = append(says, name+" "+p[0]+", which the AWS policy "+p[1]+" allows")
		}
		waits = append(waits, w.waits...)
	}
	if len(says) == 0 {
		return ""
	}
	if slices.Sort(waits); len(waits) > 0 {
		// "attach the AWSLambdaSQSQueueExecutionRole AWS managed policy to your execution role. Then, create an SQS event source
		// mapping" (AWS Lambda Developer Guide, services-sqs-configure.html, fetched 2026-12-26) The page about streams says the
		// same of the "permission to read from a Kinesis data stream" (services-kinesis-create.html, fetched 2026-12-26).
		says = append(says, "Do this before you apply, and make the "+listOf(slices.Compact(waits), "and the")+" wait for it with depends_on, because AWS asks for these permissions first")
	}
	return "permissions. The code says who may use this role, and not yet what they may do. " + strings.Join(slices.Compact(says), ". ")
}

// forTheRole is a sentence for the person who gives a function a role of their own, or "".
func (c *structCtx) forTheRole(user core.CanvasNode) string {
	w := c.workOf(user)
	var allow []string
	if len(w.calls) > 0 {
		allow = append(allow, "use "+listOf(w.calls, "and"))
	}
	for _, p := range w.policies {
		what := strings.Replace(strings.Replace(p[0], "reads ", "read ", 1), "stands ", "stand ", 1)
		allow = append(allow, what+", as the AWS policy "+p[1]+" does")
	}
	if len(allow) == 0 {
		return ""
	}
	return " It has to let the function " + strings.Join(allow, ", and ") + "."
}
