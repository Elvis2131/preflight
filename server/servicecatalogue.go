package server

import (
	"fmt"
	"sync"

	"preflight/core"
	"preflight/providers"
	"preflight/providers/catalogue"
)

// serviceCatalogue is what is known about every service, read once. Every answer that needs it passes it on to core
// as an argument. It is a variable so that a test can answer with a small catalogue of its own.
var serviceCatalogue = sync.OnceValues(func() (core.ServiceCatalogue, error) {
	cat, err := catalogue.Load()
	if err != nil {
		return cat, fmt.Errorf("server: %w", err)
	}
	return cat, nil
})

// serviceListings is what people are told about every service besides that. No answer about a design reads it.
var serviceListings = sync.OnceValues(func() (map[string]providers.Listing, error) {
	listings, err := catalogue.Listings()
	if err != nil {
		return nil, fmt.Errorf("server: %w", err)
	}
	return listings, nil
})
