package traffic

// With the real Docker and a real Floci that has no access to Docker: what the watch asks is understood, and it understands the answers.
// Off unless PREFLIGHT_LOCALLAB_LIVE is set. It needs the images of Floci and python:3.12-alpine.

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"preflight/validate"
	"preflight/validate/command"
	"preflight/validate/locallab"
)

type realRunner struct{}

func (realRunner) Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error {
	return command.Run(ctx, dir, env, out, out, name, args...)
}

func TestLive_TheWatchUnderstandsDockerAndFloci(t *testing.T) {
	if os.Getenv("PREFLIGHT_LOCALLAB_LIVE") == "" {
		t.Skip("PREFLIGHT_LOCALLAB_LIVE not set")
	}
	docker := func(args ...string) string {
		out, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %v: %v\n%s", args, err, out)
		}
		id := strings.TrimSpace(string(out))
		t.Cleanup(func() { exec.Command("docker", "rm", "-f", "-v", id).Run() })
		return id
	}
	name := "watch-live-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := free.Addr().(*net.TCPAddr).Port
	free.Close()
	docker(locallab.FlociRunArgs(name+"-floci", port, validate.FlociImage())...)
	endpoint := "http://127.0.0.1:" + strconv.Itoa(port)
	for end := time.Now().Add(time.Minute); ; time.Sleep(200 * time.Millisecond) {
		if resp, err := http.Get(endpoint + "/_floci/health"); err == nil {
			resp.Body.Close()
			break
		} else if time.Now().After(end) {
			t.Fatal(err)
		}
	}

	w := New(Config{Doc: design(), Endpoint: endpoint, Region: "us-east-1", Runner: realRunner{}, Streams: map[string]string{"stream": "positions"}})
	defer w.Close()
	put := func(service, target string, in any) {
		t.Helper()
		var out any
		if err := w.ask(t.Context(), service, target, in, &out); err != nil && !strings.Contains(err.Error(), "could not be read") { // an empty answer
			t.Fatalf("%s: %v", target, err)
		}
	}
	type m = map[string]any
	put("kinesis", "Kinesis_20131202.CreateStream", m{"StreamName": "positions", "ShardCount": 2})
	docker("run", "-d", "--name", name+"-worker", "python:3.12-alpine", "python", "-u", "-c", "print('starting')\n{}['lat']")
	docker("run", "-d", "--name", name+"-api", "python:3.12-alpine", "python", "-u", "-c", "import time\nprint('ready')\ntime.sleep(600)")
	run := running()
	run.Containers = map[string]string{"api": name + "-api", "worker": name + "-worker"}
	w.Started(run)
	r := follows(w)
	r.read(3 * time.Second)
	r.wants(t, "worker", "Worker stopped with exit code 1: KeyError: 'lat'")
	r.wants(t, "fn", "") // it never ran, so it has no log
	if s := w.Stopped(t.Context(), "worker"); s == nil || s.ExitCode != 1 || time.Since(s.At).Abs() > time.Minute {
		t.Errorf("stopped %+v", s)
	}
	if got, err := w.LogSince(t.Context(), "api", w.born); err != nil || !slices.Equal(got, []string{"ready"}) || w.Stopped(t.Context(), "api") != nil {
		t.Errorf("api %q, %v", got, err)
	}

	group, stream := "/aws/lambda/writer", "2026/12/27/[$LATEST]12345678"
	put("logs", "Logs_20140328.CreateLogGroup", m{"logGroupName": group})
	put("logs", "Logs_20140328.CreateLogStream", m{"logGroupName": group, "logStreamName": stream})
	put("logs", "Logs_20140328.PutLogEvents", m{"logGroupName": group, "logStreamName": stream,
		"logEvents": []m{{"timestamp": time.Now().UnixMilli(), "message": "[ERROR] KeyError: 'lon'\rTraceback (most recent call last):"}}})
	put("kinesis", "Kinesis_20131202.PutRecords", m{"StreamName": "positions", "Records": []m{{"Data": "YQ==", "PartitionKey": "a"}, {"Data": "Yg==", "PartitionKey": "b"}, {"Data": "Yw==", "PartitionKey": "c"}}})
	r.read(3 * time.Second)
	r.wants(t, "fn", "Writer failed: KeyError: 'lon'")
	if got := r.arrows; got[arrow{"iot", "stream"}].Items != 3 || got[arrow{"stream", "fn"}].Calls != 1 {
		t.Errorf("arrows %+v", got)
	}
}
