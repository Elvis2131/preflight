package codeprivacy

import (
	"errors"
	"strings"
	"testing"

	"preflight/applyerr"
)

func TestScrub_RedactsAndCountsWithoutValues(t *testing.T) {
	in := "client := s3.New(Config{\n\tAccessKey: \"AKIAIOSFODNN7EXAMPLE\",\n\tpassword: \"hunter2\",\n})"
	out, counts, err := Scrub(applyerr.NewScrubber(nil), in)
	if err != nil {
		t.Fatalf("Scrub: %v", err)
	}
	if strings.Contains(out, "AKIAIOSFODNN7EXAMPLE") || strings.Contains(out, "hunter2") {
		t.Fatalf("secret survived: %q", out)
	}
	if counts["aws_access_key"] != 1 || counts["password"] != 1 {
		t.Fatalf("counts = %v, want one aws_access_key and one password", counts)
	}
}

func TestScrub_CleanSnippetHasNoRedactions(t *testing.T) {
	in := "func timeout() time.Duration { return 30 * time.Second }"
	out, counts, err := Scrub(applyerr.NewScrubber(nil), in)
	if err != nil || out != in || counts != nil {
		t.Fatalf("Scrub(clean) = %q, %v, %v; want unchanged, nil, nil", out, counts, err)
	}
}

func TestScrub_FailsClosed(t *testing.T) {
	for name, tc := range map[string]struct {
		s  *applyerr.Scrubber
		in string
	}{
		"no scrubber":   {nil, "password = x"},
		"invalid utf-8": {applyerr.NewScrubber(nil), "token=\xff\xfeabc"},
	} {
		out, counts, err := Scrub(tc.s, tc.in)
		if !errors.Is(err, ErrScrubFailed) {
			t.Errorf("%s: err = %v, want ErrScrubFailed", name, err)
		}
		if out != "" || counts != nil {
			t.Errorf("%s: returned content %q / %v alongside the failure; nothing may leak out", name, out, counts)
		}
	}
}

// The shapes a source file holds that an apply log does not: unlabelled well-known tokens
// and connection strings (PC-170's list: credentials, tokens, keys, connection strings).
func TestScrub_SourceCodeSecretShapes(t *testing.T) {
	secrets := map[string]string{
		"aws key":          "AKIAIOSFODNN7EXAMPLE",
		"db password":      "DB_PASSWORD: \"hunter2-db-pw\"",
		"bearer":           "Bearer abc.def-ghi_jkl123",
		"pg url":           "postgres://app:s3cr3tPassw0rd@db.internal:5432/payments",
		"amqp url":         "amqps://svc:rabbitPw99@mq.example.com/vhost",
		"github token":     "ghp_" + strings.Repeat("a1B2", 9),
		"slack token":      "xoxb-123456789012-abcdefghijkl",
		"google key":       "AIza" + strings.Repeat("Xy9_-", 7),
		"openai style key": "sk-" + strings.Repeat("Qz8", 10),
		"jwt":              "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0.SflKxwRJSMeKKF2QT4fw",
		"private key":      "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEAxyz\n-----END RSA PRIVATE KEY-----",
		"prefixed label":   "master_password = \"correct-horse-battery\"",
		"env style secret": "AWS_SECRET_ACCESS_KEY=wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
	}
	src := "func main() {\n"
	for _, v := range secrets {
		src += "\tuse(`" + v + "`)\n"
	}
	src += "}\n"
	out, counts, err := Scrub(applyerr.NewScrubber(nil), src)
	if err != nil {
		t.Fatalf("Scrub: %v", err)
	}
	for name, v := range secrets {
		// compare on the secret portion, not label text the scrubber keeps on purpose
		for _, frag := range secretFragments(v) {
			if strings.Contains(out, frag) {
				t.Errorf("%s: %q survived scrubbing", name, frag)
			}
		}
	}
	for _, kind := range []string{"aws_access_key", "connection_string", "github_token", "slack_token", "google_api_key", "api_key", "jwt", "private_key", "bearer_token"} {
		if counts[kind] == 0 {
			t.Errorf("no %q redaction counted; counts = %v", kind, counts)
		}
	}
	// The connection string keeps its host: the code is still about talking to that database.
	if !strings.Contains(out, "db.internal:5432/payments") {
		t.Errorf("the connection string's host was removed along with its password:\n%s", out)
	}
	// A second pass finds nothing, so the fail-closed check cannot trip on honest output.
	if _, again := applyerr.NewScrubber(nil).ScrubCounted(out); len(again) != 0 {
		t.Errorf("scrubbed output still scans as a secret: %v", again)
	}
}

// secretFragments are the parts of each planted value that must never appear.
func secretFragments(v string) []string {
	switch {
	case strings.HasPrefix(v, "postgres://"):
		return []string{"s3cr3tPassw0rd"}
	case strings.HasPrefix(v, "amqps://"):
		return []string{"rabbitPw99"}
	case strings.HasPrefix(v, "Bearer "):
		return []string{"abc.def-ghi_jkl123"}
	case strings.HasPrefix(v, "DB_PASSWORD"):
		return []string{"hunter2-db-pw"}
	case strings.HasPrefix(v, "master_password"):
		return []string{"correct-horse-battery"}
	case strings.HasPrefix(v, "AWS_SECRET"):
		return []string{"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}
	case strings.HasPrefix(v, "-----BEGIN"):
		return []string{"MIIEowIBAAKCAQEAxyz"}
	}
	return []string{v}
}

// The limit, stated as a test so it is not forgotten: a bare value with no label and no known
// shape cannot be recognised as a secret. The disclosure the user agrees to says so (gate.go).
func TestScrub_CannotRecogniseABareUnlabelledSecret(t *testing.T) {
	out, _, err := Scrub(applyerr.NewScrubber(nil), `x := "hunter2-bare-value"`)
	if err != nil || !strings.Contains(out, "hunter2-bare-value") {
		t.Fatalf("this documents a limit; out=%q err=%v", out, err)
	}
}
