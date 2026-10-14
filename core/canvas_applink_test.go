package core

import (
	"strings"
	"testing"
)

func linkedDoc(nodeType NodeType, l *CanvasAppLink) CanvasDocument {
	return CanvasDocument{Nodes: []CanvasNode{{ID: "n1", Type: nodeType, Label: "L", AppLink: l}}}
}

func local(path, dockerfile string) *CanvasAppLink {
	return &CanvasAppLink{Source: CanvasAppSource{Kind: "local", Path: path}, Dockerfile: dockerfile}
}

func TestValidateCanvasAppLinks_AcceptsGoodLinksAndNoLink(t *testing.T) {
	for name, doc := range map[string]CanvasDocument{
		"no link at all":                  linkedDoc(NodeTypeCompute, nil),
		"local":                           linkedDoc(NodeTypeCompute, local("/Users/dev/app", "services/api/Dockerfile")),
		"local with context":              linkedDoc(NodeTypeContainerWorkload, &CanvasAppLink{Source: CanvasAppSource{Kind: "local", Path: "./app"}, Dockerfile: "Dockerfile", Context: "."}),
		"github public":                   linkedDoc(NodeTypeCompute, &CanvasAppLink{Source: CanvasAppSource{Kind: "github", Repo: "acme/payments"}, Dockerfile: "Dockerfile"}),
		"github url + ref":                linkedDoc(NodeTypeCompute, &CanvasAppLink{Source: CanvasAppSource{Kind: "github", Repo: "https://github.com/acme/payments.git", Ref: "release/1.2"}, Dockerfile: "d/Dockerfile"}),
		"github with token variable name": linkedDoc(NodeTypeCompute, &CanvasAppLink{Source: CanvasAppSource{Kind: "github", Repo: "acme/payments", TokenEnv: "GITHUB_TOKEN"}, Dockerfile: "Dockerfile", Context: "services"}),
	} {
		if v := ValidateCanvasAppLinks(doc); len(v) != 0 {
			t.Errorf("%s: unexpected violations %v", name, v)
		}
	}
}

func TestValidateCanvasAppLinks_RejectsUnsafeLinks_NeverEchoingTheValue(t *testing.T) {
	token := "ghp_abcdefghijklmnop1234567890"
	cases := map[string]struct {
		doc  CanvasDocument
		rule string
	}{
		"database box":           {linkedDoc(NodeTypeManagedDatabase, local("/x", "Dockerfile")), AppLinkNode},
		"empty folder":           {linkedDoc(NodeTypeCompute, local("  ", "Dockerfile")), AppLinkSource},
		"token as folder":        {linkedDoc(NodeTypeCompute, local(token, "Dockerfile")), AppLinkSecret},
		"unknown kind":           {linkedDoc(NodeTypeCompute, &CanvasAppLink{Source: CanvasAppSource{Kind: "svn"}, Dockerfile: "D"}), AppLinkSource},
		"token in repo url":      {linkedDoc(NodeTypeCompute, &CanvasAppLink{Source: CanvasAppSource{Kind: "github", Repo: "https://x:" + token + "@github.com/a/b"}, Dockerfile: "D"}), AppLinkSecret},
		"other host":             {linkedDoc(NodeTypeCompute, &CanvasAppLink{Source: CanvasAppSource{Kind: "github", Repo: "https://evil.example/a/b"}, Dockerfile: "D"}), AppLinkSource},
		"token as token_env":     {linkedDoc(NodeTypeCompute, &CanvasAppLink{Source: CanvasAppSource{Kind: "github", Repo: "a/b", TokenEnv: token}, Dockerfile: "D"}), AppLinkSecret},
		"lowercase token_env":    {linkedDoc(NodeTypeCompute, &CanvasAppLink{Source: CanvasAppSource{Kind: "github", Repo: "a/b", TokenEnv: "my token"}, Dockerfile: "D"}), AppLinkTokenEnv},
		"flag-like ref":          {linkedDoc(NodeTypeCompute, &CanvasAppLink{Source: CanvasAppSource{Kind: "github", Repo: "a/b", Ref: "--upload-pack=x"}, Dockerfile: "D"}), AppLinkSource},
		"traversing ref":         {linkedDoc(NodeTypeCompute, &CanvasAppLink{Source: CanvasAppSource{Kind: "github", Repo: "a/b", Ref: "a/../b"}, Dockerfile: "D"}), AppLinkSource},
		"repo and folder":        {linkedDoc(NodeTypeCompute, &CanvasAppLink{Source: CanvasAppSource{Kind: "github", Repo: "a/b", Path: "/x"}, Dockerfile: "D"}), AppLinkSource},
		"local with token var":   {linkedDoc(NodeTypeCompute, &CanvasAppLink{Source: CanvasAppSource{Kind: "local", Path: "/x", TokenEnv: "T"}, Dockerfile: "D"}), AppLinkSource},
		"absolute dockerfile":    {linkedDoc(NodeTypeCompute, local("/x", "/etc/passwd")), AppLinkPath},
		"dockerfile leaves root": {linkedDoc(NodeTypeCompute, local("/x", "../../secrets/Dockerfile")), AppLinkPath},
		"dockerfile flag-like":   {linkedDoc(NodeTypeCompute, local("/x", "-f")), AppLinkPath},
		"windows separator":      {linkedDoc(NodeTypeCompute, local("/x", `a\\b\\Dockerfile`)), AppLinkPath},
		"empty dockerfile":       {linkedDoc(NodeTypeCompute, local("/x", "")), AppLinkPath},
		"context leaves root":    {linkedDoc(NodeTypeCompute, &CanvasAppLink{Source: CanvasAppSource{Kind: "local", Path: "/x"}, Dockerfile: "D", Context: "../.."}), AppLinkPath},
		"newline in dockerfile":  {linkedDoc(NodeTypeCompute, local("/x", "D\nRUN evil")), AppLinkPath},
	}
	for name, c := range cases {
		v := ValidateCanvasAppLinks(c.doc)
		found := false
		for _, x := range v {
			if x.Rule == c.rule {
				found = true
			}
			if strings.Contains(x.String(), token) || strings.Contains(x.String(), "evil") && name != "newline in dockerfile" && name != "other host" {
				t.Errorf("%s: the message repeats a rejected value: %s", name, x.String())
			}
		}
		if !found {
			t.Errorf("%s: want rule %s, got %v", name, c.rule, v)
		}
	}
}

