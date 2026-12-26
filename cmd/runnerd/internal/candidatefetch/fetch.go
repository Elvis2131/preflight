// Package candidatefetch looks in three public AWS repositories for connections and services that the reviewed
// records do not have, and writes them down as a reading list (ADR-011). It is private to cmd/runnerd, like
// pricingfetch: nothing on the assessment path can import it, and nothing there reads what it writes.
//
// All three repositories have the Apache-2.0 licence and are read as one download each, without signing in. A
// candidate says only that one of AWS's own tools mentions two services together. That is no proof that a
// connection works, and its absence proves nothing either.
package candidatefetch

import (
	"archive/tar"
	"cmp"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

type httpClient interface {
	Get(url string) (*http.Response, error)
}

// repository is one source, and the files in it that matter.
type repository struct {
	name, branch string
	wanted       *regexp.Regexp
}

var (
	// The pairs of resources that a SAM connector can join, with the kind of access it grants.
	samConnectors = repository{"aws/serverless-application-model", "develop", regexp.MustCompile(`^samtranslator/model/connector_profiles/profiles\.json$`)}
	// The model of every AWS API. A field that only takes the ARN of another service's resource names that service.
	apiModels = repository{"aws/api-models-aws", "main", regexp.MustCompile(`^models/([^/]+)/service/([^/]+)/[^/]+\.json$`)}
	// The names of all services.
	botocore = repository{"boto/botocore", "develop", regexp.MustCompile(`^botocore/data/([^/]+)/([^/]+)/service-2\.json$`)}
)

// Source is a repository as it was read.
type Source struct {
	Repository string `yaml:"repository"`
	Revision   string `yaml:"revision"`
	Licence    string `yaml:"licence"`
}

// mention is one place where a repository names two services together, in its own words.
type mention struct {
	one, other upstream
	where, as  string
}

// upstream is a service, or one of its resource types, as a repository calls it.
type upstream struct {
	name    string
	aliases []string // other names of the same service
}

// found is everything the repositories say.
type found struct {
	sources  []Source
	mentions []mention
	services []upstream
}

func fetch(client httpClient) (found, error) {
	var out found
	models := map[string]apiModel{}
	names := map[string]botocoreService{}
	var profiles struct {
		Permissions map[string]map[string]struct {
			Properties struct{ AccessCategories map[string]json.RawMessage }
		}
	}
	for _, r := range []struct {
		repository
		each func(path []string, content io.Reader) error
	}{
		{samConnectors, func(_ []string, content io.Reader) error { return json.NewDecoder(content).Decode(&profiles) }},
		{apiModels, func(path []string, content io.Reader) error { return readModel(models, path, content) }},
		{botocore, func(path []string, content io.Reader) error { return readName(names, path, content) }},
	} {
		revision, err := r.read(client, r.each)
		if err != nil {
			return found{}, fmt.Errorf("%s: %w", r.name, err)
		}
		out.sources = append(out.sources, Source{Repository: "https://github.com/" + r.name, Revision: revision, Licence: "Apache-2.0"})
	}
	if len(profiles.Permissions) == 0 {
		return found{}, fmt.Errorf("%s: no connections in it, so its format has changed", samConnectors.name)
	}

	byNamespace, byCloudFormation := map[string]upstream{}, map[string]upstream{}
	for _, key := range slices.Sorted(maps.Keys(models)) {
		m := models[key]
		s := byNamespace[m.namespace]
		// Several services can share one, as DocumentDB and Neptune do with RDS. The name then says so.
		byNamespace[m.namespace] = upstream{name: strings.TrimPrefix(s.name+" or "+m.name, " or "), aliases: append(s.aliases, m.name, m.id)}
		byCloudFormation[strings.ToLower(cmp.Or(m.cloudFormation, m.id))] = upstream{name: m.name, aliases: []string{m.name, m.id}}
	}
	resource := func(typ string) upstream {
		u := upstream{name: typ}
		if parts := strings.Split(typ, "::"); len(parts) == 3 {
			u.aliases = byCloudFormation[strings.ToLower(parts[1])].aliases
		}
		return u
	}
	for from, all := range profiles.Permissions {
		for to, p := range all {
			access := slices.Sorted(maps.Keys(p.Properties.AccessCategories))
			out.mentions = append(out.mentions, mention{resource(from), resource(to),
				samConnectors.name + "/samtranslator/model/connector_profiles/profiles.json", strings.Join(access, ", ")})
		}
	}
	for _, m := range models {
		for namespace, shapes := range m.takes {
			if other, ok := byNamespace[namespace]; ok && namespace != m.namespace {
				slices.Sort(shapes)
				out.mentions = append(out.mentions, mention{upstream{m.name, []string{m.name, m.id}}, other,
					apiModels.name + "/" + m.path, strings.Join(shapes[:min(len(shapes), 3)], ", ")})
			}
		}
	}
	for _, s := range names {
		out.services = append(out.services, upstream{s.Metadata.ServiceFullName, []string{s.Metadata.ServiceID, s.directory}})
	}
	return out, nil
}

// limits on what a download may contain. On 2026-12-25 the largest of the three unpacked to 187 MB.
const maxUnpacked, maxFile = 2 << 30, 128 << 20

var (
	revisionFormat = regexp.MustCompile(`^[0-9a-f]{40}$`)
	licenceFile    = regexp.MustCompile(`^LICENSE(\.txt)?$`)
	apache2        = regexp.MustCompile(`^\s*Apache License\s+Version 2\.0,`)
)

// read downloads the repository and passes on the files that matter, with the parts of their path. Nothing is
// unpacked to disk. An archive that is cut short is an error, whatever came before the cut.
func (r repository) read(client httpClient, each func(path []string, content io.Reader) error) (revision string, err error) {
	resp, err := client.Get("https://codeload.github.com/" + r.name + "/tar.gz/refs/heads/" + r.branch)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}
	unzipped, err := gzip.NewReader(resp.Body)
	if err != nil {
		return "", err
	}
	archive, files, licensed := tar.NewReader(io.LimitReader(unzipped, maxUnpacked)), 0, false
	for {
		h, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		if h.Typeflag == tar.TypeXGlobalHeader { // git writes the commit here
			revision = h.PAXRecords["comment"]
			continue
		}
		_, path, _ := strings.Cut(h.Name, "/") // below the folder named after the repository
		if licenceFile.MatchString(path) {
			text, err := io.ReadAll(io.LimitReader(archive, 500))
			if err != nil {
				return "", err
			}
			licensed = apache2.Match(text)
			continue
		}
		parts := r.wanted.FindStringSubmatch(path)
		if parts == nil || h.Typeflag != tar.TypeReg {
			continue
		}
		if h.Size > maxFile {
			return "", fmt.Errorf("%s has %d bytes", path, h.Size)
		}
		if err := each(parts, archive); err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
		files++
	}
	if files == 0 {
		return "", errors.New("the files this looks for are not in it any more")
	}
	if !licensed {
		return "", errors.New("it does not have the Apache-2.0 licence any more")
	}
	if !revisionFormat.MatchString(revision) {
		return "", fmt.Errorf("the archive does not say which commit it is: %q", revision)
	}
	return revision, nil
}

