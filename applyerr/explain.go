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
}

func classify(raw string) Class {
	for _, c := range classifiers {
		if c.re.MatchString(raw) {
			return c.class
		}
	}
	return ClassUnknown
}

var explanations = map[Class]string{
	ClassCIDROverlap: "This network range overlaps another range in the same VPC. " +
		"Give each subnet its own non-overlapping CIDR block inside the VPC's range.",
	ClassSubnetGroupOneAZ: "The database subnet group only covers one Availability Zone. " +
		"AWS requires subnets in at least two AZs; add a subnet in a second AZ.",
	ClassRouteTargetMissing: "A route points at a gateway or route that doesn't exist (yet). " +
		"Check the route's target box exists and is connected to this route table.",
	ClassInstanceTypeInvalid: "That instance type isn't offered in this region or Availability Zone. " +
		"Pick a type the region supports, or move the box to a zone that offers it.",
	ClassSGReferenceMissing: "A security group rule refers to a security group that doesn't exist. " +
		"Check the rule's source/destination group is on the canvas and connected.",
}
