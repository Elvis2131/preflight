package pricing_test

import (
	"strings"
	"testing"
	"time"

	"preflight/core"
	"preflight/pricing"
	awsprovider "preflight/providers/aws"
)

func TestNoCharge_EveryPartIsOneADesignCanName_AndIsCited(t *testing.T) {
	facts, err := pricing.LoadNoCharge()
	if err != nil {
		t.Fatal(err)
	}
	services, err := awsprovider.LoadServices()
	if err != nil {
		t.Fatal(err)
	}
	known := core.NewServiceCatalogue(services.Services)
	today := time.Now().UTC().AddDate(0, 0, 1).Format(time.DateOnly)
	for _, f := range facts {
		for _, id := range f.Covers {
			if _, ok := known.Service(id); !ok {
				t.Errorf("%s is not in the service directory", id)
			}
		}
		if f.Checked > today {
			t.Errorf("%v: checked %s, which has not come yet", f.Covers, f.Checked)
		}
	}
}

// These cost money, at least in some form or for some of their use. Saying "no charge" would let a budget be met by a
// design that breaks it.
func TestNoCharge_NeverCoversWhatCostsMoney(t *testing.T) {
	facts, err := pricing.LoadNoCharge()
	if err != nil {
		t.Fatal(err)
	}
	free := pricing.Snapshot{ID: "s"}.Table(facts).NoCharge
	if len(free) == 0 {
		t.Fatal("nothing is free of charge, so this test would prove nothing")
	}
	for _, id := range []string{
		"aws_nat_gateway", "aws_eip", "aws_vpc_endpoint", "aws_ec2_transit_gateway", "aws_vpn_connection", "aws_dx_connection",
		"aws_networkfirewall_firewall", "aws_lb", "aws_instance", "aws_db_instance", "aws_s3_bucket", "aws_route53_zone",
	} {
		if _, ok := free[id]; ok {
			t.Errorf("%s is listed as free of charge", id)
		}
	}
}

func TestParseNoCharge_RefusesAnUncitedPart(t *testing.T) {
	good := "no_charge:\n  - covers: [a]\n    url: https://docs.example.test/a\n    quote: There is no charge for this.\n    checked: 2026-01-15\n"
	if _, err := pricing.ParseNoCharge([]byte(good)); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string][2]string{
		"no part":               {"[a]", "[]"},
		"the part twice":        {"[a]", "[a, a]"},
		"not a page":            {"https://docs.example.test/a", "docs"},
		"too few words":         {"There is no charge for this.", "Free of charge."},
		"no day":                {"2026-01-15", "''"},
		"a misspelt key":        {"checked", "cheked"},
		"a day that is not one": {"2026-01-15", "yesterday"},
	} {
		if _, err := pricing.ParseNoCharge([]byte(strings.Replace(good, change[0], change[1], 1))); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestNoCharge_WordsGoneFromThePageAreNotFree(t *testing.T) {
	facts := []pricing.NoCharge{{Covers: []string{"a"}, Unconfirmed: "2026-03-01"}, {Covers: []string{"b"}}}
	free := pricing.Snapshot{ID: "s"}.Table(facts).NoCharge
	if _, ok := free["a"]; ok || len(free) != 1 {
		t.Errorf("free = %v, want only b", free)
	}
}
