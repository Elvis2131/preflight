package applyerr

import "regexp"

// Class is a common apply-error class with a built-in explanation.
type Class string

const (
	ClassUnknown             Class = "unknown"
	ClassCIDROverlap         Class = "cidr_overlap"
	ClassSubnetGroupOneAZ    Class = "subnet_group_single_az"
	ClassRouteTargetMissing  Class = "route_target_missing"
	ClassInstanceTypeInvalid Class = "instance_type_unavailable"
	ClassSGReferenceMissing  Class = "security_group_reference_missing"
	ClassNotInLocalAWS       Class = "not_in_local_aws"
	ClassNameTaken           Class = "name_taken"
)

// classifiers match on AWS error codes, which are stable, rather than on prose.
// Order matters only if two could match one error; none currently overlap.
var classifiers = []struct {
	class Class
	re    *regexp.Regexp
}{
	{ClassCIDROverlap, regexp.MustCompile(`InvalidSubnet\.Conflict|InvalidVpcRange|CIDR block .* overlaps`)},
	{ClassSubnetGroupOneAZ, regexp.MustCompile(`DBSubnetGroupDoesNotCoverEnoughAZs|CacheSubnetGroup.*(AZ|Availability Zone)`)},
	{ClassRouteTargetMissing, regexp.MustCompile(`InvalidRoute\.NotFound|InvalidGatewayID\.NotFound|InvalidNatGatewayID\.NotFound|InvalidTransitGatewayID\.NotFound`)},
	{ClassInstanceTypeInvalid, regexp.MustCompile(`(?i)InvalidInstanceType|Unsupported: .*instance type|instance type .* is not supported`)},
	{ClassSGReferenceMissing, regexp.MustCompile(`InvalidGroup\.NotFound|InvalidGroupId\.Malformed`)},
	// Floci 2.2.0 answers what it does not have with this code ("Operation X is not supported.").
	{ClassNotInLocalAWS, regexp.MustCompile(`\bUnsupportedOperation\b|\bUnknownOperationException\b|(Operation|Action) \S+ is not supported`)},
	{ClassNameTaken, regexp.MustCompile(`AlreadyExists|AlreadyOwnedByYou|\bResourceInUseException\b|InvalidRequestException: \S+ already exists`)},
}

func classify(raw string) Class {
	for _, c := range classifiers {
		if c.re.MatchString(raw) {
			return c.class
		}
	}
	return ClassUnknown
}

// explanations are two sentences each: what happened, and what to do. They are read next to the name of
// the service, in the local environment's panel.
var explanations = map[Class]string{
	ClassCIDROverlap: "This network range overlaps another range in the same VPC. " +
		"Give each subnet an address range of its own inside the VPC's range.",
	ClassSubnetGroupOneAZ: "Its subnets are all in one Availability Zone, and AWS asks for at least two. " +
		"Add a subnet in a second zone and put it in that one as well.",
	ClassRouteTargetMissing: "One of its routes goes to a gateway that does not exist. " +
		"Open its settings and check where each route goes.",
	ClassInstanceTypeInvalid: "This instance type is not offered here. " +
		"Open its settings and choose another type.",
	ClassSGReferenceMissing: "One of its rules is about a security group that does not exist. " +
		"Open its settings and check where each rule takes its traffic from.",
	ClassNotInLocalAWS: "The local AWS cannot create this kind of service yet, so your design is not the cause. " +
		"Take it off the drawing to build the rest locally, or go on without the local environment.",
	ClassNameTaken: "Something with this name is there already. " +
		"Look for a second one in your design. If there is none, it is left from an earlier environment: remove it from the local AWS and build again.",
}
