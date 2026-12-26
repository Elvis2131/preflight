package candidatefetch

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"preflight/core"
	"preflight/providers"
)

const (
	reviewedFolder  = "providers/aws/services"
	candidateFolder = "providers/aws/candidates"
)

// Connection is two services that a source names together. Which way the data goes, and whether it does, is for a
// person to find out.
type Connection struct {
	One       string   `yaml:"one"`
	OneIDs    []string `yaml:"one_ids,flow"`
	Other     string   `yaml:"other"`
	OtherIDs  []string `yaml:"other_ids,flow"`
	SeenIn    string   `yaml:"seen_in"`
	As        string   `yaml:"as"`
	AnswerNow string   `yaml:"answer_now"`
}

// Contradicts reports whether the reviewed records claim today that there is no such connection.
func (c Connection) Contradicts() bool { return c.AnswerNow != notChecked }

const notChecked = "could not check"

// Candidates is what the two files hold.
type Candidates struct {
	Sources     []Source
	Connections []Connection
	Services    []string // names that nothing in the directory has
}

// Fetch reads the three repositories and leaves out everything the reviewed records under root already have.
func Fetch(client httpClient, root string) (Candidates, error) {
	reviewed := os.DirFS(root + "/" + reviewedFolder)
	data, err := providers.LoadServices(reviewed)
	if err != nil {
		return Candidates{}, fmt.Errorf("reading the reviewed records (run this from the top folder of the repository): %w", err)
	}
	known, err := readDirectory(reviewed)
	if err != nil {
		return Candidates{}, err
	}
	f, err := fetch(client)
	if err != nil {
		return Candidates{}, err
	}
	cat := core.NewServiceCatalogue(data.Services)
	out := Candidates{Sources: f.sources}
	for _, m := range f.mentions {
		c := Connection{One: m.one.name, OneIDs: known.ids(m.one), Other: m.other.name, OtherIDs: known.ids(m.other), SeenIn: m.where, As: m.as}
		if len(c.OneIDs) == 0 || len(c.OtherIDs) == 0 {
			continue // Services lists the one without an entry, and it needs that first
		}
		answer, documented := answerNow(cat, c.OneIDs, c.OtherIDs)
		if c.AnswerNow = answer; !documented {
			out.Connections = append(out.Connections, c)
		}
	}
	for _, s := range f.services {
		if len(known.ids(s)) == 0 {
			out.Services = append(out.Services, s.name)
		}
	}
	slices.SortFunc(out.Connections, func(a, b Connection) int {
		return cmp.Or(cmp.Compare(a.One, b.One), cmp.Compare(a.Other, b.Other), cmp.Compare(a.SeenIn, b.SeenIn))
	})
	slices.Sort(out.Services)
	out.Services = slices.Compact(out.Services)
	return out, nil
}

// answerNow is the boldest thing the reviewed records say about two services today, in either direction. A pair that
// already has a record, or that is not about traffic, needs no candidate.
func answerNow(cat core.ServiceCatalogue, one, other []string) (answer string, documented bool) {
	answer = notChecked
	for _, a := range one {
		for _, b := range other {
			for _, q := range []core.ConnectionQuestion{
				{Source: core.ConnectionEnd{ServiceID: a}, Target: core.ConnectionEnd{ServiceID: b}, Edge: core.EdgeTypeRoutesTo},
				{Source: core.ConnectionEnd{ServiceID: b}, Target: core.ConnectionEnd{ServiceID: a}, Edge: core.EdgeTypeRoutesTo},
			} {
				switch core.CheckConnection(cat, q).Verdict {
				case core.ConnectionPossible, core.ConnectionNotTraffic:
					return "", true
				case core.ConnectionNotSupported:
					answer = "not supported"
				case core.ConnectionNoDocumentedPath:
					if answer == notChecked {
						answer = "no documented way"
					}
				}
			}
		}
	}
	return answer, false
}

