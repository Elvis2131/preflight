package server_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"preflight/core"
	"preflight/server"
)

// ruleFiles is an instance and a database in two subnets, with a network ACL on the database's subnet.
const ruleFiles = `
resource "aws_vpc" "v" { cidr_block = "10.0.0.0/16" }
resource "aws_subnet" "a" {
  vpc_id            = aws_vpc.v.id
  cidr_block        = "10.0.1.0/24"
  availability_zone = "eu-west-1a"
}
resource "aws_subnet" "b" {
  vpc_id            = aws_vpc.v.id
  cidr_block        = "10.0.2.0/24"
  availability_zone = "eu-west-1b"
}
resource "aws_route53_record" "r" {
  zone_id = "Z1"
  name    = "x.example.com"
  type    = "A"
}
resource "aws_network_acl" "n" {
  vpc_id     = aws_vpc.v.id
  subnet_ids = [aws_subnet.b.id]
  ingress {
    rule_no    = "100"
    action     = "allow"
    protocol   = -1
    from_port  = 0
    to_port    = 0
    cidr_block = "0.0.0.0/0"
  }
  egress {
    rule_no    = 100
    action     = "allow"
    protocol   = "all"
    from_port  = 0
    to_port    = 0
    cidr_block = "0.0.0.0/0"
  }
}
%s
resource "aws_security_group" "app" {
  vpc_id = aws_vpc.v.id
  egress {
    from_port   = 0
    to_port     = 0
    protocol    = -1
    cidr_blocks = ["0.0.0.0/0"]
  }
}
resource "aws_security_group" "db" {
  vpc_id = aws_vpc.v.id
  ingress {
    from_port       = "5432"
    to_port         = "5432"
    protocol        = %s
    security_groups = [aws_security_group.app.id]
  }
}
resource "aws_instance" "app" {
  ami                    = "ami-1"
  instance_type          = "t3.micro"
  subnet_id              = aws_subnet.a.id
  vpc_security_group_ids = [aws_security_group.app.id]
}
resource "aws_db_subnet_group" "g" { subnet_ids = [aws_subnet.b.id] }
resource "aws_db_instance" "db" {
  engine                 = "postgres"
  instance_class         = "db.t3.micro"
  db_subnet_group_name   = aws_db_subnet_group.g.name
  vpc_security_group_ids = [aws_security_group.db.id]
}
`

const denyRule = `resource "aws_network_acl_rule" "deny" {
  network_acl_id = aws_network_acl.n.id
  rule_number    = %s
  egress         = %s
  protocol       = %s
  rule_action    = %q
  cidr_block     = "0.0.0.0/0"
  from_port      = %s
  to_port        = %s
}`

// Terraform takes the same rule in several spellings, and AWS makes the same rule of each. The answer must not depend on
// which one the files use.
func TestTrace_TerraformRulesInEverySpelling(t *testing.T) {
	ask := asksTerraform(t)
	deny := func(number, egress, protocol, action, port string) string {
		return fmt.Sprintf(denyRule, number, egress, protocol, action, port, port)
	}
	for _, tc := range []struct{ name, acl, protocol, want, says string }{
		{"tcp", "", `"tcp"`, "works", ""},
		{"6 as text", "", `"6"`, "works", ""},
		{"6", "", `6`, "works", ""},
		{"TCP", "", `"TCP"`, "works", ""},
		{"-1", "", `-1`, "works", ""},
		{"another protocol", "", `"udp"`, "blocked", "no inbound security group rule"},
		{"unknown protocol", "", `"foo"`, "could not check", `"foo"`},
		{"denied by 6", deny("10", "false", "6", "deny", "5432"), `"tcp"`, "blocked", "rule 10 denies"},
		{"denied by \"6\"", deny(`"10"`, "false", `"6"`, "deny", `"5432"`), `"tcp"`, "blocked", "rule 10 denies"},
		{"denied by -1", deny("10", "false", "-1", "DENY", "0"), `"tcp"`, "blocked", "rule 10 denies"},
		{"denied on the way back", deny("10", `"true"`, "-1", "deny", "0"), `"tcp"`, "blocked", "rule 10 denies"},
		{"denied after it was allowed", deny(`"200"`, "false", "-1", "deny", "0"), `"tcp"`, "works", ""},
		{"an action nobody knows", deny("10", "false", "-1", "block", "0"), `"tcp"`, "could not check", "allow or deny"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ask(t, fmt.Sprintf(ruleFiles, tc.acl, tc.protocol), tc.want, tc.says)
		})
	}
}

// asksTerraform assesses the files and asks whether the instance reaches the database.
func asksTerraform(t *testing.T) func(t *testing.T, files, want, says string) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return func(t *testing.T, files, want, says string) {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(files), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := server.Assess(store, server.AssessRequest{SessionID: t.Name(), BundleDir: dir, WorkloadPath: "../golden/workload.yaml"}); err != nil {
			t.Fatal(err)
		}
		tr, err := server.Trace(store, server.TraceRequest{SessionID: t.Name(), VersionNumber: 1, Source: "aws_instance.app", Destination: "aws_db_instance.db", Protocol: "tcp", Port: 5432})
		if err != nil {
			t.Fatal(err)
		}
		last := tr.Steps[len(tr.Steps)-1]
		got := "blocked"
		if tr.Allowed {
			got = "works"
		} else if last.Decision == core.TraceNotAssessable {
			got = "could not check"
		}
		if got != want || !strings.Contains(last.Reason, says) {
			t.Errorf("%s (%s), want %s, saying %q", got, last.Reason, want, says)
		}
	}
}

