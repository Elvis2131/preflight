package pipeline

import (
	"context"
	"sort"

	"preflight/codeanalysis"
	"preflight/core"
	"preflight/validate/appbuild"
)

// SnippetRequest asks for the code snippets worth analysing in each linked app (PC-171).
type SnippetRequest struct {
	Canvas core.CanvasDocument `json:"canvas"`
	// Max bounds the snippets per app; 0 means the gate's default limit.
	Max int `json:"max,omitempty"`
}

// SnippetOut is one candidate snippet. Content is raw: the privacy gate in P1 scrubs it before
// anything is sent anywhere. It is returned only over the loopback runner API and is never stored here.
type SnippetOut struct {
	Path      string `json:"path"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
	Purpose   string `json:"purpose"`
	Pattern   string `json:"pattern"`
	Content   string `json:"content"`
}

// AppSnippets is the answer for one linked app.
type AppSnippets struct {
	NodeID   string       `json:"nodeId"`
	Label    string       `json:"label"`
	Files    int          `json:"files"`
	Snippets []SnippetOut `json:"snippets"`
	// Error says in words why this app's source could not be read; the other apps are unaffected.
	Error string `json:"error,omitempty"`
}

// SnippetResponse lists every linked app, in node-ID order.
type SnippetResponse struct {
	Apps []AppSnippets `json:"apps"`
}

// Snippets resolves each linked app's source the way a build would, reads its code, and selects
// candidate snippets. It runs in P3 because the source (a local folder, or a clone with a token
// from P3's environment) is only reachable here.
func (s *Service) Snippets(ctx context.Context, req SnippetRequest) SnippetResponse {
	if v := core.ValidateCanvasAppLinks(req.Canvas); len(v) > 0 {
		return SnippetResponse{Apps: []AppSnippets{}}
	}
	nodes := append([]core.CanvasNode(nil), req.Canvas.Nodes...)
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
	b := &appbuild.Builder{Runner: s.BuildRunner, Getenv: s.Getenv}
	resp := SnippetResponse{Apps: []AppSnippets{}}
	for _, n := range nodes {
		if n.AppLink == nil {
			continue
		}
		out := AppSnippets{NodeID: n.ID, Label: n.Label, Snippets: []SnippetOut{}}
		files, err := b.ReadSource(ctx, appbuild.Spec{NodeID: n.ID, Label: n.Label, Link: *n.AppLink}, codeanalysis.IsCodeFile)
		if err != nil {
			var be *appbuild.BuildError
			if e, ok := err.(*appbuild.BuildError); ok {
				be = e
			}
			if be != nil {
				out.Error = be.Code + ": " + be.Detail
			} else {
				out.Error = "the source could not be read"
			}
			resp.Apps = append(resp.Apps, out)
			continue
		}
		out.Files = len(files)
		for _, c := range codeanalysis.Select(n.ID, files, req.Max) {
			out.Snippets = append(out.Snippets, SnippetOut{Path: c.Snippet.Path, StartLine: c.Snippet.StartLine, EndLine: c.Snippet.EndLine,
				Purpose: c.Snippet.Purpose, Pattern: string(c.Pattern), Content: c.Snippet.Content})
		}
		resp.Apps = append(resp.Apps, out)
	}
	return resp
}
