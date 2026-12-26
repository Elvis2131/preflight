// Package catalogue puts the service data of every cloud into the one catalogue the engine is handed (ADR-010).
package catalogue

import (
	"fmt"

	"preflight/core"
	"preflight/providers"
	"preflight/providers/aws"
	"preflight/providers/azure"
)

// Load reads what every service can connect to. The data is embedded in the program, so an error means the data
// itself is wrong.
func Load() (core.ServiceCatalogue, error) {
	var all []core.CatalogueService
	for _, cloud := range []struct {
		name string
		load func() (providers.ServiceData, error)
	}{{"AWS", aws.LoadServices}, {"Azure", azure.LoadServices}} {
		data, err := cloud.load()
		if err != nil {
			return core.ServiceCatalogue{}, fmt.Errorf("load %s service data: %w", cloud.name, err)
		}
		all = append(all, data.Services...)
	}
	return core.NewServiceCatalogue(all), nil
}
