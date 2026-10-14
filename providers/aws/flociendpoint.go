package aws

// The address of a Floci server the user names (PC-181). The managed Floci Preflight starts
// itself is held to loopback by validate/locallab; a server somewhere else cannot be, so this is
// the shape rule for it, used by P1 to refuse a bad address when it is saved and by P3 to refuse
// it again when it is used.
//
// This is a shape check, not the protection. What makes it safe to apply to a remote address is
// the identity check that always follows (validate/locallab.VerifyIdentity): the endpoint must
// answer as the pinned Floci, which real AWS cannot. These rules refuse what should never be
// asked at all, before anything is sent: AWS's own hostnames, the instance-metadata address, and a
// URL that carries credentials or anything beyond scheme://host:port.

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// FlociEndpointError is why an address was refused, in words fit for the settings screen. It
// never contains a credential: a URL with userinfo is refused without echoing it.
type FlociEndpointError struct{ Reason string }

func (e *FlociEndpointError) Error() string { return e.Reason }

func badEndpoint(format string, a ...any) error {
	return &FlociEndpointError{Reason: fmt.Sprintf(format, a...)}
}

// awsHostSuffixes are hostnames that belong to AWS. A Floci server is never one of them.
var awsHostSuffixes = []string{".amazonaws.com", ".amazonaws.com.cn", ".api.aws", ".aws", ".aws.dev", ".aws.amazon.com"}

// NormalizeFlociEndpoint validates raw and returns it as scheme://host:port (lower-case host, no
// trailing slash). It refuses anything else.
func NormalizeFlociEndpoint(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", badEndpoint("Enter the address of the Floci server, like http://10.0.0.5:4566.")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", badEndpoint("That is not a web address. Use scheme://host:port, like http://10.0.0.5:4566.")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", badEndpoint("The address must start with http:// or https://.")
	}
	if u.User != nil {
		return "", badEndpoint("The address must not contain a username or password. Floci needs no credentials; Preflight uses dummy ones.")
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || strings.Contains(raw, "?") || strings.Contains(raw, "#") {
		return "", badEndpoint("Use only scheme://host:port, with no path or query.")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return "", badEndpoint("The address has no host.")
	}
	portStr := u.Port()
	if portStr == "" {
		return "", badEndpoint("Add the port, like :4566.")
	}
	if p, err := strconv.Atoi(portStr); err != nil || p < 1 || p > 65535 {
		return "", badEndpoint("The port must be a number from 1 to 65535.")
	}
	if host == "amazonaws.com" || host == "amazonaws.com.cn" || host == "aws.dev" || host == "aws.amazon.com" {
		return "", badEndpoint("%s is an AWS address. Preflight's local environment never talks to real AWS.", host)
	}
	for _, suf := range awsHostSuffixes {
		if strings.HasSuffix(host, suf) {
			return "", badEndpoint("%s is an AWS address. Preflight's local environment never talks to real AWS.", host)
		}
	}
	if ip := net.ParseIP(host); ip != nil {
		switch {
		case ip.IsUnspecified():
			return "", badEndpoint("0.0.0.0 is not an address a server can be reached at.")
		case ip.IsMulticast():
			return "", badEndpoint("A multicast address cannot be a Floci server.")
		case ip.IsLinkLocalUnicast() || ip.Equal(net.ParseIP("fd00:ec2::254")):
			return "", badEndpoint("%s is a link-local address (the instance-metadata range); it is never a Floci server.", host)
		}
	}
	hostPort := net.JoinHostPort(host, portStr)
	return u.Scheme + "://" + hostPort, nil
}

// FlociEndpointIsLoopback reports whether a normalised endpoint points at this machine. From
// inside a container, "localhost" is the container itself, so an app started by Preflight cannot
// reach a Floci server given as a loopback address.
func FlociEndpointIsLoopback(normalized string) bool {
	u, err := url.Parse(normalized)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
