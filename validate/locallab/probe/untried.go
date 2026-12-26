package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Untried is a probe for every resource type the generator writes that nobody has created in the local AWS yet
// (untried_locally in providers/aws). They stand apart from All because nothing is recorded for them: what they find is
// a finding to read, not a promise to keep. When a run shows that a type works, move its probe to All, record it, and take
// its untried_locally entry away.
//
// The calls and their parameters are those of the API references (checked 2026-12-26): Elastic Load Balancing 2015-12-01
// (CreateTargetGroup, CreateListener, RegisterTargets), Amazon RDS 2014-10-31 (CreateDBCluster, CreateDBInstance), IAM
// 2010-05-08 (CreateInstanceProfile, AddRoleToInstanceProfile), Lambda 2015-03-31 (AddPermission).
func Untried() []Probe {
	return []Probe{
		auroraClusterProbe, auroraInstanceProbe, instanceProfileProbe,
		targetGroupProbe, listenerProbe, attachmentProbe, lambdaPermissionProbe,
	}
}

func elb(c *Client, ctx context.Context, action string, p map[string]string) (resp, error) {
	return c.query(ctx, "elasticloadbalancing", "2015-12-01", action, p)
}

func rds(c *Client, ctx context.Context, action string, p map[string]string) (resp, error) {
	return c.query(ctx, "rds", "2014-10-31", action, p)
}

func (c *Client) createCluster(ctx context.Context, id string) (resp, error) {
	return rds(c, ctx, "CreateDBCluster", map[string]string{
		"DBClusterIdentifier": id, "Engine": "aurora-postgresql", "MasterUsername": "probe", "MasterUserPassword": "probe-pass-1",
	})
}

var auroraClusterProbe = Probe{Name: "aurora-cluster", ResourceTypes: []string{"aws_rds_cluster"}, Run: func(ctx context.Context, c *Client) Observation {
	return controlPlane("RDS CreateDBCluster", func() (resp, error) { return c.createCluster(ctx, c.name("cl")) })
}}

var auroraInstanceProbe = Probe{Name: "aurora-instance", ResourceTypes: []string{"aws_rds_cluster_instance"}, Run: func(ctx context.Context, c *Client) Observation {
	cluster := c.name("cli")
	r, err := c.createCluster(ctx, cluster)
	if !call(r, err, "RDS CreateDBCluster") {
		return notEmulated("Floci refuses RDS CreateDBCluster, so there is no cluster to put an instance in")
	}
	return controlPlane("RDS CreateDBInstance in a cluster", func() (resp, error) {
		return rds(c, ctx, "CreateDBInstance", map[string]string{
			"DBInstanceIdentifier": c.name("ci"), "DBClusterIdentifier": cluster, "DBInstanceClass": "db.t3.medium", "Engine": "aurora-postgresql",
		})
	})
}}

var instanceProfileProbe = Probe{Name: "instance-profile", ResourceTypes: []string{"aws_iam_instance_profile"}, Run: func(ctx context.Context, c *Client) Observation {
	iam := func(action string, p map[string]string) (resp, error) {
		return c.query(ctx, "iam", "2010-05-08", action, p)
	}
	role, profile := c.name("prole"), c.name("prof")
	r, err := iam("CreateRole", map[string]string{"RoleName": role, "AssumeRolePolicyDocument": `{"Version":"2012-10-17","Statement":[]}`})
	call(r, err, "IAM CreateRole (for a profile)")
	r, err = iam("CreateInstanceProfile", map[string]string{"InstanceProfileName": profile})
	if !call(r, err, "IAM CreateInstanceProfile") {
		return notEmulated("Floci refuses IAM CreateInstanceProfile")
	}
	return controlPlane("IAM AddRoleToInstanceProfile", func() (resp, error) {
		return iam("AddRoleToInstanceProfile", map[string]string{"InstanceProfileName": profile, "RoleName": role})
	})
}}

// targetGroup creates a target group for instances, and returns its ARN. Without an ARN there is nothing to go on with.
func (c *Client) targetGroup(ctx context.Context, base string) (arn string, ok bool) {
	vpc, _ := vpcAndSubnets(ctx, c)
	r, err := elb(c, ctx, "CreateTargetGroup", map[string]string{"Name": c.name(base), "Protocol": "HTTP", "Port": "80", "VpcId": vpc, "TargetType": "instance"})
	if !call(r, err, "ELBv2 CreateTargetGroup") {
		return "", false
	}
	if arn = xmlBetween(r.Body, "TargetGroupArn"); arn == "" {
		panic("ELBv2 CreateTargetGroup: the answer has no TargetGroupArn: " + truncate(r.Body, 200))
	}
	return arn, true
}

