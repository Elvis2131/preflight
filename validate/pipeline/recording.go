package pipeline

// How the calls of linked code to the local AWS are seen (validate/traffic). The code of each part gets an address of its own that leads
// to a recorder in this process, and the recorder passes everything on to the one local AWS:
//
//	Preflight's own Floci      app -> floci-<part>:4566 (Toxiproxy, for faults) -> recorder -> Floci
//	a server on this computer  app or function -> host.docker.internal:<port of this part> -> recorder -> the server
//	                           (a function gets the IP address of that name)
//
// A container must be able to reach the recorder. That is tried before anything counts on it. Where it does not work, and for a server on
// another computer, everything is connected as it would be without a recorder, and the parts are said to be unseen.

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"net/url"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	awsprovider "preflight/providers/aws"
	"preflight/validate/appbuild"
	"preflight/validate/apprun"
	"preflight/validate/command"
	"preflight/validate/locallab"
	"preflight/validate/traffic"
)

const (
	// reachLimit is how long trying to reach the recorder may take. The first time, Docker fetches the image for it.
	reachLimit = 60 * time.Second

	unseenElsewhere = "Your Floci server is not at localhost, so this code calls it directly and Preflight cannot see the calls."
	unseenHere      = "A container on this computer cannot reach Preflight, so the calls of this code cannot be seen."
	noticeUnseen    = "The drawing will not show the calls of your apps, because a container on this computer cannot reach Preflight. Your apps work all the same."
)

// recording is how the calls of the code of one environment are seen, or why they are not.
type recording struct {
	rec *traffic.Recorder
	// own is the address of the local AWS that only the code of a canvas node gets. It is empty when nothing is seen.
	own map[string]string
	// ofFunctions is the same address for code that runs as a function, by IP where that is known. The host name is no use to the S3 clients
	// of the AWS SDKs: they put the bucket in front of it, and "receipts.host.docker.internal" is nobody (tried with Docker Desktop 29.8 on
	// 2026-12-27). For an endpoint with an IP they put it in the path: in the endpoint rules of S3 that all of them follow, "isIp" leads to
	// "{url#scheme}://{url#authority}{url#normalizedPath}{Bucket}" and without it to "{url#scheme}://{Bucket}.{url#authority}{url#path}"
	// (botocore/data/s3/2006-03-01/endpoint-rule-set-1.json of github.com/boto/botocore, fetched 2026-12-27). Floci's own name works for a
	// function, as Floci answers for every name that ends in it (EmbeddedDnsServer, Floci 2.2.0).
	ofFunctions map[string]string
	upstream    string // where the proxy in front of the managed Floci leads
	why         string // why the calls cannot be seen
	notice      string // what the person has to know of that
}

func (r *recording) close() {
	if r != nil && r.rec != nil {
		r.rec.Close()
	}
}

var unsafeInName = regexp.MustCompile(`[^a-z0-9]+`)

// aliasFor is the name that only the code of a node has for the local AWS, in the network of the apps.
func aliasFor(node string) string {
	safe := unsafeInName.ReplaceAllString(strings.ToLower(node), "-")
	safe = cmp.Or(strings.Trim(safe[:min(len(safe), 24)], "-"), "app")
	sum := sha256.Sum256([]byte(node)) // two nodes can be the same without what is not safe
	return fmt.Sprintf("%s-%s-%x", apprun.FlociAlias, safe, sum[:3])
}

