package probe

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// All is every probe, in the order they run. A resource type appears in exactly one.
func All() []Probe {
	return []Probe{
		sqsProbe, s3Probe, dynamoProbe, snsProbe, lambdaProbe, rdsProbe, elasticacheProbe,
		ec2NetworkProbe, ec2InstanceProbe, elbProbe, route53Probe, iamProbe, eksProbe, wafProbe,
		dbSubnetGroupProbe, elasticacheSubnetGroupProbe,
		auroraClusterProbe, auroraInstanceProbe, instanceProfileProbe, targetGroupProbe, listenerProbe, attachmentProbe,
		lambdaPermissionProbe, eventSourceProbe,
	}
}

// call turns an HTTP answer into "usable", "unsupported" or a failed probe. A transport
// error or any non-2xx answer that does not look like "Floci does not do this" panics:
// safeRun reports that as an incomplete probe, and the live test fails on it, so a probe
// bug can never be recorded as a coverage fact.
func call(r resp, err error, what string) (supported bool) {
	if err != nil {
		panic(fmt.Sprintf("%s: %v", what, err))
	}
	if r.ok() {
		return true
	}
	if looksUnsupported(r) {
		return false
	}
	panic(fmt.Sprintf("%s: HTTP %d %s", what, r.Status, truncate(r.Body, 200)))
}

func looksUnsupported(r resp) bool {
	b := strings.ToLower(r.Body)
	return r.Status == http.StatusNotImplemented || r.Status == http.StatusNotFound && strings.TrimSpace(r.Body) == "" ||
		strings.Contains(b, "invalidaction") || strings.Contains(b, "unknownoperation") ||
		strings.Contains(b, "unsupportedoperation") || strings.Contains(b, "not implemented") || strings.Contains(b, "not supported") ||
		strings.Contains(b, "unrecognizedclient")
}