const noTargetGroup = "Floci refuses ELBv2 CreateTargetGroup"

var targetGroupProbe = Probe{Name: "target-group", ResourceTypes: []string{"aws_lb_target_group"}, Run: func(ctx context.Context, c *Client) Observation {
	if _, ok := c.targetGroup(ctx, "tg"); !ok {
		return notEmulated(noTargetGroup)
	}
	return apiOnly("ELBv2 CreateTargetGroup is accepted and stored; no probe shows real traffic through it, so it is api_only")
}}

var listenerProbe = Probe{Name: "listener", ResourceTypes: []string{"aws_lb_listener"}, Run: func(ctx context.Context, c *Client) Observation {
	group, ok := c.targetGroup(ctx, "tgl")
	if !ok {
		return notEmulated(noTargetGroup + ", so a listener has nowhere to send requests")
	}
	r, err := elb(c, ctx, "CreateLoadBalancer", map[string]string{"Name": c.name("lbl"), "Type": "application"})
	call(r, err, "ELBv2 CreateLoadBalancer (for a listener)")
	lb := xmlBetween(r.Body, "LoadBalancerArn")
	return controlPlane("ELBv2 CreateListener", func() (resp, error) {
		return elb(c, ctx, "CreateListener", map[string]string{
			"LoadBalancerArn": lb, "Protocol": "HTTP", "Port": "80",
			"DefaultActions.member.1.Type": "forward", "DefaultActions.member.1.TargetGroupArn": group,
		})
	})
}}

var attachmentProbe = Probe{Name: "target-attachment", ResourceTypes: []string{"aws_lb_target_group_attachment"}, Run: func(ctx context.Context, c *Client) Observation {
	group, ok := c.targetGroup(ctx, "tga")
	if !ok {
		return notEmulated(noTargetGroup + ", so there is nothing to attach a target to")
	}
	r, err := ec2(c, ctx, "RunInstances", map[string]string{"ImageId": "ami-12345678", "MinCount": "1", "MaxCount": "1", "InstanceType": "t3.micro"})
	call(r, err, "EC2 RunInstances (for a target)")
	instance := xmlBetween(r.Body, "instanceId")
	if instance == "" {
		panic("EC2 RunInstances: the answer has no instanceId: " + truncate(r.Body, 200))
	}
	return controlPlane("ELBv2 RegisterTargets", func() (resp, error) {
		return elb(c, ctx, "RegisterTargets", map[string]string{"TargetGroupArn": group, "Targets.member.1.Id": instance, "Targets.member.1.Port": "80"})
	})
}}

var lambdaPermissionProbe = Probe{Name: "lambda-permission", ResourceTypes: []string{"aws_lambda_permission"}, Run: func(ctx context.Context, c *Client) Observation {
	fn := c.name("fnp")
	post := func(path string, v any) (resp, error) {
		b, err := json.Marshal(v)
		if err != nil {
			return resp{}, err
		}
		return c.do(ctx, http.MethodPost, path, "lambda", b, map[string]string{"Content-Type": "application/json"})
	}
	r, err := post("/2015-03-31/functions", map[string]any{
		"FunctionName": fn, "Runtime": "python3.12", "Role": "arn:aws:iam::000000000000:role/probe", "Handler": "index.handler", "Code": map[string]any{"ZipFile": stubZip()},
	})
	call(r, err, "Lambda CreateFunction (for a permission)")
	time.Sleep(2 * time.Second)
	return controlPlane("Lambda AddPermission", func() (resp, error) {
		return post("/2015-03-31/functions/"+fn+"/policy", map[string]any{
			"StatementId": "probe", "Action": "lambda:InvokeFunction", "Principal": "elasticloadbalancing.amazonaws.com",
			"SourceArn": fmt.Sprintf("arn:aws:elasticloadbalancing:us-east-1:000000000000:targetgroup/%s/0123456789abcdef", c.name("tgp")),
		})
	})
}}
