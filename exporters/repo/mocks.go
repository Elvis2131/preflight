package repo

import (
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// mockedProvider is the AWS provider of the exported tests. It creates nothing and makes up what AWS would give back. OpenTofu
// makes up a random text for an ARN, and the provider refuses that where a resource takes an ARN, also when it is mocked. So
// each type whose ARN the code passes on gets one of the right form.
func mockedProvider(blocks []block) string {
	var types []string
	for _, bl := range blocks {
		f, diags := hclsyntax.ParseConfig([]byte(bl.text), bl.addr, hcl.InitialPos)
		if diags.HasErrors() {
			continue
		}
		_ = hclsyntax.VisitAll(f.Body.(*hclsyntax.Body), func(n hclsyntax.Node) hcl.Diagnostics {
			ref, ok := n.(*hclsyntax.ScopeTraversalExpr)
			if !ok || len(ref.Traversal) != 3 || !strings.HasPrefix(ref.Traversal.RootName(), "aws_") {
				return nil
			}
			if a, ok := ref.Traversal[2].(hcl.TraverseAttr); ok && a.Name == "arn" && !slices.Contains(types, ref.Traversal.RootName()) {
				types = append(types, ref.Traversal.RootName())
			}
			return nil
		})
	}
	if len(types) == 0 {
		return "mock_provider \"aws\" {}\n\n"
	}
	slices.Sort(types)
	var b strings.Builder
	b.WriteString("mock_provider \"aws\" {\n")
	for _, t := range types {
		fmt.Fprintf(&b, "  mock_resource %q {\n    defaults = {\n      arn = \"arn:aws:mock:us-east-1:123456789012:%s/placeholder\"\n    }\n  }\n", t, strings.TrimPrefix(t, "aws_"))
	}
	b.WriteString("}\n\n")
	return b.String()
}
