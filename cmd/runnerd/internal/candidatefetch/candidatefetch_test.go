package candidatefetch

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/providers"
)

const commit = "0123456789abcdef0123456789abcdef01234567"

// github stands in for the three downloads: repository name to the files in it.
type github struct {
	files    map[string]map[string]string
	status   int
	cutShort bool
	noCommit bool
}

func (g github) Get(url string) (*http.Response, error) {
	name, _, ok := strings.Cut(strings.TrimPrefix(url, "https://codeload.github.com/"), "/tar.gz/refs/heads/")
	if !ok || g.files[name] == nil {
		return nil, errors.New("not a page this may read: " + url)
	}
	var packed bytes.Buffer
	zipped := gzip.NewWriter(&packed)
	archive := tar.NewWriter(zipped)
	if !g.noCommit {
		if err := archive.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": commit}}); err != nil {
			return nil, err
		}
	}
	for _, path := range slices.Sorted(maps.Keys(g.files[name])) {
		content := g.files[name][path]
		if err := archive.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "top-folder/" + path, Mode: 0o644, Size: int64(len(content))}); err != nil {
			return nil, err
		}
		if _, err := archive.Write([]byte(content)); err != nil {
			return nil, err
		}
	}
	if err := errors.Join(archive.Close(), zipped.Close()); err != nil {
		return nil, err
	}
	body := packed.Bytes()
	if g.cutShort {
		body = body[:len(body)/2]
	}
	status := http.StatusOK
	if g.status != 0 {
		status = g.status
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body))}, nil
}

func model(id, title, namespace, more string) string {
	return `{"smithy": "2.0", "shapes": {"com.amazonaws.x#X": {"type": "service", "traits": {"smithy.api#title": "` + title +
		`", "aws.api#service": {"sdkId": "` + id + `", "arnNamespace": "` + namespace + `"}}}` + more + `}}`
}

func pattern(shape, pattern string) string {
	return `, "com.amazonaws.x#` + shape + `": {"type": "string", "traits": {"smithy.api#pattern": "` + pattern + `"}}`
}

func small() map[string]map[string]string {
	files := map[string]map[string]string{
		samConnectors.name: {"samtranslator/model/connector_profiles/profiles.json": `{"Permissions": {
			"AWS::S3::Bucket": {"AWS::Lambda::Function": {"Properties": {"AccessCategories": {"Write": {}}}}},
			"AWS::Lambda::Function": {"AWS::Location::PlaceIndex": {"Properties": {"AccessCategories": {"Write": {}, "Read": {}}}}}}}`},
		apiModels.name: {
			"README.md": "not a model",
			"models/location/service/2020/location.json":  model("Location", "Amazon Location Service", "geo", ""),
			"models/kinesis/service/2013/kinesis.json":    model("Kinesis", "Amazon Kinesis", "kinesis", ""),
			"models/polly/service/2016/polly.json":        model("Polly", "Amazon Polly", "polly", pattern("OldArn", "^arn:aws:s3:")),
			"models/polly/service/2017/polly.json":        model("Polly", "Amazon Polly", "polly", pattern("StreamArn", "^arn:(aws|aws-cn):kinesis:[a-z0-9-]*:")+pattern("OwnArn", "^arn:aws:polly:")+pattern("KeyArn", "^arn:aws:kinesis:")),
			"models/newthing/service/2030/newthing.json":  model("New Thing", "Amazon New Thing", "newthing", pattern("StreamArn", "^arn:aws:kinesis:")),
			"models/elsewhere/service/2030/something.txt": "not a model",
		},
		botocore.name: {
			"botocore/data/polly/2016/service-2.json":    `{"metadata": {"serviceFullName": "Amazon Polly", "serviceId": "Polly"}}`,
			"botocore/data/newthing/2030/service-2.json": `{"metadata": {"serviceFullName": "Amazon New Thing", "serviceId": "New Thing"}, "operations": {}}`,
		},
	}
	for name := range files {
		files[name]["LICENSE"] = "\n        Apache License\n        Version 2.0, January 2004\n"
	}
	return files
}

// checkout is a copy of the real records that a test may change.
func checkout(t *testing.T) (root string) {
	t.Helper()
	root = t.TempDir()
	if err := os.CopyFS(filepath.Join(root, "providers/aws"), os.DirFS("../../../../providers/aws")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, candidateFolder)); err != nil {
		t.Fatal(err)
	}
	return root
}