// apiModel is what matters of one service in api-models-aws.
type apiModel struct {
	path, version, name, id, namespace, cloudFormation string
	takes                                              map[string][]string // the fields that take an ARN, by its namespace
}

// arnOf finds the service in a pattern like ^arn:(aws|aws-cn):kinesis:[a-z0-9-]*:.
var arnOf = regexp.MustCompile(`arn:[^:]*(?:\([^)]*\))?[^:]*:\(?(?:\?:)?([a-z][a-z0-9|-]*)\)?:`)

func readModel(models map[string]apiModel, path []string, content io.Reader) error {
	var file struct {
		Shapes map[string]struct {
			Type   string `json:"type"`
			Traits struct {
				Title   string `json:"smithy.api#title"`
				Pattern string `json:"smithy.api#pattern"`
				Service *struct {
					SDKID              string `json:"sdkId"`
					ARNNamespace       string `json:"arnNamespace"`
					CloudFormationName string `json:"cloudFormationName"`
				} `json:"aws.api#service"`
			} `json:"traits"`
		} `json:"shapes"`
	}
	if err := json.NewDecoder(content).Decode(&file); err != nil {
		return err
	}
	m := apiModel{path: path[0], version: path[2], takes: map[string][]string{}}
	for shape, s := range file.Shapes {
		if s.Traits.Service != nil && s.Type == "service" {
			m.id, m.namespace, m.cloudFormation = s.Traits.Service.SDKID, s.Traits.Service.ARNNamespace, s.Traits.Service.CloudFormationName
			m.name = cmp.Or(s.Traits.Title, m.id)
		}
		_, shape, _ = strings.Cut(shape, "#")
		for _, match := range arnOf.FindAllStringSubmatch(s.Traits.Pattern, -1) {
			for namespace := range strings.SplitSeq(match[1], "|") {
				if !slices.Contains(m.takes[namespace], shape) {
					m.takes[namespace] = append(m.takes[namespace], shape)
				}
			}
		}
	}
	if m.name != "" && m.version >= models[path[1]].version {
		models[path[1]] = m
	}
	return nil
}

type botocoreService struct {
	directory, version string
	Metadata           struct {
		ServiceFullName string `json:"serviceFullName"`
		ServiceID       string `json:"serviceId"`
	} `json:"metadata"`
}

func readName(names map[string]botocoreService, path []string, content io.Reader) error {
	s := botocoreService{directory: path[1], version: path[2]}
	if err := json.NewDecoder(content).Decode(&s); err != nil {
		return err
	}
	if s.Metadata.ServiceFullName != "" && s.version >= names[s.directory].version {
		names[s.directory] = s
	}
	return nil
}
