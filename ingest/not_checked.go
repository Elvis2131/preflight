package ingest

import (
	"slices"

	"preflight/core"
)

// readForAnother are resource types with no mapping of their own because ingest reads them for what they say about
// another resource: the targets of a load balancer, the size of a cluster, the role of an instance, what joins a VPC to
// another network.
var readForAnother = map[string]bool{
	"aws_lb_target_group": true, "aws_lb_target_group_attachment": true, "aws_lb_listener": true, "aws_lb_listener_rule": true,
	"aws_eks_node_group": true, "aws_eks_fargate_profile": true,
	"aws_rds_cluster_instance": true, "aws_iam_instance_profile": true, bucketEncryptionType: true,
	"aws_lambda_alias": true, "aws_kinesis_stream_consumer": true,
	"aws_vpn_gateway_route_propagation": true,
}

// onlyForATarget reports whether r lets a load balancer call a function through one target group of this bundle. The connection
// is read from the target group. Who else may call a function is read by nothing, so every other permission is not checked.
func onlyForATarget(r ParsedResource, byKey map[string]ParsedResource) bool {
	source, ok := soleReference(r, "source_arn")
	_, read := byKey[source.Key()]
	return r.Type == "aws_lambda_permission" && r.Attributes["principal"] == "elasticloadbalancing.amazonaws.com" &&
		ok && read && source.ResourceType == "aws_lb_target_group"
}

// NotChecked lists every resource and module call of the bundle that no check reads, or that says something no check reads. They
// have to be said: a design is not fine because part of it was never looked at.
func (r Result) NotChecked() []core.ResourceNotChecked {
	var out []core.ResourceNotChecked
	for _, o := range r.OutOfVocabulary {
		if _, joinsVPCs := vpcLinkResources[o.ResourceType]; joinsVPCs || readForAnother[o.ResourceType] || o.OnlyForATarget {
			continue
		}
		out = append(out, core.ResourceNotChecked{Kind: o.ResourceType, Name: o.ResourceName})
	}
	for _, o := range r.Changed {
		if one := (core.ResourceNotChecked{Kind: o.ResourceType, Name: o.ResourceName}); !slices.Contains(out, one) {
			out = append(out, one)
		}
	}
	for _, name := range r.Modules {
		out = append(out, core.ResourceNotChecked{Kind: "module", Name: name})
	}
	return out
}

// partOfAnother are the ones of readForAnother that only set up a resource and are nothing one pays for beside it. A load
// balancer is charged by the hour and by what goes through it ("You are charged for each hour or partial hour that an
// Application Load Balancer is running", aws.amazon.com/elasticloadbalancing/pricing, fetched 2026-12-25). An instance
// profile is part of IAM, which is "offered at no additional charge" (docs.aws.amazon.com/IAM/latest/UserGuide/
// introduction.html, fetched 2026-12-26). How a bucket encrypts is a setting of it; a KMS key is a resource of its own. The instances of an Aurora cluster are not here: they do cost money.
var partOfAnother = map[string]bool{
	"aws_lb_target_group": true, "aws_lb_target_group_attachment": true, "aws_lb_listener": true, "aws_lb_listener_rule": true,
	"aws_lambda_alias": true, "aws_vpn_gateway_route_propagation": true, "aws_iam_instance_profile": true, "aws_lambda_permission": true,
	bucketEncryptionType: true,
}

// NotPriced lists every resource and module call of the bundle that has no counterpart in the IR and may cost money. It is
// longer than NotChecked: the nodes of a cluster and the attachment to a transit gateway are read, but not for their price.
func (r Result) NotPriced() []core.ResourceNotChecked {
	var out []core.ResourceNotChecked
	for _, o := range r.OutOfVocabulary {
		if !partOfAnother[o.ResourceType] {
			out = append(out, core.ResourceNotChecked{Kind: o.ResourceType, Name: o.ResourceName})
		}
	}
	for _, name := range r.Modules {
		out = append(out, core.ResourceNotChecked{Kind: "module", Name: name})
	}
	return out
}