func run(t *testing.T, root string, g github) Candidates {
	t.Helper()
	c, err := Fetch(g, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Write(root); err != nil {
		t.Fatal(err)
	}
	return c
}

func read(t *testing.T, path ...string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func load(t *testing.T, root string) core.ServiceCatalogue {
	t.Helper()
	data, err := providers.LoadServices(os.DirFS(filepath.Join(root, reviewedFolder)))
	if err != nil {
		t.Fatal(err)
	}
	return core.NewServiceCatalogue(data.Services)
}

func TestFetch(t *testing.T) {
	root := checkout(t)
	c := run(t, root, github{files: small()})
	// S3 to Lambda has a record already, and New Thing needs an entry in the directory first.
	want := []Connection{
		{One: "AWS::Lambda::Function", OneIDs: []string{"aws_lambda_function"}, Other: "AWS::Location::PlaceIndex", OtherIDs: []string{"aws_service:location-service"},
			SeenIn: "aws/serverless-application-model/samtranslator/model/connector_profiles/profiles.json", As: "Read, Write", AnswerNow: notChecked},
		{One: "Amazon Polly", OneIDs: []string{"aws_service:polly"}, Other: "Amazon Kinesis", OtherIDs: []string{"aws_kinesis_stream"},
			SeenIn: "aws/api-models-aws/models/polly/service/2017/polly.json", As: "KeyArn, StreamArn", AnswerNow: notChecked},
	}
	if !reflect.DeepEqual(c.Connections, want) {
		t.Errorf("got  %+v\nwant %+v", c.Connections, want)
	}
	if !slices.Equal(c.Services, []string{"Amazon New Thing"}) {
		t.Errorf("got %q", c.Services)
	}
	connections := read(t, root, candidateFolder, "connections.yaml")
	for _, says := range []string{"# Candidates, not facts.", "revision: " + commit, "licence: Apache-2.0", "one: Amazon Polly"} {
		if !strings.Contains(connections, says) {
			t.Errorf("connections.yaml does not say %q", says)
		}
	}
	for range 5 {
		if run(t, root, github{files: small()}); read(t, root, candidateFolder, "connections.yaml") != connections {
			t.Fatal("the same sources gave another file")
		}
	}
}

// A source that names two services which the records say cannot connect is the most useful thing this can find.
func TestFetch_SaysWhenARecordClaimsOtherwise(t *testing.T) {
	root := checkout(t)
	cat := load(t, root)
	verdict := func(from, to string) core.ConnectionVerdict {
		return core.CheckConnection(cat, core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: from}, Target: core.ConnectionEnd{ServiceID: to}, Edge: core.EdgeTypeRoutesTo}).Verdict
	}
	var warned [2]string
	for _, a := range cat.IDs() {
		for _, b := range cat.IDs() {
			if warned[0] == "" && verdict(a, b) == core.ConnectionNoDocumentedPath && verdict(b, a) == core.ConnectionNotAssessable {
				warned = [2]string{a, b}
			}
		}
	}
	if warned[0] == "" {
		t.Fatal("the records no longer warn about any pair in one direction only, so this test needs another start")
	}
	files := small()
	files[samConnectors.name]["samtranslator/model/connector_profiles/profiles.json"] = `{"Permissions": {"` + warned[0] + `": {"` + warned[1] + `": {}}}}`
	c, err := Fetch(github{files: files}, root)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(c.Connections, func(c Connection) bool { return c.One == warned[0] })
	if i < 0 || !c.Connections[i].Contradicts() || c.Connections[i].AnswerNow != "no documented way" {
		t.Errorf("%v: got %+v", warned, c.Connections)
	}
}

func TestFetch_AllOrNothing(t *testing.T) {
	with := func(name, path, content string) map[string]map[string]string {
		files := small()
		if path == "" {
			files[name] = map[string]string{"LICENSE": files[name]["LICENSE"]}
		} else {
			files[name][path] = content
		}
		return files
	}
	for name, g := range map[string]github{
		"an error":             {files: small(), status: http.StatusBadGateway},
		"cut short":            {files: small(), cutShort: true},
		"no commit":            {files: small(), noCommit: true},
		"unreachable":          {},
		"connectors moved":     {files: with(samConnectors.name, "", "")},
		"models moved":         {files: with(apiModels.name, "", "")},
		"service names moved":  {files: with(botocore.name, "", "")},
		"connectors are empty": {files: with(samConnectors.name, "samtranslator/model/connector_profiles/profiles.json", "{}")},
		"another licence":      {files: with(botocore.name, "LICENSE", "All rights reserved. See also: Apache License Version 2.0, January 2004")},
	} {
		c, err := Fetch(g, checkout(t))
		if err == nil {
			t.Errorf("%s: got %+v and no error", name, c)
		}
		t.Logf("%s: %v", name, err)
	}
}