func truncate(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// controlPlane is the common shape for a service no traffic probe exists for: the API
// answers and the resource can be created, so it is api_only; a refused API is
// not_emulated. It never reports real_backend, by the package's one rule.
func controlPlane(what string, create func() (resp, error)) Observation {
	r, err := create()
	if !call(r, err, what) {
		return notEmulated("Floci refuses " + what)
	}
	return apiOnly(what + " is accepted and stored; no probe shows real traffic through it, so it is api_only")
}

// ---- data-plane services: a probe sends real traffic ----------------------------------

var sqsProbe = Probe{Name: "sqs", ResourceTypes: []string{"aws_sqs_queue"}, Run: func(ctx context.Context, c *Client) Observation {
	q := c.name("q")
	r, err := c.query(ctx, "sqs", "2012-11-05", "CreateQueue", map[string]string{"QueueName": q})
	if !call(r, err, "SQS CreateQueue") {
		return notEmulated("Floci refuses SQS CreateQueue")
	}
	url := c.Endpoint + "/000000000000/" + q
	body := "probe-" + c.suffix
	r, err = c.query(ctx, "sqs", "2012-11-05", "SendMessage", map[string]string{"QueueUrl": url, "MessageBody": body})
	call(r, err, "SQS SendMessage")
	r, err = c.query(ctx, "sqs", "2012-11-05", "ReceiveMessage", map[string]string{"QueueUrl": url, "WaitTimeSeconds": "2"})
	call(r, err, "SQS ReceiveMessage")
	if xmlBetween(r.Body, "Body") == body {
		return realBackend("a message sent to a queue is received back with its body intact")
	}
	return apiOnly("queue created, but a sent message was not received back")
}}

var s3Probe = Probe{Name: "s3", ResourceTypes: []string{"aws_s3_bucket"}, Run: func(ctx context.Context, c *Client) Observation {
	b := c.name("b")
	r, err := c.do(ctx, http.MethodPut, "/"+b, "s3", nil, nil)
	if !call(r, err, "S3 CreateBucket") {
		return notEmulated("Floci refuses S3 CreateBucket")
	}
	body := "probe-" + c.suffix
	r, err = c.do(ctx, http.MethodPut, "/"+b+"/k", "s3", []byte(body), nil)
	call(r, err, "S3 PutObject")
	r, err = c.do(ctx, http.MethodGet, "/"+b+"/k", "s3", nil, nil)
	call(r, err, "S3 GetObject")
	if r.Body == body {
		return realBackend("an object written to a bucket is read back byte for byte")
	}
	return apiOnly("bucket created, but a written object was not read back")
}}

var dynamoProbe = Probe{Name: "dynamodb", ResourceTypes: []string{"aws_dynamodb_table"}, Run: func(ctx context.Context, c *Client) Observation {
	const ct = "application/x-amz-json-1.0"
	t := c.name("t")
	r, err := c.jsonCall(ctx, "dynamodb", "DynamoDB_20120810.CreateTable", ct, map[string]any{
		"TableName":            t,
		"AttributeDefinitions": []map[string]string{{"AttributeName": "id", "AttributeType": "S"}},
		"KeySchema":            []map[string]string{{"AttributeName": "id", "KeyType": "HASH"}},
		"BillingMode":          "PAY_PER_REQUEST",
	})
	if !call(r, err, "DynamoDB CreateTable") {
		return notEmulated("Floci refuses DynamoDB CreateTable")
	}
	r, err = c.jsonCall(ctx, "dynamodb", "DynamoDB_20120810.PutItem", ct, map[string]any{"TableName": t, "Item": map[string]any{"id": map[string]string{"S": "1"}, "v": map[string]string{"S": c.suffix}}})
	call(r, err, "DynamoDB PutItem")
	r, err = c.jsonCall(ctx, "dynamodb", "DynamoDB_20120810.GetItem", ct, map[string]any{"TableName": t, "Key": map[string]any{"id": map[string]string{"S": "1"}}})
	call(r, err, "DynamoDB GetItem")
	if strings.Contains(r.Body, c.suffix) {
		return realBackend("an item written to a table is read back by key")
	}
	return apiOnly("table created, but a written item was not read back")
}}

var snsProbe = Probe{Name: "sns", ResourceTypes: []string{"aws_sns_topic"}, Run: func(ctx context.Context, c *Client) Observation {
	topic, q := c.name("tp"), c.name("snsq")
	r, err := c.query(ctx, "sns", "2010-03-31", "CreateTopic", map[string]string{"Name": topic})
	if !call(r, err, "SNS CreateTopic") {
		return notEmulated("Floci refuses SNS CreateTopic")
	}
	arn := xmlBetween(r.Body, "TopicArn")
	r, err = c.query(ctx, "sqs", "2012-11-05", "CreateQueue", map[string]string{"QueueName": q})
	call(r, err, "SQS CreateQueue (for SNS)")
	r, err = c.query(ctx, "sns", "2010-03-31", "Subscribe", map[string]string{"TopicArn": arn, "Protocol": "sqs", "Endpoint": "arn:aws:sqs:us-east-1:000000000000:" + q})
	call(r, err, "SNS Subscribe")
	msg := "probe-" + c.suffix
	r, err = c.query(ctx, "sns", "2010-03-31", "Publish", map[string]string{"TopicArn": arn, "Message": msg})
	call(r, err, "SNS Publish")
	for i := 0; i < 5; i++ {
		r, err = c.query(ctx, "sqs", "2012-11-05", "ReceiveMessage", map[string]string{"QueueUrl": c.Endpoint + "/000000000000/" + q, "WaitTimeSeconds": "1"})
		call(r, err, "SQS ReceiveMessage (for SNS)")
		if strings.Contains(r.Body, msg) {
			return realBackend("a message published to a topic is delivered to a subscribed queue")
		}
	}
	return apiOnly("topic and subscription created, but a published message never reached the subscribed queue")
}}

func stubZip() []byte {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, _ := w.CreateHeader(&zip.FileHeader{Name: "index.py", Method: zip.Deflate})
	_, _ = f.Write([]byte("def handler(event, context):\n    return {\"probe\": \"ok\"}\n"))
	_ = w.Close()
	return buf.Bytes()
}

var lambdaProbe = Probe{Name: "lambda", ResourceTypes: []string{"aws_lambda_function"}, Run: func(ctx context.Context, c *Client) Observation {
	fn := c.name("fn")
	body := fmt.Sprintf(`{"FunctionName":%q,"Runtime":"python3.12","Role":"arn:aws:iam::000000000000:role/probe","Handler":"index.handler","Code":{"ZipFile":%q}}`,
		fn, base64.StdEncoding.EncodeToString(stubZip()))
	r, err := c.do(ctx, http.MethodPost, "/2015-03-31/functions", "lambda", []byte(body), map[string]string{"Content-Type": "application/json"})
	if !call(r, err, "Lambda CreateFunction") {
		return notEmulated("Floci refuses Lambda CreateFunction")
	}
	time.Sleep(2 * time.Second)
	r, err = c.do(ctx, http.MethodPost, "/2015-03-31/functions/"+fn+"/invocations", "lambda", []byte(`{}`), map[string]string{"Content-Type": "application/json"})
	if err != nil {
		panic("Lambda Invoke: " + err.Error())
	}
	if r.ok() && r.Header.Get("X-Amz-Function-Error") == "" && strings.Contains(r.Body, `"probe"`) {
		return realBackend("an invoked function runs its handler and returns its result")
	}
	return apiOnly("function created, but invoking it does not run its handler (Floci needs a Docker daemon it cannot reach in the lab)")
}}

// reach reports whether script succeeds from inside Floci's network namespace.
func (c *Client) reach(ctx context.Context, script string) bool {
	if c.Exec == nil {
		return false
	}
	return c.Exec(ctx, script) == nil
}

var rdsProbe = Probe{Name: "rds", ResourceTypes: []string{"aws_db_instance"}, Run: func(ctx context.Context, c *Client) Observation {
	id := c.name("db")
	r, err := c.query(ctx, "rds", "2014-10-31", "CreateDBInstance", map[string]string{
		"DBInstanceIdentifier": id, "DBInstanceClass": "db.t3.micro", "Engine": "postgres",
		"MasterUsername": "probe", "MasterUserPassword": "probe-pass-1", "AllocatedStorage": "20",
	})
	if !call(r, err, "RDS CreateDBInstance") {
		return notEmulated("Floci refuses RDS CreateDBInstance")
	}
	var addr, port string
	for i := 0; i < 30 && addr == ""; i++ {
		time.Sleep(2 * time.Second)
		r, err = c.query(ctx, "rds", "2014-10-31", "DescribeDBInstances", map[string]string{"DBInstanceIdentifier": id})
		call(r, err, "RDS DescribeDBInstances")
		if xmlBetween(r.Body, "DBInstanceStatus") == "available" {
			addr, port = xmlBetween(r.Body, "Address"), xmlBetween(r.Body, "Port")
		}
	}
	if addr == "" || port == "" {
		return apiOnly("database instance created but never reported an endpoint")
	}
	if c.reach(ctx, fmt.Sprintf("exec 3<>/dev/tcp/%s/%s", addr, port)) {
		return realBackend("the database instance's endpoint accepts a TCP connection")
	}
	return apiOnly("database instance reports available, but its endpoint accepts no connection: Floci starts no database container (no Docker daemon is reachable in the lab)")
}}

var elasticacheProbe = Probe{Name: "elasticache", ResourceTypes: []string{"aws_elasticache_replication_group"}, Run: func(ctx context.Context, c *Client) Observation {
	id := c.name("rg")
	r, err := c.query(ctx, "elasticache", "2015-02-02", "CreateReplicationGroup", map[string]string{
		"ReplicationGroupId": id, "ReplicationGroupDescription": "probe", "Engine": "redis", "CacheNodeType": "cache.t3.micro", "NumCacheClusters": "1",
	})
	if !call(r, err, "ElastiCache CreateReplicationGroup") {
		return notEmulated("Floci refuses ElastiCache CreateReplicationGroup")
	}
	var addr, port string
	for i := 0; i < 30 && addr == ""; i++ {
		time.Sleep(2 * time.Second)
		r, err = c.query(ctx, "elasticache", "2015-02-02", "DescribeReplicationGroups", map[string]string{"ReplicationGroupId": id})
		call(r, err, "ElastiCache DescribeReplicationGroups")
		if xmlBetween(r.Body, "Status") == "available" {
			addr, port = xmlBetween(r.Body, "Address"), xmlBetween(r.Body, "Port")
		}
	}
	if addr == "" || port == "" {
		return apiOnly("replication group created but never reported an endpoint")
	}
	ping := fmt.Sprintf(`exec 3<>/dev/tcp/%s/%s; printf 'PING\r\n' >&3; read -t 3 line <&3; case "$line" in +PONG*) exit 0;; *) exit 1;; esac`, addr, port)
	if c.reach(ctx, ping) {
		return realBackend("the cache endpoint answers PING with PONG")
	}
	return apiOnly("replication group reports available, but its endpoint does not answer PING: Floci starts no cache container (no Docker daemon is reachable in the lab)")
}}

// ---- control-plane services: the API answers; no traffic probe exists ----------------

func ec2(c *Client, ctx context.Context, action string, p map[string]string) (resp, error) {
	return c.query(ctx, "ec2", "2016-11-15", action, p)
}

// vpcAndSubnets creates a VPC and two subnets in distinct zones, returning their ids.
func vpcAndSubnets(ctx context.Context, c *Client) (vpc string, subnets [2]string) {
	r, err := ec2(c, ctx, "CreateVpc", map[string]string{"CidrBlock": "10.0.0.0/16"})
	call(r, err, "EC2 CreateVpc")
	vpc = xmlBetween(r.Body, "vpcId")
	for i, az := range []string{"us-east-1a", "us-east-1b"} {
		r, err = ec2(c, ctx, "CreateSubnet", map[string]string{"VpcId": vpc, "CidrBlock": fmt.Sprintf("10.0.%d.0/24", i+1), "AvailabilityZone": az})
		call(r, err, "EC2 CreateSubnet")
		subnets[i] = xmlBetween(r.Body, "subnetId")
	}
	return vpc, subnets
}

var ec2NetworkProbe = Probe{Name: "ec2-network", ResourceTypes: []string{
	"aws_vpc", "aws_subnet", "aws_internet_gateway", "aws_nat_gateway", "aws_route_table", "aws_default_route_table",
	"aws_security_group", "aws_network_acl", "aws_default_network_acl", "aws_eip",
}, Run: func(ctx context.Context, c *Client) Observation {
	vpc, subnets := vpcAndSubnets(ctx, c)
	for _, step := range []struct {
		action string
		params map[string]string
	}{
		{"CreateInternetGateway", nil},
		{"CreateRouteTable", map[string]string{"VpcId": vpc}},
		{"CreateSecurityGroup", map[string]string{"GroupName": c.name("sg"), "GroupDescription": "probe", "VpcId": vpc}},
		{"CreateNetworkAcl", map[string]string{"VpcId": vpc}},
		{"DescribeRouteTables", map[string]string{"Filter.1.Name": "vpc-id", "Filter.1.Value.1": vpc}},
		{"DescribeNetworkAcls", map[string]string{"Filter.1.Name": "vpc-id", "Filter.1.Value.1": vpc}},
	} {
		r, err := ec2(c, ctx, step.action, step.params)
		if !call(r, err, "EC2 "+step.action) {
			return notEmulated("Floci refuses EC2 " + step.action)
		}
	}
	r, err := ec2(c, ctx, "AllocateAddress", map[string]string{"Domain": "vpc"})
	if !call(r, err, "EC2 AllocateAddress") {
		return notEmulated("Floci refuses EC2 AllocateAddress")
	}
	r, err = ec2(c, ctx, "CreateNatGateway", map[string]string{"SubnetId": subnets[0], "AllocationId": xmlBetween(r.Body, "allocationId")})
	if !call(r, err, "EC2 CreateNatGateway") {
		return notEmulated("Floci refuses EC2 CreateNatGateway")
	}
	return apiOnly("VPCs, subnets, gateways, route tables, security groups, network ACLs and addresses are accepted and stored; no probe shows packets being routed or filtered, so none is treated as enforced")
}}

var ec2InstanceProbe = Probe{Name: "ec2-instance", ResourceTypes: []string{"aws_instance"}, Run: func(ctx context.Context, c *Client) Observation {
	return controlPlane("EC2 RunInstances", func() (resp, error) {
		return ec2(c, ctx, "RunInstances", map[string]string{"ImageId": "ami-12345678", "MinCount": "1", "MaxCount": "1", "InstanceType": "t3.micro"})
	})
}}

var elbProbe = Probe{Name: "elbv2", ResourceTypes: []string{"aws_lb"}, Run: func(ctx context.Context, c *Client) Observation {
	return controlPlane("ELBv2 CreateLoadBalancer", func() (resp, error) {
		return c.query(ctx, "elasticloadbalancing", "2015-12-01", "CreateLoadBalancer", map[string]string{"Name": c.name("lb"), "Type": "application"})
	})
}}

var route53Probe = Probe{Name: "route53", ResourceTypes: []string{"aws_route53_record"}, Run: func(ctx context.Context, c *Client) Observation {
	return controlPlane("Route 53 CreateHostedZone", func() (resp, error) {
		x := `<CreateHostedZoneRequest xmlns="https://route53.amazonaws.com/doc/2013-04-01/"><Name>` + c.suffix + `.probe.local</Name><CallerReference>` + c.suffix + `</CallerReference></CreateHostedZoneRequest>`
		return c.do(ctx, http.MethodPost, "/2013-04-01/hostedzone", "route53", []byte(x), map[string]string{"Content-Type": "application/xml"})
	})
}}

var iamProbe = Probe{Name: "iam", ResourceTypes: []string{"aws_iam_role"}, Run: func(ctx context.Context, c *Client) Observation {
	return controlPlane("IAM CreateRole", func() (resp, error) {
		return c.query(ctx, "iam", "2010-05-08", "CreateRole", map[string]string{"RoleName": c.name("role"), "AssumeRolePolicyDocument": `{"Version":"2012-10-17","Statement":[]}`})
	})
}}

var eksProbe = Probe{Name: "eks", ResourceTypes: []string{"aws_eks_cluster"}, Run: func(ctx context.Context, c *Client) Observation {
	_, subnets := vpcAndSubnets(ctx, c)
	return controlPlane("EKS CreateCluster", func() (resp, error) {
		b := fmt.Sprintf(`{"name":%q,"roleArn":"arn:aws:iam::000000000000:role/probe","resourcesVpcConfig":{"subnetIds":[%q,%q]}}`, c.name("k"), subnets[0], subnets[1])
		return c.do(ctx, http.MethodPost, "/clusters", "eks", []byte(b), map[string]string{"Content-Type": "application/json"})
	})
}}

var wafProbe = Probe{Name: "wafv2", ResourceTypes: []string{"aws_wafv2_web_acl"}, Run: func(ctx context.Context, c *Client) Observation {
	return controlPlane("WAFv2 CreateWebACL", func() (resp, error) {
		return c.jsonCall(ctx, "wafv2", "AWSWAF_20190729.CreateWebACL", "application/x-amz-json-1.1", map[string]any{
			"Name": c.name("acl"), "Scope": "REGIONAL", "DefaultAction": map[string]any{"Allow": map[string]any{}},
			"VisibilityConfig": map[string]any{"SampledRequestsEnabled": true, "CloudWatchMetricsEnabled": true, "MetricName": "probe"},
		})
	})
}}

var dbSubnetGroupProbe = Probe{Name: "rds-subnet-group", ResourceTypes: []string{"aws_db_subnet_group"}, Run: func(ctx context.Context, c *Client) Observation {
	_, subnets := vpcAndSubnets(ctx, c)
	return controlPlane("RDS CreateDBSubnetGroup", func() (resp, error) {
		return c.query(ctx, "rds", "2014-10-31", "CreateDBSubnetGroup", map[string]string{
			"DBSubnetGroupName": c.name("dsg"), "DBSubnetGroupDescription": "probe",
			"SubnetIds.SubnetIdentifier.1": subnets[0], "SubnetIds.SubnetIdentifier.2": subnets[1],
		})
	})
}}

var elasticacheSubnetGroupProbe = Probe{Name: "elasticache-subnet-group", ResourceTypes: []string{"aws_elasticache_subnet_group"}, Run: func(ctx context.Context, c *Client) Observation {
	_, subnets := vpcAndSubnets(ctx, c)
	return controlPlane("ElastiCache CreateCacheSubnetGroup", func() (resp, error) {
		return c.query(ctx, "elasticache", "2015-02-02", "CreateCacheSubnetGroup", map[string]string{
			"CacheSubnetGroupName": c.name("csg"), "CacheSubnetGroupDescription": "probe",
			"SubnetIds.SubnetIdentifier.1": subnets[0], "SubnetIds.SubnetIdentifier.2": subnets[1],
		})
	})
}}
