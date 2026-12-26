package providers

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"preflight/core"
)

const (
	regionsFile = "regions.yaml"
	partsFile   = "parts.yaml"
	placesFile  = "places.yaml"
	oneFile     = "one_network.yaml"
	rulesFile   = "rules.yaml"
)

type regionsData struct {
	Provider string            `yaml:"provider"`
	Source   source            `yaml:"source"`
	Zones    []source          `yaml:"zones"`
	Notes    map[string]string `yaml:"notes"`
	Regions  []struct {
		ID   string `yaml:"id"`
		Name string `yaml:"name"`
		// Zones has one letter for each zone, and Letters says where they come from: a key of Notes.
		Zones   string `yaml:"zones"`
		Letters string `yaml:"letters"`
	} `yaml:"regions"`
}

type placesData struct {
	Places []struct {
		Service    string            `yaml:"service"`
		When       map[string]string `yaml:"when"`
		Tier       core.NetworkTier  `yaml:"tier"`
		Everywhere bool              `yaml:"everywhere"`
		Zones      int               `yaml:"zones"`
		OnePerZone bool              `yaml:"one_per_zone"`
		// It has to be in this many zones, and in a subnet at all, because these pages say so.
		ZonesSource  *source `yaml:"zones_source"`
		NeededSource *source `yaml:"needed_source"`
	} `yaml:"places"`
}

type oneNetworkData struct {
	Groups []struct {
		Services []string          `yaml:"services"`
		When     map[string]string `yaml:"when"`
		Source   source            `yaml:"source"`
	} `yaml:"in_one_network"`
}

type rulesData struct {
	Rules map[string]source `yaml:"rules"`
}

type partsData struct {
	ProviderName string                      `yaml:"provider_name"`
	Parts        map[string]core.NetworkPart `yaml:"parts"`
	Sizes        struct {
		Network, Subnet struct {
			Largest  int      `yaml:"largest"`
			Smallest int      `yaml:"smallest"`
			Sources  []source `yaml:"sources"`
		}
		KeptAddresses struct {
			Number  int      `yaml:"number"`
			Sources []source `yaml:"sources"`
		} `yaml:"kept_addresses"`
	} `yaml:"sizes"`
	Ranges struct {
		Refused rangesData `yaml:"refused"`
		Avoided rangesData `yaml:"avoided"`
	} `yaml:"ranges"`
}

type rangesData struct {
	CIDRs   []string `yaml:"cidrs"`
	Sources []source `yaml:"sources"`
}

// NetworkData is what a cloud's network folder says, and every citation in it.
type NetworkData struct {
	core.NetworkFacts
	Citations []Citation
}

var regionID = regexp.MustCompile(`^[a-z]{2,}(-[a-z]+)+-[0-9]+$`)

