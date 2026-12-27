package traffic

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// What a recorder and a front listen with: who may connect, and what is spoken.

// withoutTLS are HTTP/1.1, and HTTP/2 from the first byte on. The Kinesis client of the AWS SDK for Java 2.x and gRPC speak the second.
func withoutTLS() *http.Protocols {
	p := new(http.Protocols)
	p.SetHTTP1(true)
	p.SetUnencryptedHTTP2(true)
	return p
}

// near lets in only what comes from this computer: from the computer itself, or from a container in one of its Docker networks. An address
// of this computer that is not 127.0.0.1 can also be tried by others, with a route that leads here.
type near struct{ net.Listener }

func (n near) Accept() (net.Conn, error) {
	for {
		c, err := n.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if from, ok := c.RemoteAddr().(*net.TCPAddr); ok && (from.IP.IsLoopback() || isNear(from.IP, interfaces())) {
			return c, nil
		}
		_ = c.Close()
	}
}

// netInterface is a network interface of this computer. Each of its networks has the address that this computer has in it.
type netInterface struct {
	name string
	in   []*net.IPNet
}

// interfaces are asked for each time: the network of the apps is made after the recorder.
func interfaces() []netInterface {
	all, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []netInterface
	for _, i := range all {
		at, _ := i.Addrs()
		n := netInterface{name: i.Name}
		for _, a := range at {
			if in, ok := a.(*net.IPNet); ok {
				n.in = append(n.in, in)
			}
		}
		out = append(out, n)
	}
	return out
}

// isNear reports whether ip is this computer, or inside a network of a Docker interface. Docker's default network "corresponds to the docker0
// bridge that Docker Engine has traditionally relied on" (https://docs.docker.com/reference/cli/docker/network/create/, read 2026-12-27).
// For any other one the driver sets `config.BridgeName = "br-" + id[:12]` (daemon/libnetwork/drivers/bridge/bridge_linux.go of
// github.com/moby/moby, read the same day).
func isNear(ip net.IP, all []netInterface) bool {
	for _, i := range all {
		ofDocker := i.name == "docker0" || strings.HasPrefix(i.name, "br-")
		for _, n := range i.in {
			if n.IP.Equal(ip) || ofDocker && n.Contains(ip) {
				return true
			}
		}
	}
	return false
}

// ---- the door of an app ----

const (
	quietFor  = 200 * time.Millisecond // a client that sends nothing for so long may wait for the app to speak
	firstWord = time.Second            // for the app to do so, and for the rest of a first line
	silentFor = time.Minute            // a client may be connected and say nothing
)

// door looks at how a connection to an app begins. HTTP goes on to the server of the front, which is what Accept gives it. All else is
// joined to the app as it is, and nothing is told of it: nobody here knows what it says.
type door struct {
	net.Listener
	app  string // host:port
	http chan net.Conn
	ctx  context.Context // ends with Close, and every connection that is joined with it
	end  context.CancelFunc

	mu           sync.Mutex
	known, first bool // whether the app speaks first, once that is known
}

func newDoor(l net.Listener, app string) *door {
	d := &door{Listener: l, app: app, http: make(chan net.Conn)}
	d.ctx, d.end = context.WithCancel(context.Background())
	go func() {
		for {
			c, err := l.Accept()
			switch {
			case err == nil:
				go d.sort(c)
			case d.ctx.Err() != nil || errors.Is(err, net.ErrClosed):
				return
			default: // too many open files, for example
				time.Sleep(50 * time.Millisecond)
			}
		}
	}()
	return d
}

func (d *door) Accept() (net.Conn, error) {
	select {
	case c := <-d.http:
		return c, nil
	case <-d.ctx.Done():
		return nil, net.ErrClosed
	}
}

func (d *door) Close() error {
	d.end()
	return d.Listener.Close()
}

// peeked is a connection of which the first bytes were looked at.
type peeked struct {
	net.Conn
	r *bufio.Reader
}

func (p *peeked) Read(b []byte) (int, error) { return p.r.Read(b) }

func (p *peeked) CloseWrite() error {
	if c, ok := p.Conn.(interface{ CloseWrite() error }); ok {
		return c.CloseWrite()
	}
	return nil
}

func (d *door) sort(conn net.Conn) {
	c := &peeked{Conn: conn, r: bufio.NewReader(conn)}
	stop := context.AfterFunc(d.ctx, func() { _ = conn.Close() })
	defer stop()
	wait := func(long time.Duration) { _ = conn.SetReadDeadline(time.Now().Add(long)) }
	wait(quietFor)
	_, err := c.r.Peek(1)
	if errors.Is(err, os.ErrDeadlineExceeded) && !d.speaksFirst() {
		wait(silentFor)
		if _, err = c.r.Peek(1); err != nil {
			_ = conn.Close()
			return
		}
	}
	wait(firstWord)
	isHTTP := err == nil && beginsAsHTTP(c.r)
	_ = conn.SetReadDeadline(time.Time{})
	if !isHTTP {
		d.join(c)
		return
	}
	select {
	case d.http <- c:
	case <-d.ctx.Done():
		_ = conn.Close()
	}
}

// speaksFirst reports whether the app says something before it is asked, as a mail server or MySQL does. It is tried once, and not for
// every client that is silent: an app that serves one connection at a time would be busy with each of them.
func (d *door) speaksFirst() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.known {
		return d.first
	}
	c, err := net.DialTimeout("tcp", d.app, firstWord)
	if err != nil {
		return false
	}
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(firstWord))
	_, err = c.Read(make([]byte, 1))
	d.first = err == nil
	d.known = d.first || errors.Is(err, os.ErrDeadlineExceeded) // otherwise it does not run yet
	return d.first
}

var (
	// httpLine is how HTTP begins: "GET /path HTTP/1.1", or for HTTP/2 "PRI * HTTP/2.0".
	httpLine = regexp.MustCompile(`^[^\s[:cntrl:]]+ \S.* HTTP/(1\.[01]|2\.0)\r?$`)
	longLine = regexp.MustCompile(`^[A-Z]+ [/*h]`)
)

// beginsAsHTTP reads the first line of a connection, as far as it takes, and leaves it there to be read again.
func beginsAsHTTP(r *bufio.Reader) bool {
	for {
		b, _ := r.Peek(r.Buffered())
		if line, _, whole := bytes.Cut(b, []byte("\n")); whole {
			return httpLine.Match(line)
		}
		if bytes.ContainsFunc(bytes.TrimSuffix(b, []byte("\r")), func(c rune) bool { return c < ' ' }) {
			return false
		}
		if _, err := r.Peek(len(b) + 1); err != nil {
			return errors.Is(err, bufio.ErrBufferFull) && longLine.Match(b)
		}
	}
}

// join passes the bytes on both ways until both sides have ended, or the front has.
func (d *door) join(c *peeked) {
	defer c.Close()
	conn, err := net.DialTimeout("tcp", d.app, 10*time.Second)
	if err != nil {
		return
	}
	defer conn.Close()
	defer context.AfterFunc(d.ctx, func() { _ = conn.Close() })()
	app := &peeked{Conn: conn, r: bufio.NewReader(conn)}
	pass := func(to, from *peeked) {
		_, _ = io.Copy(to.Conn, from)
		_ = to.CloseWrite()
	}
	var both sync.WaitGroup
	both.Go(func() { pass(app, c) })
	pass(c, app)
	both.Wait()
}
