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
