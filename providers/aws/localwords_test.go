package aws_test

import (
	"strings"
	"testing"

	awsprovider "preflight/providers/aws"
)

func TestArgumentWords_AreSentences_WithoutTerraformNames(t *testing.T) {
	w, err := awsprovider.LoadArgumentWords()
	if err != nil {
		t.Fatal(err)
	}
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	check := func(where, s string) {
		if s == "" || !strings.HasSuffix(s, ".") || strings.Contains(s, "_") {
			t.Errorf("%s: %q; want a sentence without a Terraform name", where, s)
		}
	}
	for arg, word := range w.Arguments {
		check(arg, word.Missing)
		check(arg, word.Todo)
		for typ := range word.For {
			if _, ok := registry[typ]; !ok {
				t.Errorf("%s: %s is no type Preflight knows", arg, typ)
			}
			check(arg+" of "+typ, w.Of(typ, arg).Todo)
			check(arg+" of "+typ, w.Of(typ, arg).Missing)
		}
	}
}

func TestArgumentWords_AnArgumentInABlock_AndOneNobodyWroteWordsFor(t *testing.T) {
	w, err := awsprovider.LoadArgumentWords()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ typ, arg, missing string }{
		{"aws_security_group", "vpc_id", "Preflight could not tell which VPC it belongs to."},
		{"aws_route_table", "route_0_nat_gateway_id", "One of its routes goes to a NAT gateway that is not part of this build."},
		{"aws_route_table", "route_1_gateway_id", "One of its routes goes to a gateway that is not part of this build."},
		{"aws_security_group", "ingress_0_source_security_group_id", "One of its rules is about a security group that is not part of this build."},
		{"aws_eks_cluster", "brand_new", "It needs a value that the design does not have."},
		{"", "", "It needs a value that the design does not have."},
	} {
		if got := w.Of(tc.typ, tc.arg); got.Missing != tc.missing || got.Todo == "" {
			t.Errorf("%s %s: %+v", tc.typ, tc.arg, got)
		}
	}
	if w.Of("aws_security_group", "vpc_id").Todo == w.Of("aws_subnet", "vpc_id").Todo {
		t.Error("a security group gets its VPC in another place than a subnet")
	}
}
