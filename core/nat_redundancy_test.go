package core_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/ingest"
	"preflight/providers/aws"
	"preflight/tests/openservices"
)

// The NAT gateway check must read the design, not the names of the reference architecture. Amazon VPC User
// Guide, "NAT gateway basics": "If you have resources in multiple Availability Zones and they share one NAT
// gateway, and if the NAT gateway's Availability Zone is down, resources in the other Availability Zones lose
// internet access." (docs.aws.amazon.com/vpc/latest/userguide/nat-gateway-basics.html, fetched 2026-12-25)

// natIR ingests a reference design after changing its text.
func natIR(t *testing.T, bundle string, change *strings.Replacer) *core.IR {
	t.Helper()
	dir := t.TempDir()
	files, err := filepath.Glob(filepath.Join("..", "golden", bundle, "*.tf"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no Terraform in golden/%s: %v", bundle, err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(f)), []byte(change.Replace(string(b))), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reg, err := aws.Load()
	if err != nil {
		t.Fatal(err)
	}
	res, err := ingest.Ingest(dir, reg, 1)
	if err != nil {
		t.Fatal(err)
	}
	return res.IR
}

func natFinding(t *testing.T, ir *core.IR) core.Finding {
	t.Helper()
	f := findingByIDIn(t, openservices.BuildFindings(ir, core.Workload{}), "finding.compliance.nat-gateway-redundancy")
	if err := f.Validate(); err != nil {
		t.Errorf("the finding does not match its schema: %v", err)
	}
	// The compliance catalogue asks the same question, so it must give the same answer.
	for _, r := range core.BuildCISAWSCatalog(ir, core.Workload{}) {
		if r.ControlID != "cis_aws.nat_gateway_redundancy" {
			continue
		}
		want := string(r.Result.Status)
		if got, _ := f.Outcome.Value.(string); got != want && (f.Outcome.State != core.AssessmentStateNotAssessable || want != "not_assessable") {
			t.Errorf("the finding says %q and the compliance control says %q", f.Outcome.Value, want)
		}
	}
	return f
}

func TestNATRedundancy_DoesNotDependOnSubnetOrGatewayNames(t *testing.T) {
	renamed := strings.NewReplacer("public_", "edge_", "nat_a", "out_1", "nat_b", "out_2", "nat_c", "out_3", "private_", "inner_")
	if got := natFinding(t, natIR(t, "aws", renamed)); got.Outcome.Value != "satisfied" {
		t.Errorf("renamed reference design: %+v, want satisfied", got.Outcome)
	}
	got := natFinding(t, natIR(t, "aws-broken", renamed))
	if got.Outcome.Value != "unsatisfied" {
		t.Fatalf("renamed broken design: %+v, want unsatisfied", got.Outcome)
	}
	for _, want := range []string{"aws_subnet.inner_b (eu-west-1b)", "aws_subnet.inner_c (eu-west-1c)", "aws_nat_gateway.out_1 in eu-west-1a"} {
		if !strings.Contains(got.Evidence[0].Description, want) {
			t.Errorf("evidence %q does not name %s", got.Evidence[0].Description, want)
		}
	}
	if want := []string{"aws_subnet.inner_a", "aws_subnet.inner_b", "aws_subnet.inner_c"}; !slices.Equal(got.Dimensions.AffectedComponents, want) {
		t.Errorf("affected components %v, want the subnets that use a NAT gateway %v", got.Dimensions.AffectedComponents, want)
	}
}

// A gateway in every zone is worth nothing while the routes still lead to one of them.
func TestNATRedundancy_GatewaysNobodyRoutesTo_AreNotRedundancy(t *testing.T) {
	oneRoute := strings.NewReplacer("nat_gateway_id = aws_nat_gateway.nat_b.id", "nat_gateway_id = aws_nat_gateway.nat_a.id",
		"nat_gateway_id = aws_nat_gateway.nat_c.id", "nat_gateway_id = aws_nat_gateway.nat_a.id")
	if got := natFinding(t, natIR(t, "aws", oneRoute)); got.Outcome.Value != "unsatisfied" {
		t.Errorf("got %+v, want unsatisfied: every private subnet still uses the gateway in one zone", got.Outcome)
	}
}

// Subnets that reach the internet through an internet gateway do not need a NAT gateway.
func TestNATRedundancy_NoSubnetUsesOne_NothingToCheck(t *testing.T) {
	none := strings.NewReplacer("nat_gateway_id = aws_nat_gateway.nat_a.id", "gateway_id = aws_internet_gateway.payments.id",
		"nat_gateway_id = aws_nat_gateway.nat_b.id", "gateway_id = aws_internet_gateway.payments.id",
		"nat_gateway_id = aws_nat_gateway.nat_c.id", "gateway_id = aws_internet_gateway.payments.id")
	got := natFinding(t, natIR(t, "aws", none))
	if got.Outcome.State != core.AssessmentStateNotAssessable || !strings.Contains(got.Outcome.Reason, "nothing to check") {
		t.Errorf("got %+v, want not_assessable because no subnet uses a NAT gateway", got.Outcome)
	}
}

// A private NAT gateway gives no internet access, so there is none to lose with its zone.
func TestNATRedundancy_PrivateGatewaysAreNotInternetAccess(t *testing.T) {
	var change []string
	for _, nat := range []string{"nat_a", "nat_b", "nat_c"} {
		block := "resource \"aws_nat_gateway\" \"" + nat + "\" {"
		change = append(change, block, block+"\n  connectivity_type = \"private\"")
	}
	got := natFinding(t, natIR(t, "aws-broken", strings.NewReplacer(change...)))
	if got.Outcome.State != core.AssessmentStateNotAssessable || !strings.Contains(got.Outcome.Reason, "nothing to check") {
		t.Errorf("got %+v, want not_assessable because no subnet reaches the internet through a NAT gateway", got.Outcome)
	}
}

func TestNATRedundancy_WhatTheDesignDoesNotSettle_IsNotAssessable(t *testing.T) {
	for name, c := range map[string]struct {
		change *strings.Replacer
		want   string
	}{
		"a subnet with no zone": {
			strings.NewReplacer("cidr_block        = \"10.0.11.0/24\"\n  availability_zone = local.az_b", "cidr_block        = \"10.0.11.0/24\""),
			"no zone is stated for aws_subnet.private_b",
		},
		"a gateway with no subnet": {
			strings.NewReplacer("  subnet_id     = aws_subnet.public_b.id\n", ""),
			"aws_nat_gateway.nat_b",
		},
		"a gateway the design may not create": {
			strings.NewReplacer("resource \"aws_nat_gateway\" \"nat_b\" {", "resource \"aws_nat_gateway\" \"nat_b\" {\n  count = var.nat ? 1 : 0"),
			"whether the design creates it is not known",
		},
		"a gateway whose type cannot be read": {
			strings.NewReplacer("resource \"aws_nat_gateway\" \"nat_b\" {", "resource \"aws_nat_gateway\" \"nat_b\" {\n  connectivity_type = var.kind"),
			"whether aws_nat_gateway.nat_b leads to the internet could not be read",
		},
		"a route that could not be read": {
			strings.NewReplacer("nat_gateway_id = aws_nat_gateway.nat_b.id", "nat_gateway_id = var.the_gateway"),
			"a route in aws_route_table.private_b could not be read",
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := natFinding(t, natIR(t, "aws", c.change))
			if got.Outcome.State != core.AssessmentStateNotAssessable || !strings.Contains(got.Outcome.Reason, c.want) {
				t.Errorf("got %+v, want not_assessable naming %q", got.Outcome, c.want)
			}
		})
	}
}

// A route to part of the internet is lost with its gateway too, whatever the default route does.
func TestNATRedundancy_EveryRouteThroughAGatewayCounts(t *testing.T) {
	const own = "    nat_gateway_id = aws_nat_gateway.nat_b.id\n  }"
	through := func(cidr string) string {
		return "\n  route {\n    cidr_block     = \"" + cidr + "\"\n    nat_gateway_id = aws_nat_gateway.nat_a.id\n  }"
	}
	for name, c := range map[string]struct {
		change *strings.Replacer
		want   string
	}{
		"part of the internet through another zone": {strings.NewReplacer(own, own+through("203.0.113.0/24")), "unsatisfied"},
		"a private range through another zone":      {strings.NewReplacer(own, own+through("10.20.0.0/16")), "satisfied"},
	} {
		t.Run(name, func(t *testing.T) {
			got := natFinding(t, natIR(t, "aws", c.change))
			if got.Outcome.Value != c.want {
				t.Errorf("got %+v, want %s", got.Outcome, c.want)
			}
			if c.want == "unsatisfied" && !strings.Contains(got.Evidence[0].Description, "aws_subnet.private_b (eu-west-1b) uses aws_nat_gateway.nat_a in eu-west-1a") {
				t.Errorf("evidence %q does not name the gateway in the other zone", got.Evidence[0].Description)
			}
		})
	}
}
