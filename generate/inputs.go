package generate

// What the design does not state, in words. Every value a person has to supply (ADR-008 section 5) is a variable whose
// description says which part it belongs to and what to put there, in one sentence. Terraform shows it when it asks, and the
// exported repository lists it in terraform.tfvars.example.

import (
	"strings"

	"preflight/core"
)

// whatToPut is the sentence for an argument, by "service.argument" or by the argument alone. An argument that belongs to a
// block or to a resource written beside the part is found by its last words (route_0_nat_gateway_id is a nat_gateway_id).
//
// The arguments are those of the Terraform AWS provider (registry.terraform.io/providers/hashicorp/aws). The examples show the
// form of a value and come from its pages, or from the AWS page named beside them, all read on 2026-12-26.
var whatToPut = map[string]string{
	"vpc_id":                    "the ID of the VPC it belongs to, such as vpc-0123456789abcdef0.",
	"subnet_id":                 "the ID of the subnet it stands in, such as subnet-0123456789abcdef0.",
	"subnet_ids":                "the IDs of the subnets it stands in, as a list of values such as subnet-0123456789abcdef0.",
	"subnets":                   "the IDs of the subnets it stands in, as a list of values such as subnet-0123456789abcdef0.",
	"security_group_ids":        "the IDs of its security groups, as a list of values such as sg-0123456789abcdef0.",
	"source_security_group_id":  "the ID of the security group that one of its rules names, such as sg-0123456789abcdef0.",
	"cidr_block":                "the range of addresses it has, such as 10.0.0.0/16.",
	"aws_subnet.cidr_block":     "the range of addresses it has, a part of the range of its VPC, such as 10.0.1.0/24.",
	"gateway_id":                "the ID of the internet gateway that one of its routes leads to, such as igw-0123456789abcdef0.",
	"nat_gateway_id":            "the ID of the NAT gateway that one of its routes leads to, such as nat-0123456789abcdef0.",
	"db_subnet_group_name":      "the name of the DB subnet group it is in.",
	"iam_instance_profile":      "the name of the instance profile that gives it its role.",
	"final_snapshot_identifier": "the name of the last copy AWS keeps when the database is deleted, such as orders-final, or \"\" to delete it without a copy. AWS deletes no database without one of the two.", // API_DeleteDBCluster.html

	"aws_vpc_endpoint.service_name":        "the name of the service it leads to, such as com.amazonaws.us-east-1.s3.",
	"aws_vpc_endpoint.vpc_endpoint_type":   "how a call reaches it: Interface for an address in your subnets, or Gateway for an entry in your route tables.",
	"aws_vpc_endpoint.private_dns_enabled": "true if the usual name of the service should lead to this endpoint, false if it should not.",

	"aws_route53_record.zone_id":                "the ID of the hosted zone that holds the name, such as Z1PA6795UKMFR9.", // API_GetHostedZone.html
	"aws_route53_record.name":                   "the name people will use, such as shop.example.com.",
	"aws_route53_record.type":                   "the kind of record: A for an IPv4 address, AAAA for an IPv6 address, or CNAME for another name.",
	"aws_route53_record.ttl":                    "for how many seconds the answer may be remembered, such as 300.",
	"aws_route53_record.evaluate_target_health": "true if the name should stop leading to its load balancer while that has no healthy target, false if it should always lead there.", // API_AliasTarget.html
	"aws_route53_record.records":                "what the name answers with, as a list of values such as 192.0.2.10.",

	"aws_lambda_function.function_name": "the name it gets in AWS, such as orders-api.",
	"aws_lambda_function.filename":      "where the .zip file with its code is, as a path from this folder, such as build/orders.zip.",
	"aws_lambda_function.handler":       "where its code starts, as the file and the function in it, such as lambda_function.lambda_handler.", // python-handler.html
	"aws_lambda_function.runtime":       "the language its code runs on, by the name AWS has for it, such as python3.14 or nodejs24.x.",       // lambda-runtimes.html
	"aws_lambda_function.role":          "the ARN of the IAM role it runs with, such as arn:aws:iam::123456789012:role/orders.",

	"aws_dynamodb_table.hash_key":       "the name of the field that tells its items apart, such as order_id.",
	"aws_dynamodb_table.attribute_type": "the kind of value in that field: S for text, N for a number, or B for bytes.", // API_AttributeDefinition.html
	"aws_dynamodb_table.billing_mode":   "PAY_PER_REQUEST to pay for each request. PROVISIONED also needs read_capacity and write_capacity, which you then add to the code.",

	"aws_db_instance.engine":            "the database engine, such as postgres or mysql.",
	"aws_db_instance.username":          "the name of the first user of the database, such as app_owner.",
	"aws_db_instance.password":          "the password for that user. Set it as an environment variable and keep it out of every file.",
	"aws_db_instance.instance_class":    "the size of the machine it runs on, such as db.t3.micro.",
	"aws_db_instance.allocated_storage": "how much storage it gets, in GB, such as 20.",

	"aws_rds_cluster.engine":          "the database engine: aurora-postgresql or aurora-mysql.",
	"aws_rds_cluster.master_username": "the name of the first user of the database, such as app_owner.",
	"aws_rds_cluster.master_password": "the password for that user. Set it as an environment variable and keep it out of every file.",
	"aws_rds_cluster.instance_class":  "the size of the machines it runs on, such as db.r6g.large.",                                                                                 // Concepts.DBInstanceClass.SupportAurora.html
	"aws_rds_cluster.instance_count":  "how many instances it has, such as 2. One is enough to work. Each further one is paid for too, and can take over when the first one fails.", // Concepts.AuroraHighAvailability.html

	"aws_instance.ami":           "the ID of the image it starts from, in the region you deploy to, such as ami-0123456789abcdef0.",
	"aws_instance.instance_type": "the size of the machine, such as t3.micro.",

	"aws_sqs_queue.name":                "the name it gets in AWS, such as orders.",
	"aws_dynamodb_table.name":           "the name it gets in AWS, such as orders.",
	"aws_elasticache_subnet_group.name": "the name it gets in AWS, such as cache-subnets.",

	"aws_elasticache_replication_group.replication_group_id": "the name it gets in AWS, such as live-map, with at most 40 letters, digits and hyphens.",        // API_CreateReplicationGroup.html
	"aws_elasticache_replication_group.node_type":            "the size of the machines it runs on, such as cache.t4g.small.",                                  // CacheNodes.SupportedTypes.html
	"aws_elasticache_replication_group.num_cache_clusters":   "how many nodes it has, from 1 to 6. Automatic failover needs at least 2. Each one is paid for.", // API_CreateReplicationGroup.html
	"aws_eks_cluster.name":                                   "the name it gets in AWS, such as apps.",
	"aws_eks_cluster.role_arn":                               "the ARN of the IAM role its control plane works with, such as arn:aws:iam::123456789012:role/eks-cluster. The AWS policy AmazonEKSClusterPolicy has the permissions it needs.", // cluster-iam-role.html
	"aws_eks_cluster.node_role_arn":                          "the ARN of the IAM role its machines work with, such as arn:aws:iam::123456789012:role/eks-node.",                                                                              // create-node-role.html
	"aws_eks_cluster.ami_type":                               "the image its machines start from: AL2023_x86_64_STANDARD, or AL2023_ARM_64_STANDARD for machines with an Arm processor, such as m7g.",                                         // API_CreateNodegroup.html, amiType
	"aws_eks_cluster.secrets_key_arn":                        "the ARN of the KMS key that encrypts its secrets, such as arn:aws:kms:us-east-1:123456789012:key/01234567-89ab-cdef-0123-456789abcdef.",                                        // API_Provider.html
	"aws_wafv2_web_acl.scope":                                "REGIONAL for a load balancer or an API, or CLOUDFRONT for a CloudFront distribution. For the second one the region has to be us-east-1.",                                       // API_CreateWebACL.html

	"aws_cognito_user_pool.name":                                "the name it gets in AWS, such as staff.",
	"aws_athena_workgroup.name":                                 "the name it gets in AWS, such as reports.",
	"aws_cloudwatch_event_bus.name":                             "the name it gets in AWS, such as orders.",
	"aws_kinesis_stream.name":                                   "the name it gets in AWS, such as orders.",
	"aws_kinesis_stream.stream_mode_details_stream_mode":        "ON_DEMAND to let AWS follow the traffic. PROVISIONED also needs shard_count, which you then add to the code.",                                     // API_StreamModeDetails.html
	"aws_kinesis_stream.starting_position":                      "where a function starts to read: TRIM_HORIZON for the oldest record that the stream still has, or LATEST for the ones that come in from then on.", // API_CreateEventSourceMapping.html
	"aws_kinesis_firehose_delivery_stream.name":                 "the name it gets in AWS, such as orders-to-lake.",
	"aws_kinesis_firehose_delivery_stream.role_arn":             "the ARN of the IAM role it works with, such as arn:aws:iam::123456789012:role/delivery. It has to let it write to its bucket, and read its stream when it has one.", // controlling-access.html
	"aws_kinesisanalyticsv2_application.name":                   "the name it gets in AWS, such as trips.",
	"aws_kinesisanalyticsv2_application.runtime_environment":    "the version of Apache Flink it runs on, such as FLINK-1_20.", // API_CreateApplication.html
	"aws_kinesisanalyticsv2_application.service_execution_role": "the ARN of the IAM role it works with, such as arn:aws:iam::123456789012:role/trips. It has to let it use what the drawing has it read and write.",
	"aws_iot_topic_rule.name":                                   "the name its rules get in AWS, such as sensors, with letters, digits and underscores only.",                                                                // API_CreateTopicRule.html
	"aws_iot_topic_rule.role_arn":                               "the ARN of the IAM role its rules work with, such as arn:aws:iam::123456789012:role/iot-rules. It has to let them write to what they pass messages on to.", // iot-create-role.html
}

// notStated is how the generator marks a description that it wrote for a value nobody stated.
const notStated = " (not stated by the design — supplied at deploy time)"

// describe is the description of a variable of the part that is being written: its label, and what to put there. Without a
// sentence of its own the description the caller gave is kept, with the label in place of the address.
func (c *structCtx) describe(variable, description string) string {
	n := c.writing
	addr := c.addrs[n.ID]
	if addr == "" {
		return description
	}
	arg := strings.TrimPrefix(variable, varName(addr, ""))
	words, ok := whatToPut[typeOf(addr)+"."+arg]
	for rest := arg; !ok && rest != ""; _, rest, _ = strings.Cut(rest, "_") {
		words, ok = whatToPut[rest]
	}
	if !ok {
		words = strings.TrimPrefix(strings.Replace(description, notStated, "", 1), addr+": ")
	}
	return c.calledInCode(n) + ": " + words
}

// calledInCode is the label of a part, on one line, and its name in the code when another part has the same label.
func (c *structCtx) calledInCode(n core.CanvasNode) string {
	label := c.name(n.ID)
	for id := range c.addrs {
		if id != n.ID && c.name(id) == label {
			return label + " (" + c.addrs[n.ID] + ")"
		}
	}
	return label
}
