// This file is PC-150: load balancer target registration read from HCL, as the same
// load-balancer -> target routes_to edge (no destination_cidr) the canvas authors, so the
// target_deregistration fault (PC-130) and the trace's target_registration step work on
// Terraform designs too.
//
// Chain: aws_lb_listener (default_action forward -> target group, or a listener rule's forward
// action) -> aws_lb_target_group <- aws_lb_target_group_attachment (target_id). Per the ELB User
// Guide, "Target groups for your Application Load Balancers": "You can use each target group with
// only one load balancer", so a target group names its load balancer unambiguously, and the target
// type "determines the type of target you specify when registering targets": an instance ID, an
// IP address, or a Lambda function. The Terraform aws_lb_target_group_attachment docs say target_id
// is "the Instance ID for an instance ... If the target type is lambda, specify the Lambda function
// ARN. If the target type is alb, specify the ALB ARN."
//
// WHAT THIS CAN AND CANNOT SAY. An attachment resource is a positive fact: that target is
// registered. Absence of an attachment is NOT a fact: the same guide says "After you attach a
// target group to an Auto Scaling group, Auto Scaling registers your targets with the target group
// for you", and ECS services and the Kubernetes load balancer controller register targets too,
// none of which an attachment resource shows. So every edge built here is stamped
// registration_scope = "attachments": core may conclude "registered", never "not registered".
// Targets of type "ip" are skipped: an address does not identify an IR node (no per-resource IP is
// modelled), so guessing which node it was would be exactly the invented fact I4 forbids.
//
// An attachment no edge comes from is still a stated connection: the design says a load balancer sends traffic to
// something. It is reported as one nobody could check (unplacedTarget), so an unreadable value cannot hide a target the
// load balancer does not support.
package ingest

import (
	"fmt"
	"sort"

	"preflight/core"
	"preflight/providers"
)

// RegistrationScopeAttachments marks an edge derived only from attachment resources.
const RegistrationScopeAttachments = "attachments"

// targetTypeResource maps a target group's literal target_type to the resource type whose node an
// attachment's target_id may reference. An absent target_type is "instance" (the provider default).
var targetTypeResource = map[string]string{
	"instance": "aws_instance",
	"lambda":   "aws_lambda_function",
	"alb":      "aws_lb",
}

// targetStandIn is a resource that only stands for a target, and the attribute that names the target: an ALB can invoke
// a function through an alias of it.
var targetStandIn = map[string]string{"aws_lambda_alias": "function_name"}

// unplacedTarget is an attachment that gave no edge. problem is why, or "" when both ends are known and only the
// connection check should see them.
type unplacedTarget struct {
	attachment ParsedResource
	lb, target *ResourceRef
	problem    string
}

