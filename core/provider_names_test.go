package core_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// core must not name a provider or a service (I1). These files already did when this test was written. A number may
// go down, never up, and no file may be added. Comments and struct tags do not count: they never reach a result.
var providerNamesInCore = map[string]int{
	"canvas_applink.go":          2,
	"canvas_network.go":          5,
	"canvas_placement.go":        20,
	"compliance_catalog.go":      2,
	"compliance_cis_aws.go":      8,
	"cost.go":                    10,
	"findings_builder.go":        7,
	"iam_compliance_findings.go": 1,
	"iam_evaluate.go":            1,
	"internal/analyse/cidr.go":   1,
	"latency.go":                 7,
	"load.go":                    1,
	"nacl.go":                    1,
	"report.go":                  5,
	"report_html.go":             2,
	"report_localrun.go":         2,
	"routing.go":                 1,
	"trace_outbound.go":          1,
	"usage_cost.go":              4,
	"vpc_isolation.go":           1,
}

// The "aws" in "draws" is not a provider. The one in "providerAWS" is.
var providerName = regexp.MustCompile(`(?i)(?:^|[^r]|(?:^|[^d])r)aws|amazon|azure|\bec2\b|\becs\b|\beks\b|\brds\b|\bs3\b|\bsqs\b|\bsns\b|\balb\b|\bnlb\b|lambda|dynamodb|elasticache|cloudwatch|cloudfront|route53|fargate|aurora|\bwaf\b|kinesis|eventbridge|\baks\b|cosmos`)

func TestProviderNamesInCoreOnlyDecrease(t *testing.T) {
	found := map[string]int{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.Field:
				n.Tag = nil
			case *ast.Ident:
				found[filepath.ToSlash(path)] += len(providerName.FindAllString(n.Name, -1))
			case *ast.BasicLit:
				if n.Kind == token.STRING {
					found[filepath.ToSlash(path)] += len(providerName.FindAllString(n.Value, -1))
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for f, n := range found {
		names[f] = n > 0
	}
	for f := range providerNamesInCore {
		names[f] = true
	}
	for _, f := range slices.Sorted(maps.Keys(names)) {
		switch had, has := providerNamesInCore[f], found[f]; {
		case has > had:
			t.Errorf("%s names a provider or service %d times, %d allowed. Provider facts belong under providers/.", f, has, had)
		case has < had:
			t.Errorf("%s now names a provider or service %d times, not %d. Good: lower its number in this test to %d.", f, has, had, has)
		}
	}
}
