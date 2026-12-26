package aws

import (
	_ "embed"

	"preflight/providers"
)

//go:embed localwords/arguments.yaml
var argumentWords []byte

// LoadArgumentWords reads what a person reads when the local build has no value for an argument.
func LoadArgumentWords() (providers.ArgumentWords, error) {
	return providers.ParseArgumentWords(argumentWords)
}
