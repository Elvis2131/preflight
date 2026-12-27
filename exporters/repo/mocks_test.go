package repo_test

import (
	"regexp"
	"strings"
	"testing"
)

// Where the code passes an ARN on, the exported test has one of the right form for it. OpenTofu otherwise makes up a random text,
// and the provider refuses that ("is an invalid ARN: arn: invalid prefix"), so the repository would fail its own tests. An
// output takes any text.
func TestTheExportedTestsHaveAnARNForEveryOneTheCodePassesOn(t *testing.T) {
	passedOn := regexp.MustCompile(`= (aws_[a-z_]+)\.[A-Za-z0-9_-]+\.arn\b`)
	seen := 0
	for _, b := range append(buildAll(t), buildOpen(t)...) {
		tf := string(b.repo.Files["tests/design.tftest.hcl"])
		if n := strings.Count(tf, "mock_provider"); n != 1 {
			t.Errorf("%s: %d mocked providers, want one", b.id, n)
		}
		for name, data := range b.repo.Files {
			if !strings.HasSuffix(name, ".tf") || name == "outputs.tf" {
				continue
			}
			for _, m := range passedOn.FindAllStringSubmatch(string(data), -1) {
				seen++
				if _, rest, ok := strings.Cut(tf, `mock_resource "`+m[1]+`" {`); !ok || !strings.HasPrefix(strings.Join(strings.Fields(rest), " "), `defaults = { arn = "arn:aws:`) {
					t.Errorf("%s: %s passes on the ARN of an %s, and the test has none for it", b.id, name, m[1])
				}
			}
		}
	}
	if seen < 10 {
		t.Fatalf("only %d ARNs are passed on in all the designs", seen)
	}
}
