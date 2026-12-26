// Package catalogue puts the service data of every cloud into the one catalogue the engine is handed (ADR-010).
package catalogue

import (
	"fmt"
	"maps"
	"sync"

	"preflight/core"
	"preflight/providers"
	"preflight/providers/aws"
	"preflight/providers/azure"
)

// clouds reads the data of every cloud once. It is embedded in the program, so an error means the data itself is wrong.
var clouds = sync.OnceValues(func() ([]providers.ServiceData, error) {
	var all []providers.ServiceData
	for _, cloud := range []struct {
		name string
		load func() (providers.ServiceData, error)
	}{{"AWS", aws.LoadServices}, {"Azure", azure.LoadServices}} {
		data, err := cloud.load()
		if err != nil {
			return nil, fmt.Errorf("load %s service data: %w", cloud.name, err)
		}
		all = append(all, data)
	}
	return all, nil
})

// Load reads what every service can connect to.
func Load() (core.ServiceCatalogue, error) {
	data, err := clouds()
	if err != nil {
		return core.ServiceCatalogue{}, err
	}
	var all []core.CatalogueService
	for _, d := range data {
		all = append(all, d.Services...)
	}
	return core.NewServiceCatalogue(all), nil
}

// Listings reads what people are told about every service besides that, by service id. The engine is not handed it.
func Listings() (map[string]providers.Listing, error) {
	data, err := clouds()
	if err != nil {
		return nil, err
	}
	all := map[string]providers.Listing{}
	for _, d := range data {
		maps.Copy(all, d.Listings)
	}
	return all, nil
}
