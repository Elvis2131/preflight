package aws

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/providers"
)

// The resources that join two services: each names services the directory has, and the page that says so.
func TestStatedConnections_NameKnownServicesAndTheirPages(t *testing.T) {
	registry, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cat := core.NewServiceCatalogue(loadServices(t).AsWritten)
	page := regexp.MustCompile(`docs\.aws\.amazon\.com/\S+`)
	var types []string
	for resourceType, m := range registry {
		for _, c := range m.StatesConnections {
			types = append(types, resourceType)
			where := resourceType + "." + c.Name
			if !page.MatchString(c.Citation) || !strings.Contains(c.Citation, `"`) || !strings.Contains(c.Citation, "(fetched 20") {
				t.Errorf("%s: the citation needs an AWS page, its words and the day it was read: %s", where, c.Citation)
			}
			if c.Purpose == "" {
				t.Errorf("%s: this resource says why it joins the two, so the mapping should", where)
			}
			for _, e := range []providers.ConnectionEnd{c.From, c.To} {
				if e.Service != nil {
					if _, ok := cat.Service(e.Service.ID); !ok {
						t.Errorf("%s: %s is not in the service directory", where, e.Service.ID)
					}
				}
				for standIn := range e.Through {
					if _, mapped := registry.Lookup(standIn); mapped {
						t.Errorf("%s: %s is a component of its own, so it cannot stand for another", where, standIn)
					}
				}
			}
		}
	}
	slices.Sort(types)
	want := []string{"aws_cloudwatch_event_target", "aws_lambda_event_source_mapping", "aws_pipes_pipe", "aws_s3_bucket_notification", "aws_sns_topic_subscription"}
	if got := slices.Compact(types); !slices.Equal(got, want) {
		t.Errorf("resources that state a connection: %v, want %v", got, want)
	}
}
