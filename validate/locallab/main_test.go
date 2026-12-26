package locallab

import (
	"fmt"
	"os"
	"testing"
)

// The working folders of the builds in these tests go away with them.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "preflight-locallab-tests-*")
	if err == nil {
		err = os.Setenv("TMPDIR", dir)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