// LoadNetwork reads the network folder of a cloud. It reports every problem, not only the first. What a page said that
// is marked unconfirmed is left out, so that nobody is told it must be so (ADR-011).
func LoadNetwork(files fs.FS) (NetworkData, error) {
	var out NetworkData
	var problems []error
	problem := func(file, format string, args ...any) {
		problems = append(problems, fmt.Errorf("network: %s: "+format, append([]any{file}, args...)...))
	}
	read := func(name string, into any) {
		data, err := fs.ReadFile(files, name)
		if err == nil {
			err = decodeStrict(data, into)
		}
		if err != nil {
			problem(name, "%w", err)
		}
	}
	cite := func(file, fact string, sources ...source) (evidence []core.ConnectionEvidence) {
		if len(sources) == 0 {
			problem(file, "%s has no source", fact)
		}
		for _, s := range sources {
			if !strings.HasPrefix(s.URL, "https://") || strings.TrimSpace(s.Quote) == "" {
				problem(file, "%s: a source has a page over https and its words", fact)
			}
			if _, err := time.Parse(time.DateOnly, s.Checked); err != nil {
				problem(file, "%s: checked %q is not a day", fact, s.Checked)
			}
			evidence = append(evidence, core.ConnectionEvidence{URL: s.URL, Quote: s.Quote, Checked: s.Checked})
			out.Citations = append(out.Citations, Citation{File: "network/" + file, Fact: fact, URL: s.URL, Quote: s.Quote, Checked: s.Checked, Unconfirmed: s.Unconfirmed})
		}
		return evidence
	}

	var regions regionsData
	read(regionsFile, &regions)
	out.RegionSource = cmp.Or(append(cite(regionsFile, "the regions", regions.Source), core.ConnectionEvidence{})...)
	cite(regionsFile, "the zones", regions.Zones...)
	seen := map[string]bool{}
	for _, r := range regions.Regions {
		note, known := regions.Notes[r.Letters]
		if !regionID.MatchString(r.ID) || seen[r.ID] || r.Name == "" || r.Zones == "" || !known {
			problem(regionsFile, "%q needs a region's id of its own, a name, zones, and letters that notes explains", r.ID)
		}
		seen[r.ID] = true
		region := core.Region{ID: r.ID, Name: r.Name, ZonesNote: note}
		for _, letter := range r.Zones {
			region.Zones = append(region.Zones, r.ID+string(letter))
		}
		out.Regions = append(out.Regions, region)
	}

	var parts partsData
	read(partsFile, &parts)
	out.Provider, out.Parts = parts.ProviderName, parts.Parts
	if out.Provider == "" {
		problem(partsFile, "provider_name is missing")
	}
	for _, size := range []struct {
		fact string
		from struct {
			Largest  int      `yaml:"largest"`
			Smallest int      `yaml:"smallest"`
			Sources  []source `yaml:"sources"`
		}
		into *core.RangeLimits
	}{{"the size of a network", parts.Sizes.Network, &out.NetworkSize}, {"the size of a subnet", parts.Sizes.Subnet, &out.SubnetSize}} {
		cite(partsFile, size.fact, size.from.Sources...)
		if size.from.Largest < 1 || size.from.Smallest > 32 || size.from.Largest > size.from.Smallest {
			problem(partsFile, "%s: largest and smallest are prefix lengths, largest first", size.fact)
		}
		*size.into = core.RangeLimits{Largest: size.from.Largest, Smallest: size.from.Smallest}
	}
	cite(partsFile, "the addresses kept", parts.Sizes.KeptAddresses.Sources...)
	out.KeptAddresses = parts.Sizes.KeptAddresses.Number

	for _, ranges := range []struct {
		fact string
		from rangesData
		into *[]netip.Prefix
	}{{"the ranges refused", parts.Ranges.Refused, &out.Refused}, {"the ranges avoided", parts.Ranges.Avoided, &out.Avoided}} {
		if len(ranges.from.CIDRs) == 0 {
			continue
		}
		cite(partsFile, ranges.fact, ranges.from.Sources...)
		if slices.ContainsFunc(ranges.from.Sources, func(s source) bool { return s.Unconfirmed != "" }) {
			continue
		}
		for _, cidr := range ranges.from.CIDRs {
			r, err := netip.ParsePrefix(cidr)
			if err != nil || r != r.Masked() || !r.Addr().Is4() {
				problem(partsFile, "%s: %q is no IPv4 range", ranges.fact, cidr)
				continue
			}
			*ranges.into = append(*ranges.into, r)
		}
	}

	var places placesData
	read(placesFile, &places)
	for _, p := range places.Places {
		place := core.NetworkPlace{Service: p.Service, When: p.When, Tier: p.Tier, Everywhere: p.Everywhere, Zones: p.Zones, OnePerZone: p.OnePerZone, Needed: p.NeededSource != nil}
		if p.Service == "" || !slices.Contains([]core.NetworkTier{core.TierPublic, core.TierPrivate, core.TierData}, p.Tier) || (p.Zones > 0) != (p.ZonesSource != nil) {
			problem(placesFile, "%q needs a service, a tier, and a page for the number of zones if it states one", p.Service)
		}
		if p.ZonesSource != nil {
			place.ZonesRule = cite(placesFile, p.Service+": zones", *p.ZonesSource)[0]
			if p.ZonesSource.Unconfirmed != "" {
				place.Zones, place.ZonesRule = 0, core.ConnectionEvidence{}
			}
		}
		if p.NeededSource != nil {
			place.NeededRule = cite(placesFile, p.Service+": needed", *p.NeededSource)[0]
			if p.NeededSource.Unconfirmed != "" {
				place.Needed, place.NeededRule = false, core.ConnectionEvidence{}
			}
		}
		out.Places = append(out.Places, place)
	}

	var one oneNetworkData
	read(oneFile, &one)
	for _, group := range one.Groups {
		if len(group.Services) == 0 {
			problem(oneFile, "a page about no service: %s", group.Source.URL)
		}
		rule := cite(oneFile, strings.Join(group.Services, ", "), group.Source)[0]
		for _, id := range group.Services {
			if id == "" || slices.ContainsFunc(out.InOneNetwork, func(r core.OneNetworkRule) bool {
				return r.Service == id && (len(r.When) == 0 || maps.Equal(r.When, group.When))
			}) {
				problem(oneFile, "%q is here already, or is no service", id)
			}
			if group.Source.Unconfirmed == "" {
				out.InOneNetwork = append(out.InOneNetwork, core.OneNetworkRule{Service: id, When: group.When, Rule: rule})
			}
		}
	}

	var rules rulesData
	read(rulesFile, &rules)
	out.Rules = map[string]core.ConnectionEvidence{}
	for _, key := range slices.Sorted(maps.Keys(rules.Rules)) {
		out.Rules[key] = cite(rulesFile, key, rules.Rules[key])[0]
		if !slices.Contains(core.NetworkRules, key) {
			problem(rulesFile, "nothing asks for %q", key)
		}
	}
	for _, key := range core.NetworkRules {
		if _, ok := out.Rules[key]; !ok {
			problem(rulesFile, "%q is missing", key)
		}
		if rules.Rules[key].Unconfirmed != "" {
			delete(out.Rules, key)
		}
	}
	return out, errors.Join(problems...)
}
