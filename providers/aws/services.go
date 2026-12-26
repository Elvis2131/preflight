package aws

import (
	"embed"
	"io/fs"

	"preflight/providers"
)

//go:embed services/*.yaml
var serviceFiles embed.FS

// LoadServices reads what each AWS service can connect to (ADR-010), with the citation behind every fact.
func LoadServices() (providers.ServiceData, error) {
	files, err := fs.Sub(serviceFiles, "services")
	if err != nil {
		return providers.ServiceData{}, err
	}
	return providers.LoadServices(files)
}
