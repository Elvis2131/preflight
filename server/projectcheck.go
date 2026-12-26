package server

import (
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"preflight/core"
)

// What a person fills in about a project is checked here, while they type and when it is saved: a problem belongs to a
// field, and says what to write instead.

// FieldProblem is what is wrong with one field: name, regions.0 for the first region, or network_ranges.0 for the first
// range of addresses.
type FieldProblem struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

type invalidProject struct{ fields []FieldProblem }

func (e invalidProject) Error() string {
	said := make([]string, len(e.fields))
	for i, f := range e.fields {
		said[i] = f.Message
	}
	return strings.Join(said, " ")
}

// ProjectCheck is the answer to POST /projects/check.
type ProjectCheck struct {
	Fields []FieldProblem `json:"fields"`
	// NetworkRanges are the ranges that can be read, as they will be used, each with what it has room for.
	NetworkRanges []RangeWords `json:"network_ranges"`
}

type RangeWords struct {
	Region string `json:"region"`
	CIDR   string `json:"cidr"`
	Says   string `json:"says"`
}

const longestName = 120

// checkProject reads what a person filled in, for a provider that takes these networks.
func checkProject(w core.Workload, network core.NetworkFacts) ProjectCheck {
	sizes := network.NetworkSize
	out := ProjectCheck{Fields: []FieldProblem{}, NetworkRanges: []RangeWords{}}
	problem := func(field, format string, args ...any) {
		out.Fields = append(out.Fields, FieldProblem{Field: field, Message: fmt.Sprintf(format, args...)})
	}
	if name := strings.TrimSpace(w.Name); name == "" {
		problem("name", "Give the project a name.")
	} else if len([]rune(name)) > longestName {
		problem("name", "Use at most %d characters.", longestName)
	}
	if len(w.Regions) == 0 {
		problem("regions.0", "Choose a region.")
	}
	for i, region := range w.Regions {
		switch {
		case strings.TrimSpace(region) == "":
			problem(fmt.Sprintf("regions.%d", i), "Choose a region.")
		case slices.Index(w.Regions, region) < i:
			problem(fmt.Sprintf("regions.%d", i), "%s is there already.", region)
		}
	}
	var read []netip.Prefix
	for i, r := range w.NetworkRanges {
		field := fmt.Sprintf("network_ranges.%d", i)
		typed, err := netip.ParsePrefix(strings.TrimSpace(r.CIDR))
		switch {
		case err != nil:
			problem(field, "Write it like 10.0.0.0/12: an address, a slash and a number.")
			continue
		case !typed.Addr().Is4():
			problem(field, "Write an IPv4 range, like 10.0.0.0/12.")
			continue
		case network.Refusal(typed.Masked()) != "":
			problem(field, "%s. Write another range, like 10.0.0.0/12.", network.Refusal(typed.Masked()))
			continue
		case typed.Bits() > sizes.Smallest:
			problem(field, "This is too small for a VPC. The smallest range AWS takes is /%d, with %s addresses.", sizes.Smallest, addressesIn(sizes.Smallest))
			continue
		}
		used := typed.Masked()
		says := roomIn(used.Bits(), sizes)
		if used != typed {
			says = fmt.Sprintf("This range starts at %s. %s", used.Addr(), says)
		}
		if at := slices.IndexFunc(read, used.Overlaps); at >= 0 {
			says += fmt.Sprintf(" It overlaps the range of %s.", out.NetworkRanges[at].Region)
		}
		read = append(read, used)
		out.NetworkRanges = append(out.NetworkRanges, RangeWords{Region: r.Region, CIDR: used.String(), Says: says})
	}
	return out
}

// roomIn says how many of the largest networks a range with this prefix has room for.
func roomIn(bits int, sizes core.RangeLimits) string {
	switch {
	case bits < sizes.Largest:
		return fmt.Sprintf("Room for %d VPCs of %s addresses each.", 1<<(sizes.Largest-bits), addressesIn(sizes.Largest))
	case bits == sizes.Smallest:
		return fmt.Sprintf("Room for one VPC of %s addresses, the smallest there is.", addressesIn(bits))
	}
	return fmt.Sprintf("Room for one VPC of %s addresses, or several smaller ones.", addressesIn(bits))
}

// addressesIn is how many addresses a range with this prefix has, written the way people read it: 65,536.
func addressesIn(bits int) string {
	text := strconv.FormatUint(1<<(32-bits), 10)
	for i := len(text) - 3; i > 0; i -= 3 {
		text = text[:i] + "," + text[i:]
	}
	return text
}

// checkedProject is checkProject with the provider's facts.
func checkedProject(w core.Workload) (ProjectCheck, error) {
	facts, err := networkFacts()
	if err != nil {
		return ProjectCheck{}, err
	}
	return checkProject(w, facts), nil
}

// ProjectCheckRequest is the body of POST /projects/check. The workload may be incomplete.
type ProjectCheckRequest struct {
	Workload core.Workload `json:"workload"`
}

// CheckProjectHandler serves POST /projects/check. Nothing is stored.
func CheckProjectHandler() http.HandlerFunc {
	return answering(func(req ProjectCheckRequest) (ProjectCheck, error) { return checkedProject(req.Workload) })
}

// MoveRegionRequest is the body of POST /canvas/move-region.
type MoveRegionRequest struct {
	Canvas core.CanvasDocument `json:"canvas"`
	From   string              `json:"from" jsonschema:"required,minLength=1"`
	To     string              `json:"to" jsonschema:"required,minLength=1"`
}

// MoveRegionHandler serves POST /canvas/move-region: what a change of the project's region touches in its drawing, and
// the change that takes it along. Nothing is stored.
func MoveRegionHandler() http.HandlerFunc {
	return answering(func(req MoveRegionRequest) (core.RegionMove, error) {
		facts, err := networkFacts()
		return core.MoveRegion(facts, req.Canvas, req.From, req.To), err
	})
}
