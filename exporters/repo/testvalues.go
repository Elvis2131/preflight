package repo

import (
	"cmp"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/typeexpr"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
)

// formedValues are values with the form an argument asks for, by the last words of the variable's name, or by "type.argument"
// for one resource type. The provider checks lists of allowed values and the form of an ID, an address range or a policy even
// when it is mocked, so "placeholder" would fail the plan. A list takes a list with that one value. They are for the tests only.
var formedValues = map[string]string{
	"region":             "us-east-1",
	"availability_zone":  "us-east-1a",
	"arn":                "arn:aws:iam::123456789012:role/placeholder",
	"certificate_arn":    "arn:aws:acm:us-east-1:123456789012:certificate/00000000-0000-0000-0000-000000000000",
	"policy":             `{"Version":"2012-10-17","Statement":[]}`,
	"assume_role_policy": `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"ec2.amazonaws.com"},"Action":"sts:AssumeRole"}]}`,
	"cidr_block":         "10.0.0.0/24",
	"vpc_id":             "vpc-00000000000000000",
	"subnet_id":          "subnet-00000000000000000",
	"subnet_ids":         "subnet-00000000000000000",
	"subnets":            "subnet-00000000000000000",
	"security_group_id":  "sg-00000000000000000",
	"security_group_ids": "sg-00000000000000000",
	"security_groups":    "sg-00000000000000000",
	"gateway_id":         "igw-00000000000000000",
	"nat_gateway_id":     "nat-00000000000000000",
	"route_table_ids":    "rtb-00000000000000000",
	"allocation_id":      "eipalloc-00000000000000000",
	"ami":                "ami-00000000000000000",
	"instance_type":      "t3.micro",
	"instance_class":     "db.t3.micro",
	"vpc_endpoint_type":  "Interface",
	"service_name":       "com.amazonaws.us-east-1.s3",
	"protocol":           "HTTP",
	"port":               "80",
	"max_receive_count":  "5",
	"event_pattern":      `{"source":["placeholder"]}`, // a value of any type: this is the object, and not the text of it

	"aws_route53_record.type":           "A",
	"aws_route53_record.ttl":            "60",
	"aws_route53_record.records":        "192.0.2.1",
	"aws_dynamodb_table.attribute_type": "S",
	"aws_dynamodb_table.billing_mode":   "PAY_PER_REQUEST",
	"aws_lambda_function.runtime":       "python3.12",
	"aws_lambda_function.role":          "arn:aws:iam::123456789012:role/placeholder",
	"aws_db_instance.engine":            "postgres",
	"aws_db_instance.allocated_storage": "20",
	"aws_rds_cluster.engine":            "aurora-postgresql",
	"aws_wafv2_web_acl.scope":           "REGIONAL",
	"aws_eks_cluster.secrets_key_arn":   "arn:aws:kms:us-east-1:123456789012:key/00000000-0000-0000-0000-000000000000",
	"aws_eks_cluster.ami_type":          "AL2023_x86_64_STANDARD",
	"aws_iot_topic_rule.name":           "placeholder",

	"aws_kinesis_stream.stream_mode_details_stream_mode":        "ON_DEMAND",
	"aws_kinesis_stream.starting_position":                      "LATEST",
	"aws_kinesisanalyticsv2_application.runtime_environment":    "FLINK-1_20",
	"aws_kinesisanalyticsv2_application.service_execution_role": "arn:aws:iam::123456789012:role/placeholder",
	"aws_elasticache_replication_group.num_cache_clusters":      "2",
	"aws_elasticache_replication_group.node_type":               "cache.t4g.small",
}

// testValue is the text of a value for the exported tests: one the provider accepts when there is one for the name, and
// otherwise one of the right type. It exists for every type, so a repository never fails its own test for want of a value.
func testValue(v variable) string {
	return string(hclwrite.TokensForValue(valueOf(typeOf(v.typ), cty.StringVal(formed(v.name)))).Bytes())
}

// formed is the text of the value: the one of the resource type before the one of any, and the longest ending first.
func formed(name string) string {
	best := ""
	for key := range formedValues {
		if typ, arg, ok := strings.Cut(key, "."); ok && strings.HasPrefix(name, typ+"_") && strings.HasSuffix(name, "_"+arg) && len(key) > len(best) {
			best = key
		}
	}
	for rest := name; best == "" && rest != ""; _, rest, _ = strings.Cut(rest, "_") {
		if _, ok := formedValues[rest]; ok {
			best = rest
		}
	}
	return cmp.Or(formedValues[best], "placeholder")
}

// typeOf reads a variable's type. One that says nothing takes any value.
func typeOf(text string) cty.Type {
	if text == "" {
		return cty.DynamicPseudoType
	}
	expr, diags := hclsyntax.ParseExpression([]byte(text), "variables.tf", hcl.InitialPos)
	if diags.HasErrors() {
		return cty.DynamicPseudoType
	}
	typ, diags := typeexpr.TypeConstraint(expr)
	if diags.HasErrors() {
		return cty.DynamicPseudoType
	}
	return typ
}

// valueOf builds a value of a type with leaf as the text in it.
func valueOf(typ cty.Type, leaf cty.Value) cty.Value {
	switch {
	case typ == cty.Number:
		if n, err := cty.ParseNumberVal(leaf.AsString()); err == nil {
			return n
		}
		return cty.NumberIntVal(1)
	case typ == cty.Bool:
		return cty.False
	case typ == cty.DynamicPseudoType:
		if t, err := ctyjson.ImpliedType([]byte(leaf.AsString())); err == nil && t.IsObjectType() {
			if v, err := ctyjson.Unmarshal([]byte(leaf.AsString()), t); err == nil {
				return v
			}
		}
	case typ.IsListType(), typ.IsSetType():
		return cty.TupleVal([]cty.Value{valueOf(typ.ElementType(), leaf)})
	case typ.IsMapType():
		return cty.ObjectVal(map[string]cty.Value{"key": valueOf(typ.ElementType(), leaf)})
	case typ.IsTupleType():
		var parts []cty.Value
		for _, t := range typ.TupleElementTypes() {
			parts = append(parts, valueOf(t, leaf))
		}
		return cty.TupleVal(parts)
	case typ.IsObjectType():
		parts := map[string]cty.Value{}
		for name, t := range typ.AttributeTypes() {
			parts[name] = valueOf(t, leaf)
		}
		return cty.ObjectVal(parts)
	}
	return leaf
}