func buildLBTargetEdges(parsed []ParsedResource, byKey map[string]ParsedResource, registry providers.Registry) ([]core.Edge, []unplacedTarget) {
	// listener key -> load balancer
	listenerLB := map[string]ResourceRef{}
	for _, r := range parsed {
		if r.Type != "aws_lb_listener" {
			continue
		}
		if refs := r.AttributeReferences["load_balancer_arn"]; len(refs) == 1 && refs[0].ResourceType == "aws_lb" {
			listenerLB[r.Key()] = refs[0]
		}
	}

	// target group key -> load balancers that forward to it
	tgLBs := map[string]map[string]ResourceRef{}
	addForward := func(lb ResourceRef, nb NestedBlock) {
		if nb.Attributes["type"] != "forward" {
			return
		}
		tg, ok := nb.References["target_group_arn"]
		if !ok || tg.ResourceType != "aws_lb_target_group" {
			return
		}
		if tgLBs[tg.Key()] == nil {
			tgLBs[tg.Key()] = map[string]ResourceRef{}
		}
		tgLBs[tg.Key()][lb.Key()] = lb
	}
	for _, r := range parsed {
		switch r.Type {
		case "aws_lb_listener":
			if lb, ok := listenerLB[r.Key()]; ok {
				for _, nb := range r.NestedBlocks["default_action"] {
					addForward(lb, nb)
				}
			}
		case "aws_lb_listener_rule":
			refs := r.AttributeReferences["listener_arn"]
			if len(refs) != 1 {
				continue
			}
			if lb, ok := listenerLB[refs[0].Key()]; ok {
				for _, nb := range r.NestedBlocks["action"] {
					addForward(lb, nb)
				}
			}
		}
	}

	seen := map[string]bool{}
	var edges []core.Edge
	var unplaced []unplacedTarget
	for _, r := range parsed {
		if r.Type != "aws_lb_target_group_attachment" {
			continue
		}
		u := unplacedTarget{attachment: r}
		tgKey, throughStandIn := u.read(byKey, registry)
		var lbs []ResourceRef
		for _, lb := range tgLBs[tgKey] {
			if nodeWillExist(lb, byKey, registry) {
				lbs = append(lbs, lb)
			}
		}
		sort.Slice(lbs, func(i, j int) bool { return lbs[i].Key() < lbs[j].Key() })
		if len(lbs) == 0 && u.problem == "" {
			u.problem = "target_group_arn: no listener that could be read sends traffic to " + tgKey
		}
		if u.problem != "" || throughStandIn {
			if len(lbs) > 0 {
				u.lb = &lbs[0]
			}
			unplaced = append(unplaced, u)
			continue
		}
		for _, lb := range lbs {
			lbKey := lb.Key()
			id := fmt.Sprintf("%s-target[%s]->%s", lbKey, tgKey, u.target.Key())
			if seen[id] {
				continue
			}
			seen[id] = true
			edges = append(edges, core.Edge{
				ID:         id,
				Type:       core.EdgeTypeRoutesTo,
				From:       lbKey,
				To:         u.target.Key(),
				Resolution: core.ResolutionKnown,
				Provenance: core.NewProvenance(core.KindStated, sourceRef(r)),
				RawAttributes: map[string]any{
					"target_group":       tgKey,
					"registration_scope": RegistrationScopeAttachments,
				},
			})
		}
	}
	sort.Slice(edges, func(i, j int) bool { return edges[i].ID < edges[j].ID })
	return edges, unplaced
}

// read finds the target group and the target an attachment names, and sets target and problem. throughStandIn is true
// when the target is named through a resource that stands for it.
func (u *unplacedTarget) read(byKey map[string]ParsedResource, registry providers.Registry) (tgKey string, throughStandIn bool) {
	r := u.attachment
	if refs := r.AttributeReferences["target_group_arn"]; len(refs) == 1 {
		tgKey = refs[0].Key()
	} else {
		u.problem = "target_group_arn: its value is not a static reference to a target group"
	}
	if refs := r.AttributeReferences["target_id"]; len(refs) == 1 {
		u.target = &refs[0]
	} else if u.problem == "" {
		u.problem = "target_id: it names no component of this design (an IP address, a variable or an expression)"
	}
	if u.problem != "" {
		return tgKey, false
	}
	if attribute, ok := targetStandIn[u.target.ResourceType]; ok {
		if refs := byKey[u.target.Key()].AttributeReferences[attribute]; len(refs) == 1 {
			u.target, throughStandIn = &refs[0], true
		}
	}
	tg, ok := byKey[tgKey]
	if !ok {
		u.problem = "target_group_arn: " + tgKey + " is not in this bundle"
		return tgKey, throughStandIn
	}
	// The target must be the kind of resource this target group's type registers.
	targetType := "instance"
	if v, declared := tg.Attributes["target_type"]; declared {
		s, isString := v.(string)
		if !isString {
			u.problem = "target_type of " + tgKey + ": its value is not a string"
			return tgKey, throughStandIn
		}
		targetType = s
	} else if tg.NonLiteralAttributes["target_type"] {
		u.problem = "target_type of " + tgKey + ": its value is not a static value (a variable, function or expression)"
		return tgKey, throughStandIn
	}
	switch want, known := targetTypeResource[targetType]; {
	case !known || u.target.ResourceType != want:
		u.problem = fmt.Sprintf("target_id: %s takes targets of type %q, and %s is not known to be one", tgKey, targetType, u.target.Key())
	case !nodeWillExist(*u.target, byKey, registry):
		u.problem = "target_id: " + u.target.Key() + " is not in this bundle"
	}
	return tgKey, throughStandIn
}
