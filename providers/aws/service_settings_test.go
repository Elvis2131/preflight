package aws_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"

	"preflight/core"
	"preflight/providers"
	"preflight/providers/aws"
)

// The whole set, so a mistyped key in one of the files (which the loader does not notice) shows up here.
func TestServiceSettings(t *testing.T) {
	want := map[string][]providers.ServiceSettingSource{
		"aws_db_instance":                   {{Key: "engine", SourceAttribute: "engine"}},
		"aws_lb":                            {{Key: "load_balancer_type", SourceAttribute: "load_balancer_type", Default: "application", CanvasSizing: "load_balancer_type"}},
		"aws_elasticache_replication_group": {{Key: "deployment", Always: "node_based"}, {Key: "engine", SourceAttribute: "engine", Default: "redis"}},
		"aws_elasticache_serverless_cache":  {{Key: "deployment", Always: "serverless"}, {Key: "engine", SourceAttribute: "engine"}},
		"aws_rds_cluster":                   {{Key: "engine", SourceAttribute: "engine"}},
		"aws_lambda_function":               {{Key: "vpc_attached", SourceAttribute: "vpc_config.subnet_ids", TrueWhenListed: true, Default: "false", DefaultUnless: "capacity_provider_config"}},
	}
	reg, err := aws.Load()
	if err != nil {
		t.Fatal(err)
	}
	for typ, m := range reg {
		w, ok := want[typ]
		if !ok {
			if len(m.ServiceSettings) > 0 {
				t.Errorf("%s has settings this test does not list: %+v", typ, m.ServiceSettings)
			}
			continue
		}
		if len(m.ServiceSettings) != len(w) {
			t.Errorf("%s has %d settings, want %d", typ, len(m.ServiceSettings), len(w))
			continue
		}
		for i, got := range m.ServiceSettings {
			if got.Citation == "" {
				t.Errorf("%s %s: no citation", typ, got.Key)
			}
			got.Citation = ""
			if got != w[i] {
				t.Errorf("%s: got %+v, want %+v", typ, got, w[i])
			}
		}
	}
}

// A service record says which settings change an answer; the resource mapping says where Terraform states them. If the
// two drift apart, a stated setting never reaches the evaluator, or reaches it as a value nobody reviewed.
func TestServiceSettings_AgreeWithTheServiceRecords(t *testing.T) {
	attribute := map[string]map[string]string{} // record id -> setting key -> terraform attribute
	files, err := filepath.Glob("services/[^_]*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var rec struct {
			ID       string `yaml:"id"`
			Settings []struct {
				Key                string `yaml:"key"`
				TerraformAttribute string `yaml:"terraform_attribute"`
			} `yaml:"settings"`
		}
		if err := yaml.Unmarshal(raw, &rec); err != nil {
			t.Fatal(err)
		}
		attribute[rec.ID] = map[string]string{}
		for _, s := range rec.Settings {
			attribute[rec.ID][s.Key] = s.TerraformAttribute
		}
	}

	reg, err := aws.Load()
	if err != nil {
		t.Fatal(err)
	}
	data, err := aws.LoadServices()
	if err != nil {
		t.Fatal(err)
	}
	cat := core.NewServiceCatalogue(data.AsWritten) // the mapping and the records are compared as people wrote them
	compared := 0
	for typ, m := range reg {
		s, ok := cat.Service(typ)
		if !ok || s.Record == nil {
			continue
		}
		mapped := map[string]providers.ServiceSettingSource{}
		for _, src := range m.ServiceSettings {
			mapped[src.Key] = src
		}
		for _, setting := range s.Record.Settings {
			if s.States[setting.Key] != "" {
				continue // the identity itself settles it
			}
			src, ok := mapped[setting.Key]
			if !ok {
				t.Errorf("%s: its record depends on %q, which the mapping never reads", typ, setting.Key)
				continue
			}
			compared++
			if want := attribute[s.Record.ID][setting.Key]; src.SourceAttribute != want {
				t.Errorf("%s: the mapping reads %q from %q, the record says %q", typ, setting.Key, src.SourceAttribute, want)
			}
			for _, value := range []string{src.Default, src.Always} {
				if value != "" && !slices.ContainsFunc(setting.Values, func(v core.SettingValue) bool { return v.Value == value }) {
					t.Errorf("%s: the mapping gives %q the value %q, which the record does not list", typ, setting.Key, value)
				}
			}
		}
	}
	if compared < 3 {
		t.Errorf("only %d settings compared", compared)
	}
}
