package ingest

import (
	"reflect"
	"testing"

	"preflight/core"
	awsprovider "preflight/providers/aws"
)

// An exported design gets its canvas IDs back on re-ingest. A fact that names another component must follow the
// new name, or a peered VPC would read as isolated and an allowed security group as a stranger: both are denies.
func TestIngest_AnnotationsRenameTheComponentsFactsRefer(t *testing.T) {
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	main := `
resource "aws_vpc" "a" { cidr_block = "10.1.0.0/16" }
resource "aws_vpc" "b" { cidr_block = "10.2.0.0/16" }
resource "aws_vpc_peering_connection" "p" {
  vpc_id      = aws_vpc.a.id
  peer_vpc_id = aws_vpc.b.id
}
resource "aws_security_group" "web" { vpc_id = aws_vpc.a.id }
resource "aws_security_group" "db" {
  vpc_id = aws_vpc.a.id
  ingress {
    protocol        = "tcp"
    from_port       = 5432
    to_port         = 5432
    security_groups = [aws_security_group.web.id]
  }
}
resource "aws_lb" "l" { internal = false }
resource "aws_db_instance" "d" { engine = "postgres" }
`
	annotations := `locals {
  preflight = {
    schema = "preflight-bundle/1"
    nodes = {
      "aws_vpc.a"              = { id = "vpc-left", type = "network_boundary", label = "", design = {} }
      "aws_vpc.b"              = { id = "vpc-right", type = "network_boundary", label = "", design = {} }
      "aws_security_group.web" = { id = "sg-web", type = "network_boundary", label = "", design = {} }
    }
    edges = []
  }
}
`
	facts := func(files map[string]string, id, attr, field string) []string {
		res, err := Ingest(writeBundle(t, files), reg, 1)
		if err != nil || res.IR == nil {
			t.Fatalf("Ingest: %v, %+v", err, res.Insufficient)
		}
		for _, n := range res.IR.Nodes {
			if n.ID != id {
				continue
			}
			entries, _ := n.RawAttributes[attr].([]map[string]any)
			var out []string
			for _, e := range entries {
				v, _ := e[field].(string)
				out = append(out, v)
			}
			return out
		}
		t.Fatalf("no component %s", id)
		return nil
	}
	plain, annotated := map[string]string{"main.tf": main}, map[string]string{"main.tf": main, "preflight.tf": annotations}
	for _, c := range []struct {
		name            string
		files           map[string]string
		id, attr, field string
		want            []string
	}{
		{"peer VPC, no annotations", plain, "aws_vpc.a", core.UnmodelledLinksAttr, "peer", []string{"aws_vpc.b"}},
		{"peer VPC, renamed", annotated, "vpc-left", core.UnmodelledLinksAttr, "peer", []string{"vpc-right"}},
		{"peer VPC, the other side", annotated, "vpc-right", core.UnmodelledLinksAttr, "peer", []string{"vpc-left"}},
		{"source security group, no annotations", plain, "aws_security_group.db", "security_group_rules", "source_security_group", []string{"aws_security_group.web"}},
		{"source security group, renamed", annotated, "aws_security_group.db", "security_group_rules", "source_security_group", []string{"sg-web"}},
	} {
		if got := facts(c.files, c.id, c.attr, c.field); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
