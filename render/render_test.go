package render_test

// PC-81: hand-verified against a small, real dot invocation before trusting a golden
// bundle's full round trip (render_golden_test.go).

import (
	"encoding/xml"
	"io"
	"strings"
	"testing"

	"preflight/core"
	"preflight/render"
)

func TestSVG_SmallGraph_ProducesRealSVG(t *testing.T) {
	dot := `digraph g { a -> b; }`
	svg, err := render.SVG(dot)
	if err != nil {
		t.Fatalf("SVG: %v (is graphviz installed? \"dot -V\")", err)
	}
	if !strings.Contains(svg, "<svg") {
		t.Errorf("output does not contain an <svg> tag:\n%s", svg)
	}
	if !strings.HasPrefix(strings.TrimSpace(svg), "<?xml") {
		t.Errorf("output does not start with an XML declaration:\n%s", svg)
	}
}

func TestSVG_Deterministic_SameInputTwiceProducesByteIdenticalOutput(t *testing.T) {
	dot := `digraph g { a [label="Load Balancer"]; b [label="Database"]; a -> b [label="routes_to"]; }`
	first, err := render.SVG(dot)
	if err != nil {
		t.Fatalf("SVG (first call): %v", err)
	}
	second, err := render.SVG(dot)
	if err != nil {
		t.Fatalf("SVG (second call): %v", err)
	}
	if first != second {
		t.Fatalf("dot -Tsvg produced different output for identical input across two separate invocations")
	}
}

func TestSVG_InvalidDOT_ReturnsRealError(t *testing.T) {
	_, err := render.SVG("this is not valid dot syntax {{{")
	if err == nil {
		t.Fatal("expected a real error for invalid DOT syntax, got nil")
	}
}

// Whatever a person calls a part, the drawing is one that can be opened, with the name in it as it was typed.
func TestSVG_AnyNameCanBeDrawn(t *testing.T) {
	for name, shown := range map[string]string{
		"<img src=x onerror=alert(1)>": "<img src=x onerror=alert(1)>", `"quotes" & 'more' \ /;`: `"quotes" & 'more' \ /;`, `ends with \`: `ends with \`,
		"データベース": "データベース", "قاعدة": "قاعدة", "&amp;": "&amp;", "]]><!-- x -->": "]]><!-- x -->", "x\x00y\x07\uffff": "x\ufffdy\ufffd\ufffd",
	} {
		svg, err := render.SVG(core.RenderDrawing(&core.IR{Nodes: []core.Node{{ID: "a", Type: core.NodeTypeCompute, Resolution: core.ResolutionKnown}}}, map[string]string{"a": name}))
		if err != nil {
			t.Errorf("%q: %v", name, err)
			continue
		}
		var said strings.Builder
		for d := xml.NewDecoder(strings.NewReader(svg)); ; {
			token, err := d.Token()
			if err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("%q: the drawing cannot be read: %v", name, err)
			}
			if text, ok := token.(xml.CharData); ok {
				said.Write(text)
			}
		}
		if got := strings.ReplaceAll(said.String(), "\u00a0", " "); !strings.Contains(got, shown) {
			t.Errorf("%q is drawn as %q", name, got)
		}
	}
}
