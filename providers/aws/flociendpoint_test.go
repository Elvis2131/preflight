package aws

import (
	"errors"
	"strings"
	"testing"
)

func TestNormalizeFlociEndpoint_AcceptsAddressesAFlociServerCanHave(t *testing.T) {
	for in, want := range map[string]string{
		"http://10.0.0.5:4566":           "http://10.0.0.5:4566",
		" http://10.0.0.5:4566/ ":        "http://10.0.0.5:4566",
		"https://floci.internal:8443":    "https://floci.internal:8443",
		"HTTP://Floci.Example.COM:4566":  "http://floci.example.com:4566",
		"http://floci.example.com.:4566": "http://floci.example.com:4566",
		"http://localhost:4566":          "http://localhost:4566",
		"http://127.0.0.1:4566":          "http://127.0.0.1:4566",
		"http://[2001:db8::5]:4566":      "http://[2001:db8::5]:4566",
		"http://192.168.1.20:65535":      "http://192.168.1.20:65535",
	} {
		got, err := NormalizeFlociEndpoint(in)
		if err != nil || got != want {
			t.Errorf("%q -> %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestNormalizeFlociEndpoint_RefusesWhatShouldNeverBeAsked_WithAReason_NeverEchoingCredentials(t *testing.T) {
	cases := map[string]string{
		"":                                    "Enter the address",
		"   ":                                 "Enter the address",
		"not a url":                           "not a web address",
		"ftp://10.0.0.5:4566":                 "http:// or https://",
		"10.0.0.5:4566":                       "web address",
		"http://10.0.0.5":                     "Add the port",
		"http://10.0.0.5:0":                   "port",
		"http://10.0.0.5:99999":               "port",
		"http://10.0.0.5:abc":                 "web address",
		"http://10.0.0.5:4566/v1":             "no path",
		"http://10.0.0.5:4566?x=1":            "no path",
		"http://10.0.0.5:4566#frag":           "no path",
		"http://user:hunter2pw@10.0.0.5:4566": "username or password",
		"http://tokenvalue123@10.0.0.5:4566":  "username or password",

		"https://sqs.us-east-1.amazonaws.com:443":    "AWS address",
		"https://amazonaws.com:443":                  "AWS address",
		"https://s3.cn-north-1.amazonaws.com.cn:443": "AWS address",
		"https://sts.api.aws:443":                    "AWS address",
		"https://console.aws:443":                    "AWS address",
		"https://x.aws.dev:443":                      "AWS address",
		"https://aws.amazon.com:443":                 "AWS address",
		"https://SQS.US-EAST-1.AMAZONAWS.COM.:443":   "AWS address",
		"http://169.254.169.254:80":                  "link-local",
		"http://169.254.1.1:4566":                    "link-local",
		"http://[fe80::1]:4566":                      "link-local",
		"http://[fd00:ec2::254]:80":                  "link-local",
		"http://0.0.0.0:4566":                        "0.0.0.0",
		"http://224.0.0.1:4566":                      "multicast",
	}
	for in, want := range cases {
		got, err := NormalizeFlociEndpoint(in)
		var fe *FlociEndpointError
		if err == nil || !errors.As(err, &fe) {
			t.Errorf("%q was accepted as %q", in, got)
			continue
		}
		if !strings.Contains(fe.Reason, want) {
			t.Errorf("%q: reason %q lacks %q", in, fe.Reason, want)
		}
		for _, secret := range []string{"hunter2pw", "tokenvalue123"} {
			if strings.Contains(fe.Reason, secret) {
				t.Errorf("%q: the reason repeats the credential: %q", in, fe.Reason)
			}
		}
	}
}

func TestFlociEndpointIsLoopback(t *testing.T) {
	for in, want := range map[string]bool{"http://localhost:4566": true, "http://127.0.0.1:4566": true, "http://[::1]:4566": true, "http://127.0.0.2:1": true,
		"http://10.0.0.5:4566": false, "http://floci.example.com:4566": false, "garbage": false} {
		if got := FlociEndpointIsLoopback(in); got != want {
			t.Errorf("FlociEndpointIsLoopback(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestFlociEndpointForContainers(t *testing.T) {
	for in, want := range map[string]string{
		"http://localhost:4566": "http://host.docker.internal:4566", "http://127.0.0.1:4577": "http://host.docker.internal:4577", "https://[::1]:8443": "https://host.docker.internal:8443",
		"http://127.0.0.2:4566": "http://127.0.0.2:4566", "http://10.0.0.5:4566": "http://10.0.0.5:4566", "http://floci.example.com:4566": "http://floci.example.com:4566",
		"http://host.docker.internal:4566": "http://host.docker.internal:4566", "http://localhost.example.com:4566": "http://localhost.example.com:4566",
	} {
		if got := FlociEndpointForContainers(in); got != want {
			t.Errorf("FlociEndpointForContainers(%q) = %q, want %q", in, got, want)
		}
	}
}

// It is only said where it is so: with Docker Desktop a container reaches 127.0.0.1 of its computer.
func TestFlociContainerWarning(t *testing.T) {
	for _, c := range []struct {
		endpoint string
		engine   bool
		says     string
	}{
		{"http://localhost:4566", false, ""}, {"http://127.0.0.1:4566", false, ""}, {"http://10.0.0.5:4566", true, ""}, {"http://host.docker.internal:4566", true, ""},
		{"http://localhost:4566", true, "Docker Engine on Linux"}, {"http://[::1]:4566", true, "Docker Engine on Linux"},
		{"http://[::1]:4566", false, "not at [::1]"}, {"http://127.0.0.2:4566", false, "cannot reach this address"}, {"http://127.0.0.2:4566", true, "cannot reach this address"},
	} {
		if got := FlociContainerWarning(c.endpoint, c.engine); (got == "") != (c.says == "") || !strings.Contains(got, c.says) {
			t.Errorf("%s, Docker Engine on Linux %v: %q, want %q in it", c.endpoint, c.engine, got, c.says)
		}
	}
}