// Terraform has several resources for the rules of a security group, and one rule can name several sources. "Using
// aws_vpc_security_group_egress_rule and aws_vpc_security_group_ingress_rule resources is the current best practice"
// (AWS provider documentation, vpc_security_group_ingress_rule, fetched 2026-12-25). A rule Preflight does not read must
// not turn a connection that works into a blocked one.
func TestTrace_TerraformSecurityGroupRulesInEveryShape(t *testing.T) {
	ask := asksTerraform(t)
	base := fmt.Sprintf(ruleFiles, "", `"tcp"`)
	const ingress = `  ingress {
    from_port       = "5432"
    to_port         = "5432"
    protocol        = "tcp"
    security_groups = [aws_security_group.app.id]
  }
`
	const egress = `  egress {
    from_port   = 0
    to_port     = 0
    protocol    = -1
    cidr_blocks = ["0.0.0.0/0"]
  }
`
	swap := func(old, with, more string) string {
		if strings.Count(base, old) != 1 {
			t.Fatalf("the files hold %d times:\n%s", strings.Count(base, old), old)
		}
		return strings.Replace(base, old, with, 1) + more
	}
	const other = "resource \"aws_security_group\" \"other\" { vpc_id = aws_vpc.v.id }\n"
	rule := func(kind, group, rest string) string {
		return fmt.Sprintf("resource \"aws_vpc_security_group_%s_rule\" \"r\" {\n  security_group_id = aws_security_group.%s.id\n  %s\n}\n", kind, group, rest)
	}
	const port = "from_port = 5432\n  to_port = 5432\n  ip_protocol = \"tcp\"\n  "
	for _, tc := range []struct{ name, files, want, says string }{
		{"inbound rule resource, from a group", swap(ingress, "", rule("ingress", "db", port+"referenced_security_group_id = aws_security_group.app.id")), "works", ""},
		{"inbound rule resource, from a range", swap(ingress, "", rule("ingress", "db", port+`cidr_ipv4 = "10.0.0.0/16"`)), "works", ""},
		{"inbound rule resource, from another range", swap(ingress, "", rule("ingress", "db", port+`cidr_ipv4 = "10.0.9.0/24"`)), "blocked", "no inbound security group rule"},
		{"outbound rule resource", swap(egress, "", rule("egress", "app", "ip_protocol = -1\n  cidr_ipv4 = \"0.0.0.0/0\"")), "works", ""},
		{"inbound rule resource, from a prefix list", swap(ingress, "", rule("ingress", "db", port+`prefix_list_id = "pl-1"`)), "could not check", "prefix_list_id"},
		{"rule resource that may not exist", swap(ingress, "", rule("ingress", "db", "count = var.open ? 1 : 0\n  "+port+`cidr_ipv4 = "10.0.0.0/16"`)), "could not check", "count"},
		{"rule resource of a group nobody can name", swap(ingress, ingress, strings.Replace(rule("ingress", "db", port+`cidr_ipv4 = "10.0.0.0/16"`), "aws_security_group.db.id", "var.group", 1)), "could not check", "could not be read"},
		{"two groups in one rule", swap("security_groups = [aws_security_group.app.id]", "security_groups = [aws_security_group.other.id, aws_security_group.app.id]", other), "works", ""},
		{"a group and a range in one rule", swap("security_groups = [aws_security_group.app.id]", "security_groups = [aws_security_group.other.id]\n    cidr_blocks = [\"10.0.0.0/16\"]", other), "works", ""},
		{"the group itself", swap("security_groups = [aws_security_group.app.id]", "self = true", ""), "blocked", "no inbound security group rule"},
		{"self = false and empty lists say nothing", swap("security_groups = [aws_security_group.app.id]", "security_groups = [aws_security_group.app.id]\n    self = false\n    ipv6_cidr_blocks = []\n    prefix_list_ids = []", ""), "works", ""},
		{"rules as a list", swap(egress, "  egress = [{ from_port = 0, to_port = 0, protocol = \"-1\", cidr_blocks = [\"0.0.0.0/0\"] }]\n", ""), "could not check", "egress"},
	} {
		t.Run(tc.name, func(t *testing.T) { ask(t, tc.files, tc.want, tc.says) })
	}
	t.Run("network ACL rules as a list", func(t *testing.T) {
		files := swap(`  egress {
    rule_no    = 100
    action     = "allow"
    protocol   = "all"
    from_port  = 0
    to_port    = 0
    cidr_block = "0.0.0.0/0"
  }
`, "  egress = [{ rule_no = 100, action = \"allow\", protocol = \"-1\", from_port = 0, to_port = 0, cidr_block = \"0.0.0.0/0\" }]\n", "")
		ask(t, files, "could not check", "egress")
	})
}