// everything maps each file under root to its content, and each link to where it points.
func everything(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			to, err := os.Readlink(path)
			out[path] = "link to " + to
			return err
		}
		content, err := os.ReadFile(path)
		out[path] = string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestWrite_NeverChangesAReviewedFile(t *testing.T) {
	hostile := small()
	hostile[apiModels.name]["models/polly/service/2017/polly.json"] = model("Polly", `../../services/lambda.yaml\n- id: aws_lambda_function`, "polly", pattern("A", "^arn:aws:kinesis:"))
	hostile[botocore.name]["botocore/data/../../../providers/aws/services/2030/service-2.json"] = `{"metadata": {"serviceFullName": "../services/sqs.yaml"}}`
	for name, c := range map[string]struct {
		files   map[string]map[string]string
		prepare func(folder, reviewed string) error
		refused bool
	}{
		"first time":    {files: small()},
		"hostile names": {files: hostile},
		"links to reviewed files": {files: small(), prepare: func(folder, reviewed string) error {
			return errors.Join(os.Mkdir(folder, 0o755),
				os.Symlink(filepath.Join(reviewed, "lambda.yaml"), filepath.Join(folder, "connections.yaml")),
				os.Link(filepath.Join(reviewed, "sqs.yaml"), filepath.Join(folder, "services.yaml")))
		}},
		"the folder is the reviewed one": {files: small(), refused: true, prepare: func(folder, _ string) error { return os.Symlink("services", folder) }},
	} {
		t.Run(name, func(t *testing.T) {
			root := checkout(t)
			folder := filepath.Join(root, candidateFolder)
			if c.prepare != nil {
				if err := c.prepare(folder, filepath.Join(root, reviewedFolder)); err != nil {
					t.Fatal(err)
				}
			}
			before := everything(t, root)
			found, err := Fetch(github{files: c.files}, root)
			if err != nil {
				t.Fatal(err)
			}
			if err := found.Write(root); (err != nil) != c.refused {
				t.Fatalf("got %v", err)
			}
			after := everything(t, root)
			for _, all := range []map[string]string{before, after} {
				if !c.refused {
					delete(all, filepath.Join(folder, "connections.yaml"))
					delete(all, filepath.Join(folder, "services.yaml"))
				}
			}
			if !maps.Equal(before, after) {
				t.Error("something outside the two candidate files has changed")
			}
			if len(before) < 80 {
				t.Errorf("only %d files compared", len(before))
			}
		})
	}
}

func TestCandidates_OnlyEverGiveCouldNotCheck(t *testing.T) {
	root := checkout(t)
	before := load(t, root)
	c := run(t, root, github{files: small()})
	cat := load(t, root)
	if !reflect.DeepEqual(cat, before) {
		t.Error("the candidates changed what the engine knows")
	}
	unknown := func(from, to string) {
		t.Helper()
		for _, purpose := range append([]string{""}, core.ConnectionUses()...) {
			got := core.CheckConnection(cat, core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: from}, Target: core.ConnectionEnd{ServiceID: to}, Edge: core.EdgeTypeRoutesTo, Purpose: purpose})
			if got.Verdict != core.ConnectionNotAssessable {
				t.Errorf("%s -> %s %q: got %s: %s", from, to, purpose, got.Verdict, got.Reason)
			}
		}
	}
	if len(c.Connections) == 0 {
		t.Fatal("no candidates")
	}
	for _, candidate := range c.Connections {
		unknown(candidate.OneIDs[0], candidate.OtherIDs[0])
		unknown(candidate.OtherIDs[0], candidate.OneIDs[0])
	}

	// Copying the file over is not a way round a person: the loader wants a record with a citation.
	reviewed := filepath.Join(root, reviewedFolder)
	for _, name := range []string{"connections.yaml", "services.yaml"} {
		pasted := filepath.Join(reviewed, name)
		if err := os.WriteFile(pasted, []byte(read(t, root, candidateFolder, name)), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := providers.LoadServices(os.DirFS(reviewed)); err == nil {
			t.Errorf("%s was accepted as a record", name)
		}
		if err := os.Remove(pasted); err != nil {
			t.Fatal(err)
		}
	}

	// Giving a new service its entry in the directory gives it a name, and nothing else.
	directory := filepath.Join(reviewed, "_directory.yaml")
	entry := "\n  - id: aws_service:new-thing\n    name: " + c.Services[0] + "\n"
	if err := os.WriteFile(directory, []byte(strings.TrimRight(read(t, directory), "\n")+entry), 0o644); err != nil {
		t.Fatal(err)
	}
	cat = load(t, root)
	for _, id := range cat.IDs() {
		if s, _ := cat.Service(id); s.Role == "" {
			unknown("aws_service:new-thing", id)
			unknown(id, "aws_service:new-thing")
		}
	}
}
