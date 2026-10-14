package applyerr

import (
	"strings"
	"testing"
)

func TestNeedsAI_OnlyForErrorsWithNoBuiltInExplanation(t *testing.T) {
	cases := []struct {
		name string
		e    BoxError
		want bool
	}{
		{"unknown error", BoxError{Class: ClassUnknown, Raw: "something odd"}, true},
		{"recognised error keeps its built-in explanation", BoxError{Class: ClassCIDROverlap, Explanation: "built in", Raw: "x"}, false},
		{"already explained by AI", BoxError{Class: ClassUnknown, Raw: "x", AIExplanation: "done"}, false},
		{"nothing to explain", BoxError{Class: ClassUnknown, Raw: "  "}, false},
	}
	for _, c := range cases {
		if got := NeedsAI(c.e); got != c.want {
			t.Errorf("%s: NeedsAI = %v, want %v", c.name, got, c.want)
		}
	}
}

// The AI text is added next to the raw error and the box, never in place of them.
func TestWithAIExplanation_IsPurelyAdditive(t *testing.T) {
	before := BoxError{NodeID: "n1", Address: "aws_nat_gateway.a", Class: ClassUnknown, Raw: "creating NAT: InvalidAllocationID.NotFound"}
	after := WithAIExplanation(before, "AI says...")
	if after.AIExplanation != "AI says..." {
		t.Fatalf("AIExplanation = %q", after.AIExplanation)
	}
	after.AIExplanation = ""
	if after != before {
		t.Errorf("WithAIExplanation changed more than AIExplanation: %+v vs %+v", after, before)
	}
	if before.AIExplanation != "" {
		t.Error("the input value was modified")
	}
}

func TestResourceConfig_ExtractsOneBlockWithNestedBraces(t *testing.T) {
	files := map[string][]byte{
		"a.tf":    []byte("resource \"aws_s3_bucket\" \"other\" {\n  bucket = \"x\"\n}\n"),
		"main.tf": []byte("# header\nresource \"aws_subnet\" \"app\" {\n  vpc_id = aws_vpc.main.id\n  tags = {\n    Name = \"has } brace\"\n  }\n}\n\nresource \"aws_subnet\" \"db\" {\n}\n"),
	}
	got := ResourceConfig(files, "aws_subnet.app")
	want := "resource \"aws_subnet\" \"app\" {\n  vpc_id = aws_vpc.main.id\n  tags = {\n    Name = \"has } brace\"\n  }\n}"
	if got != want {
		t.Errorf("ResourceConfig =\n%s\nwant\n%s", got, want)
	}
	for _, addr := range []string{"aws_subnet.missing", "garbage", ".x", "aws_subnet."} {
		if got := ResourceConfig(files, addr); got != "" {
			t.Errorf("ResourceConfig(%q) = %q, want empty", addr, got)
		}
	}
}

// PC-167 found that a plain word boundary missed prefixed labels (master_password,
// db-password, api_token), because "_" is a word character. They are scrubbed now.
func TestScrub_PrefixedSecretLabels(t *testing.T) {
	s := NewScrubber(nil)
	for _, in := range []string{
		`master_password = "hunter2"`, `db-password: hunter2`, `api_token=hunter2`, `rds_secret = hunter2`, `my_aws_secret_access_key=hunter2`,
	} {
		out := s.Scrub(in)
		if strings.Contains(out, "hunter2") || !strings.Contains(out, "[redacted]") {
			t.Errorf("Scrub(%q) = %q; the value survived", in, out)
		}
	}
	// A word that merely contains a label as a prefix is not a labelled secret.
	if got := s.Scrub("tokenizer settings: fast"); got != "tokenizer settings: fast" {
		t.Errorf("Scrub over-redacted ordinary text: %q", got)
	}
}
