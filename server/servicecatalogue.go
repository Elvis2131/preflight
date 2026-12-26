package server

import (
	"fmt"
	"sync"

	"preflight/core"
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
