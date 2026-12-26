package azure

import (
	"embed"
	"io/fs"

	"preflight/providers"
)

//go:embed services/*.yaml
var serviceFiles embed.FS

// LoadServices reads what each Azure service can connect to (ADR-010). None is reviewed yet.
func LoadServices() (providers.ServiceData, error) {
	files, err := fs.Sub(serviceFiles, "services")
	if err != nil {
		return providers.ServiceData{}, err
	}
	return providers.LoadServices(files)
}
