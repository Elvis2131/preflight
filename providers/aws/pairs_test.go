package aws

import (
	"testing"

	"preflight/providers/internal/servicetest"
)

// Each row of testdata/pairs was worked out from the AWS page it names, before looking at what the data says.
func TestCheckConnection_PairFiles(t *testing.T) {
	servicetest.PairFiles(t, cloud(t), "testdata/pairs")
}