// directory finds the ids that go by a name. A key with a dash in front is the service part of a resource type, such
// as wafv2 in aws_wafv2_web_acl.
type directory map[string][]string

func readDirectory(reviewed fs.FS) (directory, error) {
	content, err := fs.ReadFile(reviewed, "_directory.yaml")
	if err != nil {
		return nil, err
	}
	var file struct {
		Identities []struct {
			ID         string   `yaml:"id"`
			Name       string   `yaml:"name"`
			AlsoCalled []string `yaml:"also_called"`
		} `yaml:"identities"`
	}
	if err := yaml.Unmarshal(content, &file); err != nil {
		return nil, err
	}
	d := directory{}
	for _, i := range file.Identities {
		for _, name := range append([]string{i.ID, strings.TrimPrefix(i.ID, "aws_service:"), i.Name}, i.AlsoCalled...) {
			if key := simple(name); !slices.Contains(d[key], i.ID) {
				d[key] = append(d[key], i.ID)
			}
		}
		if parts := strings.Split(i.ID, "_"); len(parts) > 2 {
			d["-"+parts[1]] = append(d["-"+parts[1]], i.ID)
		}
	}
	return d, nil
}

// ids looks for the exact name first: AWS::S3::Bucket is aws_s3_bucket.
func (d directory) ids(u upstream) []string {
	if ids := d[simple(u.name)]; len(ids) > 0 {
		return ids
	}
	var ids []string
	for _, prefix := range []string{"", "-"} {
		for _, name := range u.aliases {
			ids = append(ids, d[prefix+simple(name)]...)
		}
		if len(ids) > 0 {
			break
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// simple is a name without the owner, spaces and punctuation, which every source writes differently.
func simple(name string) string {
	name = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, strings.ToLower(name))
	return strings.TrimPrefix(strings.TrimPrefix(name, "amazon"), "aws")
}

const header = `# Candidates, not facts. "go run ./cmd/runnerd -fetch-candidates" writes this file anew each time, and no answer ever
# depends on it. To use an entry, read the AWS documentation and write a record with its quote (providers/README.md).
`

// Write replaces the two files in the candidate folder under root. It cannot reach any other file: it only opens these
// two names, inside that folder, and it removes what is there first, so a link in their place is not followed.
func (c Candidates) Write(root string) error {
	repo, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer repo.Close()
	if err := repo.Mkdir(candidateFolder, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	if info, err := repo.Lstat(candidateFolder); err != nil || !info.IsDir() {
		return fmt.Errorf("%s is not a folder of its own: %v", candidateFolder, err)
	}
	folder, err := repo.OpenRoot(candidateFolder)
	if err != nil {
		return err
	}
	defer folder.Close()

	for _, file := range []struct {
		name, about string
		content     any
	}{
		{"connections.yaml", `# Pairs of services that one of AWS's own tools names together, without a record of a connection between them.
# seen_in profiles.json: a SAM connector gives the first one access to the second, of the kind in "as".
# seen_in api-models-aws: the API of the first one takes the ARN of a resource of the second, as the types in "as".
# answer_now is what Preflight says about the two today. Read the ones first that are not "could not check": either
# the record is wrong, or the source means something else.
`, struct {
			Sources     []Source     `yaml:"sources"`
			Connections []Connection `yaml:"connections"`
		}{c.Sources, c.Connections}},
		{"services.yaml", `# AWS services that have an API, and no entry under this name in ../services/_directory.yaml.
`, struct {
			Sources  []Source `yaml:"sources"`
			Services []string `yaml:"services"`
		}{c.Sources, c.Services}},
	} {
		var content bytes.Buffer
		content.WriteString(header + file.about)
		enc := yaml.NewEncoder(&content)
		enc.SetIndent(2)
		if err := enc.Encode(file.content); err != nil {
			return err
		}
		if err := folder.Remove(file.name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		f, err := folder.OpenFile(file.name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		if _, err := f.Write(content.Bytes()); err != nil {
			return errors.Join(err, f.Close())
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	return nil
}
