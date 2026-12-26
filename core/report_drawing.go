package core

import (
	"encoding/xml"
	"html"
	"html/template"
	"slices"
	"strings"
)

// The drawing is the one part of the report that is markup already, so html/template cannot escape it. It also holds the
// names a design gives its components. Only what a drawing is made of is copied, and its words are escaped again.

var (
	drawingElements   = []string{"svg", "g", "title", "text", "path", "polygon", "polyline", "ellipse"}
	drawingAttributes = []string{"xmlns", "width", "height", "viewBox", "id", "class", "transform", "fill", "stroke", "stroke-width", "stroke-dasharray",
		"points", "d", "x", "y", "cx", "cy", "rx", "ry", "text-anchor", "font-family", "font-size"}
)

// drawingHTML is the drawing for the report page. Anything that is not one, such as the reason there is none, comes out as
// text.
func drawingHTML(graph string) template.HTML {
	if svg, ok := cleanSVG(graph); ok {
		return template.HTML(svg) //nolint:gosec // cleanSVG copies known shapes and escapes every word and value
	}
	return template.HTML(`<p class="reason not-assessable">` + html.EscapeString(graph) + `</p>`) //nolint:gosec // escaped
}

// cleanSVG copies the shapes and words of an SVG and nothing else. ok is false when graph is not one well-formed SVG.
func cleanSVG(graph string) (svg string, ok bool) {
	if start := strings.TrimSpace(graph); !strings.HasPrefix(start, "<?xml") && !strings.HasPrefix(start, "<svg") {
		return "", false
	}
	in := xml.NewDecoder(strings.NewReader(graph))
	var out strings.Builder
	for depth := 0; ; {
		token, err := in.Token()
		if err != nil {
			return "", false
		}
		switch t := token.(type) {
		case xml.StartElement:
			if depth == 0 && t.Name.Local != "svg" {
				return "", false
			}
			if !slices.Contains(drawingElements, t.Name.Local) {
				if err := in.Skip(); err != nil {
					return "", false
				}
				continue
			}
			depth++
			out.WriteString("<" + t.Name.Local)
			for _, a := range t.Attr {
				if a.Name.Space == "" && slices.Contains(drawingAttributes, a.Name.Local) {
					out.WriteString(" " + a.Name.Local + `="` + html.EscapeString(a.Value) + `"`)
				}
			}
			out.WriteString(">")
		case xml.EndElement:
			out.WriteString("</" + t.Name.Local + ">")
			if depth--; depth == 0 {
				return out.String(), true
			}
		case xml.CharData:
			if depth > 0 {
				out.WriteString(html.EscapeString(string(t)))
			}
		}
	}
}