func TestValidateCanvasAppLinks_IsSortedAndDeterministic(t *testing.T) {
	doc := CanvasDocument{Nodes: []CanvasNode{
		{ID: "b", Type: NodeTypeCompute, AppLink: local("", "")},
		{ID: "a", Type: NodeTypeCompute, AppLink: local("", "")},
	}}
	first := ValidateCanvasAppLinks(doc)
	for i := 0; i < 10; i++ {
		again := ValidateCanvasAppLinks(doc)
		if len(again) != len(first) {
			t.Fatal("violation count varies")
		}
		for j := range first {
			if again[j] != first[j] {
				t.Fatal("violation order varies")
			}
		}
	}
	if first[0].ResourceID != "a" {
		t.Errorf("violations not sorted by node: %v", first)
	}
}

func withMap(m map[string]string) CanvasDocument {
	return linkedDoc(NodeTypeCompute, &CanvasAppLink{Source: CanvasAppSource{Kind: "local", Path: "/x"}, Dockerfile: "Dockerfile", EnvMap: m})
}

// PC-169: env_map holds names only, never renames onto a name Preflight owns, never collides.
func TestValidateCanvasAppLinks_EnvMap(t *testing.T) {
	if v := ValidateCanvasAppLinks(withMap(map[string]string{"PREFLIGHT_QUEUE_JOBS_URL": "JOBS_QUEUE_URL", "PREFLIGHT_DB_PAYMENTS_HOST": "DATABASE_HOST"})); len(v) != 0 {
		t.Fatalf("a good env_map was refused: %v", v)
	}
	token := "ghp_abcdefghijklmnop1234567890"
	for name, m := range map[string]map[string]string{
		"key not a Preflight name":  {"QUEUE_URL": "X"},
		"lowercase key":             {"preflight_queue_url": "X"},
		"value has a space":         {"PREFLIGHT_QUEUE_JOBS_URL": "JOBS QUEUE"},
		"value starts with a digit": {"PREFLIGHT_QUEUE_JOBS_URL": "1URL"},
		"onto AWS_ENDPOINT_URL":     {"PREFLIGHT_QUEUE_JOBS_URL": "AWS_ENDPOINT_URL"},
		"onto AWS credentials":      {"PREFLIGHT_QUEUE_JOBS_URL": "aws_secret_access_key"},
		"onto a Preflight name":     {"PREFLIGHT_QUEUE_JOBS_URL": "PREFLIGHT_OTHER"},
		"onto PATH":                 {"PREFLIGHT_QUEUE_JOBS_URL": "PATH"},
		"onto LD_PRELOAD":           {"PREFLIGHT_QUEUE_JOBS_URL": "LD_PRELOAD"},
		"two onto one name":         {"PREFLIGHT_A": "SAME", "PREFLIGHT_B": "SAME"},
		"a token as the value":      {"PREFLIGHT_QUEUE_JOBS_URL": token},
	} {
		v := ValidateCanvasAppLinks(withMap(m))
		if len(v) == 0 {
			t.Errorf("%s: an unsafe env_map was accepted", name)
		}
		for _, x := range v {
			if strings.Contains(x.String(), token) {
				t.Errorf("%s: the message repeats a credential: %s", name, x.String())
			}
		}
	}
}

func TestReservedEnvName(t *testing.T) {
	for _, n := range []string{"AWS_ENDPOINT_URL", "aws_region", "PREFLIGHT_X", "PATH", "HOME", "LD_PRELOAD", "DYLD_INSERT_LIBRARIES", "SHELL"} {
		if !ReservedEnvName(n) {
			t.Errorf("%s should be reserved", n)
		}
	}
	for _, n := range []string{"DATABASE_URL", "JOBS_QUEUE_URL", "PORT", "APP_ENV"} {
		if ReservedEnvName(n) {
			t.Errorf("%s should be free for an app to use", n)
		}
	}
}
