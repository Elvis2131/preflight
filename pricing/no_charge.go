package pricing

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"preflight/core"
)

//go:embed no_charge.yaml
var noChargeData []byte

// NoCharge is one statement of a provider that it does not charge for some of its parts. It is a fact about prices, so
// it stands beside the snapshots, and like every fact it cites a page.
type NoCharge struct {
	Covers  []string `yaml:"covers"` // the ids a design uses
	URL     string   `yaml:"url"`
	Quote   string   `yaml:"quote"`
	Checked string   `yaml:"checked"`
	// Unconfirmed is the day the words were no longer on the page. Until somebody has read it again nothing is free.
	Unconfirmed string `yaml:"unconfirmed"`
}

// LoadNoCharge reads the statements that ship with this package.
func LoadNoCharge() ([]NoCharge, error) { return ParseNoCharge(noChargeData) }

// ParseNoCharge reads and checks a file such as no_charge.yaml. It reports every problem, not only the first.
func ParseNoCharge(data []byte) ([]NoCharge, error) {
	var file struct {
		NoCharge []NoCharge `yaml:"no_charge"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&file); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("pricing: no_charge.yaml: %w", err)
	}
	var problems []error
	seen := map[string]bool{}
	for i, n := range file.NoCharge {
		problem := func(text string) {
			problems = append(problems, fmt.Errorf("pricing: no_charge.yaml: entry %d %v: %s", i+1, n.Covers, text))
		}
		if len(n.Covers) == 0 {
			problem("covers names nothing")
		}
		for _, id := range n.Covers {
			if id == "" || seen[id] {
				problem(fmt.Sprintf("%q is empty or covered twice", id))
			}
			seen[id] = true
		}
		if !strings.HasPrefix(n.URL, "https://") || strings.Contains(n.URL, "?") {
			problem("url has to be a page over https, without a query")
		}
		if len(strings.Fields(n.Quote)) < 5 {
			problem("quote has to be at least five words of the page")
		}
		for _, day := range []string{n.Checked, n.Unconfirmed} {
			if _, err := time.Parse(time.DateOnly, day); err != nil && (day != "" || n.Checked == "") {
				problem("checked and unconfirmed are days, as 2026-01-31")
			}
		}
	}
	return file.NoCharge, errors.Join(problems...)
}

// Table is the snapshot as core reads it, with what the provider says it does not charge for.
func (s Snapshot) Table(noCharge []NoCharge) core.PriceTable {
	table := core.PriceTable{SnapshotID: s.ID, NoCharge: map[string]core.NoCharge{}}
	for _, e := range s.Entries {
		table.Rows = append(table.Rows, core.PriceRow{
			Service: e.Service, Region: e.Region, SKUAttributes: e.SKUAttributes, Unit: e.Unit, Price: e.Price, Currency: e.Currency,
		})
	}
	for _, n := range noCharge {
		if n.Unconfirmed != "" {
			continue
		}
		for _, id := range n.Covers {
			table.NoCharge[id] = core.NoCharge{Quote: n.Quote, URL: n.URL}
		}
	}
	return table
}