// record opens the recorder for the code of nodes and tries whether a container reaches it.
func (a *AppsStage) record(ctx context.Context, env locallab.StageEnv, nodes []string) *recording {
	endpoint, host := lambdaOf(env).endpoint, apprun.FlociAlias+":4566"
	external := env.ExternalEndpoint != ""
	if external {
		norm, err := awsprovider.NormalizeFlociEndpoint(env.ExternalEndpoint)
		if err != nil || !awsprovider.FlociEndpointIsLoopback(norm) {
			return &recording{why: unseenElsewhere}
		}
		u, err := url.Parse(awsprovider.FlociEndpointForContainers(norm))
		if err != nil {
			return &recording{why: unseenElsewhere}
		}
		endpoint, host = norm, u.Host
	}
	failed := &recording{why: unseenHere, notice: noticeUnseen}
	onLinux := locallab.EngineOnLinux(ctx, a.runRunner(), cmp.Or(a.HostOS, runtime.GOOS))
	bind := "127.0.0.1"
	if onLinux {
		bind = a.bridge(ctx)
	}
	rec, err := traffic.NewRecorder(endpoint, host, bind)
	if err != nil {
		return failed
	}
	out := &recording{rec: rec, own: map[string]string{}}
	var ports []int
	listen := func(node string) string {
		port, lerr := rec.Listen(node)
		if lerr != nil {
			err = lerr
		}
		ports = append(ports, port)
		return awsprovider.ContainerHost + ":" + strconv.Itoa(port)
	}
	if external {
		rec.Name(awsprovider.ContainerHost, "")
		for _, node := range nodes {
			out.own[node] = "http://" + listen(node)
		}
	} else {
		out.upstream = listen("")
		for _, node := range nodes {
			alias := aliasFor(node)
			rec.Name(alias, node)
			out.own[node] = "http://" + alias + ":4566"
		}
	}
	if err != nil {
		rec.Close()
		return failed
	}
	ip, reached := a.reaches(ctx, env.Lab.RunID, rec, ports, onLinux)
	if !reached {
		rec.Close()
		return failed
	}
	out.ofFunctions = out.own
	if external && ip != "" {
		rec.Name(ip, "")
		out.ofFunctions = map[string]string{}
		for node, at := range out.own {
			out.ofFunctions[node] = strings.Replace(at, awsprovider.ContainerHost, ip, 1)
		}
	}
	return out
}

// bridge is the address that this computer has in Docker's default network, "" when that is not known. "By default, host-gateway resolves
// to the IPv4 address of the default bridge" (https://docs.docker.com/reference/cli/dockerd/, read 2026-12-27).
func (a *AppsStage) bridge(ctx context.Context) string {
	var out bytes.Buffer
	if err := a.runRunner().Run(ctx, "", appbuild.DockerEnv(), &out, "docker", "network", "inspect", "--format", "{{range .IPAM.Config}}{{.Gateway}} {{end}}", "bridge"); err != nil {
		return ""
	}
	for _, f := range strings.Fields(out.String()) {
		if ip := net.ParseIP(f); ip != nil && ip.To4() != nil && (ip.IsPrivate() || ip.IsLoopback()) {
			return f
		}
	}
	return ""
}

// reaches reports whether a container gets the word of the recorder at each of ports, and at which IP address: "" when that is none that
// code may be given (apprun.CheckEnvOwn). With Docker Engine on Linux it asks from a network of its own, as the apps will be in one: a
// firewall can treat that in another way than Docker's default network.
func (a *AppsStage) reaches(ctx context.Context, runID string, rec *traffic.Recorder, ports []int, onLinux bool) (ip string, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, reachLimit)
	defer cancel()
	docker := func(ctx context.Context, out io.Writer, args ...string) error {
		return a.runRunner().Run(ctx, "", appbuild.DockerEnv(), out, "docker", args...)
	}
	path, word := rec.Probe()
	name := "preflight-reach-" + word
	args := []string{"run", "--rm", "--name", name, "--label", "preflight.run=" + runID, "--security-opt", "no-new-privileges",
		"--add-host", awsprovider.ContainerHost + ":host-gateway"}
	remove := func(args ...string) {
		rctx, cancel := command.Removal(ctx)
		defer cancel()
		_ = docker(rctx, io.Discard, args...)
	}
	if onLinux {
		if docker(ctx, io.Discard, "network", "create", "--label", "preflight.run="+runID, name) != nil {
			return "", false
		}
		defer remove("network", "rm", name)
		args = append(args, "--network", name)
	}
	// remote_ip: "The remote IP address of the most recently done connection - can be either IPv4 or IPv6."
	// (https://curl.se/docs/manpage.html, fetched 2026-12-27)
	args = append(args, CurlImage, "-4", "-sS", "--fail-early", "-m", "10", "-w", "%{remote_ip}\n")
	for _, p := range ports {
		args = append(args, "http://"+awsprovider.ContainerHost+":"+strconv.Itoa(p)+path)
	}
	var out bytes.Buffer
	if err := docker(ctx, &out, args...); err != nil {
		remove("rm", "-f", name) // one that was cut off runs on
		return "", false
	}
	for _, line := range strings.Fields(out.String()) {
		if at := net.ParseIP(line); at != nil && at.To4() != nil && at.IsPrivate() {
			ip = line
		}
	}
	return ip, strings.Count(out.String(), word) == len(ports)
}

// portOf is the port of an address, 0 when it has none.
func portOf(address string) int {
	u, err := url.Parse(address)
	if err != nil {
		return 0
	}
	port, _ := strconv.Atoi(u.Port())
	return port
}
