package aws

import (
	"embed"
	"io/fs"

	"preflight/providers"
)

//go:embed network/*.yaml
var networkFiles embed.FS

// LoadNetwork reads what AWS says about Regions, zones, ranges and what stands where, with the page behind every fact.
func LoadNetwork() (providers.NetworkData, error) {
	files, err := fs.Sub(networkFiles, "network")
	if err != nil {
		return providers.NetworkData{}, err
	}
	return providers.LoadNetwork(files)
}
