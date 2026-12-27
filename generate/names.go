package generate

import (
	"crypto/md5"
	"fmt"
	"strings"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// What a resource is called in AWS. A name is not in a drawing, and most resources that need one ask for it (ADR-008 section 5).
// The ones here do not: without a name the Terraform provider makes one up, "terraform-" or "tf-lb-" and a number, which says
// nothing about the part it belongs to. So the code gives the start of it, and the number after it stays: a second copy of the
// design in the same account gets names of its own.
//
// The start is made of the name the part has in the code and not of its label. AWS cannot rename most of these, so a new name
// is a new resource, and changing a label must not replace a bucket.

// nameStart is what every one of these names starts with.
const nameStart = "preflight-"

// startOfName is the argument that holds the start of a name, and how long that start can be. The number that the provider puts
// after it has 26 characters. The limits are those of AWS for the whole name, less those 26.
type startOfName struct {
	argument string
	room     int
}

// The arguments are those of the Terraform AWS provider, each "Creates a unique name beginning with the specified prefix"
// (registry.terraform.io/providers/hashicorp/aws). The limits are AWS's: 63 for a bucket, a database and a cluster, 64 for a
// role, 128 for an instance profile, and 255 for a security group and a DB subnet group. Read on 2026-12-26.
var startsOfNames = map[string]startOfName{
	"aws_s3_bucket":            {"bucket_prefix", 63 - 26},
	"aws_db_instance":          {"identifier_prefix", 63 - 26},
	"aws_rds_cluster":          {"cluster_identifier_prefix", 63 - 26},
	"aws_rds_cluster_instance": {"identifier_prefix", 63 - 26},
	"aws_db_subnet_group":      {"name_prefix", 255 - 26},
	"aws_security_group":       {"name_prefix", 255 - 26},
	"aws_iam_role":             {"name_prefix", 64 - 26},
	"aws_iam_instance_profile": {"name_prefix", 128 - 26},

	"aws_cloudwatch_event_rule": {"name_prefix", 64 - 26},
	"aws_sns_topic":             {"name_prefix", 256 - 26},
	"aws_secretsmanager_secret": {"name_prefix", 512 - 26},
	"aws_wafv2_web_acl":         {"name_prefix", 128 - 26},
	"aws_eks_node_group":        {"node_group_name_prefix", 63 - 26},
}

// startName writes the start of the name of a resource that has none otherwise.
func startName(res *hclwrite.Body, typ, name string) {
	if s, ok := startsOfNames[typ]; ok {
		res.SetAttributeValue(s.argument, cty.StringVal(nameOf(name, s.room-1)+"-"))
	}
}

// nameOf is the name of a part in AWS, of at most room characters: small letters, digits and single hyphens, which is what the
// strictest of them takes (a database: "Can't end with a hyphen or contain two consecutive hyphens.", Amazon RDS API Reference,
// CreateDBInstance, fetched 2026-12-26). One that is too long loses its last words, because "load-balancer-1" says something
// else than "load-balancer-13".
func nameOf(name string, room int) string {
	words := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') })
	for len(words) > 1 && len(nameStart)+len(strings.Join(words, "-")) > room {
		words = words[:len(words)-1]
	}
	full := nameStart + strings.Join(words, "-")
	return strings.TrimRight(full[:min(len(full), room)], "-")
}

// A load balancer and a target group have room for 32 characters, and the provider takes a start of at most 6 for them, which is
// too short to say anything. They get a whole name that ends in a code. The code is made of what AWS cannot change in one that
// exists, so a resource that has to be replaced gets another name than the one it replaces, and the two can stand side by side.
const (
	shortName = 32
	codeSize  = 6
)

// nameWithCode writes such a name. of are the values the code is made of, as HCL expressions or as plain words in quotes. A name
// that lost something on the way is one of them, so that two parts never get the same one. With none the name has no code.
func nameWithCode(res *hclwrite.Body, name string, of ...string) {
	if nameOf(name, shortName-codeSize-1) != nameStart+strings.ReplaceAll(name, "_", "-") {
		of = append(of, `"`+name+`"`)
	}
	if len(of) == 0 {
		res.SetAttributeValue("name", cty.StringVal(nameOf(name, shortName)))
		return
	}
	code := of[0]
	if len(of) > 1 {
		code = fmt.Sprintf(`join(" ", [%s])`, strings.Join(of, ", "))
	}
	res.SetAttributeRaw("name", hclwrite.TokensForIdentifier(
		fmt.Sprintf(`"%s-${substr(md5(%s), 0, %d)}"`, nameOf(name, shortName-codeSize-1), code, codeSize)))
}

// ruleName is what comes after the first name in the name of an IoT rule. "Maximum length of 128. Pattern: ^[a-zA-Z0-9_]+$" (AWS IoT
// API Reference, CreateTopicRule, ruleName, fetched 2026-12-27) The first name has half of that (whatToPut). One that is too long,
// or has other characters, ends in a code of the whole, so that two rules stay apart.
func ruleName(of string) string {
	const room = 63
	name := nonIdent.ReplaceAllString(of, "_")
	if name == of && len(name) <= room {
		return name
	}
	return fmt.Sprintf("%s_%.*x", name[:min(len(name), room-1-codeSize)], codeSize/2, md5.Sum([]byte(of)))
}

// written is the expression that an argument of a resource has.
func written(res *hclwrite.Body, argument string) string {
	return strings.TrimSpace(string(res.GetAttribute(argument).Expr().BuildTokens(nil).Bytes()))
}
