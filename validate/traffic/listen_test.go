package traffic

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestIsNear(t *testing.T) {
	in := func(s string) *net.IPNet {
		ip, n, err := net.ParseCIDR(s)
		if err != nil {
			t.Fatal(err)
		}
		return &net.IPNet{IP: ip, Mask: n.Mask}
	}
	all := []netInterface{{"lo", []*net.IPNet{in("127.0.0.1/8")}}, {"eth0", []*net.IPNet{in("192.168.1.20/24"), in("fe80::1/64")}}, {"docker0", []*net.IPNet{in("172.17.0.1/16")}},
		{"br-0a1b2c3d4e5f", []*net.IPNet{in("172.18.0.1/16"), in("fd00:1::1/64")}}, {"bridge0", []*net.IPNet{in("10.1.0.1/16")}}, {"virbr0", []*net.IPNet{in("192.168.122.1/24")}}}
	for ip, want := range map[string]bool{
		"172.17.0.2": true, "172.18.3.4": true, "fd00:1::7": true, // containers
		"192.168.1.20": true, "10.1.0.1": true, // this computer by its own addresses
		"192.168.1.50": false, "192.168.122.7": false, "10.1.0.9": false, "172.19.0.2": false, "8.8.8.8": false, "fe80::2": false,
	} {
		if got := isNear(net.ParseIP(ip), all); got != want {
			t.Errorf("%s: %v, want %v", ip, got, want)
		}
	}
	if len(interfaces()) == 0 {
		t.Error("this computer has no network interfaces")
	}
}

// comes is a connection from an address, and callers a listener to which these come.
type comes struct {
	net.Conn
	from   string
	closed bool
}

func (c *comes) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.ParseIP(c.from), Port: 40000} }
func (c *comes) Close() error         { c.closed = true; return nil }

type callers struct {
	net.Listener
	next []*comes
}

func (l *callers) Accept() (net.Conn, error) {
	if len(l.next) == 0 {
		return nil, net.ErrClosed
	}
	c := l.next[0]
	l.next = l.next[1:]
	return c, nil
}

// 192.0.2.0/24 is for documentation (RFC 5737), so no computer has it.
func TestNear_AnotherComputerIsNotLetIn(t *testing.T) {
	other, here := &comes{from: "192.0.2.7"}, &comes{from: "127.0.0.1"}
	l := near{&callers{next: []*comes{other, here}}}
	if c, err := l.Accept(); err != nil || c != net.Conn(here) || !other.closed || here.closed {
		t.Errorf("%v %v, the other one is closed: %v", c, err, other.closed)
	}
	if _, err := l.Accept(); err == nil {
		t.Error("it goes on after its end")
	}
}

// asTwo is a client that speaks HTTP/2 from the first byte on, without TLS.
func asTwo() *http.Client {
	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	return &http.Client{Transport: &http.Transport{DisableCompression: true, Protocols: p}, Timeout: 20 * time.Second}
}

func TestRecorder_HTTP2WithoutTLS(t *testing.T) {
	var upgrades []string
	at, h, _ := recorded(t, func(w http.ResponseWriter, r *http.Request) {
		upgrades = append(upgrades, r.Host+r.Header.Get("Upgrade")+r.Header.Get("Http2-Settings"))
		_, _ = io.WriteString(w, `{"Messages":[{}]}`)
	})
	ask := func(c *http.Client, more ...string) {
		t.Helper()
		resp, err := c.Do(request(t, "POST", at+"/", "floci-api:4566", strings.NewReader(`{"QueueUrl":"0/jobs"}`), append(more, "X-Amz-Target", "AmazonSQS.ReceiveMessage")...))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if b, err := io.ReadAll(resp.Body); err != nil || resp.StatusCode != 200 || string(b) != `{"Messages":[{}]}` {
			t.Errorf("%v %d %q", err, resp.StatusCode, b)
		}
	}
	ask(asTwo())
	ask(client, "Connection", "Upgrade, HTTP2-Settings", "Upgrade", "h2c", "Http2-Settings", "AAMAAABkAAQAoAAAAAIAAAAA") // as the HTTP client of Java begins
	for _, c := range h.want(t, 2) {
		if c.From != "api" || c.To != "jobs" || c.Operation != "ReceiveMessage" || c.Items != 1 || c.Status != 200 {
			t.Errorf("%+v", c)
		}
	}
	if want := []string{"floci:4566", "floci:4566"}; !slices.Equal(upgrades, want) {
		t.Errorf("the local AWS was asked as %q", upgrades)
	}
}

// fronted opens a front for an app, and gives what is heard of its requests.
func fronted(t *testing.T, app string) (at string, heard func() []int) {
	t.Helper()
	var mu sync.Mutex
	var all []int
	at, closeIt, err := OpenFront(app, func(_ string, status int, _ int64) { mu.Lock(); all = append(all, status); mu.Unlock() })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeIt)
	return at, func() []int { mu.Lock(); defer mu.Unlock(); return slices.Clone(all) }
}

// gRPC is HTTP/2 with a question and an answer that both go on for a while, and says at the very end how it went.
func TestFront_GRPC(t *testing.T) {
	app := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 || r.Header.Get("Te") != "trailers" && r.URL.Path != "/page" {
			t.Errorf("the app got %s %s, TE %q", r.Proto, r.URL, r.Header.Get("Te"))
		}
		if r.URL.Path == "/page" {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		w.Header().Set("Content-Type", "application/grpc+proto")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		for lines := bufio.NewScanner(r.Body); lines.Scan(); {
			_, _ = io.WriteString(w, "you said "+lines.Text()+"\n")
			w.(http.Flusher).Flush()
		}
		w.Header().Set(http.TrailerPrefix+"Grpc-Status", "13")
	}))
	app.Config.Protocols = withoutTLS()
	app.Start()
	defer app.Close()
	at, heard := fronted(t, app.URL)
	c := asTwo()
	question, words := io.Pipe()
	resp, err := c.Do(request(t, "POST", at+"/orders.Orders/Watch", "", question, "Content-Type", "application/grpc+proto", "Te", "trailers"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	answer := bufio.NewReader(resp.Body)
	for _, word := range []string{"one", "two"} { // each is answered before the next is said
		_, _ = io.WriteString(words, word+"\n")
		if line, err := answer.ReadString('\n'); line != "you said "+word+"\n" {
			t.Fatalf("%q %v", line, err)
		}
	}
	_ = words.Close()
	if rest, err := io.ReadAll(answer); err != nil || len(rest) != 0 || resp.Trailer.Get("Grpc-Status") != "13" {
		t.Errorf("%q %v, trailers %v", rest, err, resp.Trailer)
	}
	if got := heard(); len(got) != 0 { // a 200 that is a failure
		t.Errorf("heard %v of an answer that nobody read", got)
	}
	if resp, err := c.Do(request(t, "GET", at+"/page", "", nil)); err != nil || resp.StatusCode != http.StatusTeapot {
		t.Errorf("%v %v", resp, err)
	}
	if got := heard(); !slices.Equal(got, []int{http.StatusTeapot}) {
		t.Errorf("heard %v", got)
	}
}

// An app that knows no HTTP/2 does not get the blame for a client that insists on it.
func TestFront_HTTP2ToAnAppWithoutIt(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer app.Close()
	at, heard := fronted(t, app.URL)
	if _, err := asTwo().Do(request(t, "GET", at+"/", "", nil)); err == nil {
		t.Error("an answer that the app did not give")
	}
	do(t, request(t, "GET", at+"/", "", nil))
	if got := heard(); !slices.Equal(got, []int{200}) {
		t.Errorf("heard %v", got)
	}
}

// tcpApp is an app that does not speak HTTP. It counts who comes.
func tcpApp(t *testing.T, talk func(c *net.TCPConn)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); talk(c.(*net.TCPConn)) }()
		}
	}()
	return "http://" + l.Addr().String()
}

func dial(t *testing.T, at string) *net.TCPConn {
	t.Helper()
	c, err := net.Dial("tcp", strings.TrimPrefix(at, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	return c.(*net.TCPConn)
}

func TestFront_WhatIsNoHTTPGoesThroughAsItIs(t *testing.T) {
	big := bytes.Repeat([]byte{0, 1, 2, 0xff}, 1<<18)
	for name, first := range map[string][]byte{"bytes": {0, 0, 0, 8, 4, 0xd2}, "TLS": {0x16, 3, 1, 2, 0}, "a line": []byte("PING\r\n"), "words like those of HTTP": []byte("get key HTTP\r\n"),
		"a word without an end": []byte("hello"), "a lot": big} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			at, heard := fronted(t, tcpApp(t, func(c *net.TCPConn) {
				got, _ := io.ReadAll(c) // the client says that it has said all, and still listens
				_, _ = c.Write(append([]byte("got "), got...))
			}))
			c := dial(t, at)
			_, _ = c.Write(first)
			time.Sleep(20 * time.Millisecond)
			_, _ = c.Write([]byte("more"))
			_ = c.CloseWrite()
			if got, err := io.ReadAll(c); err != nil || !bytes.Equal(got, slices.Concat([]byte("got "), first, []byte("more"))) {
				t.Errorf("%d bytes came back, %v", len(got), err)
			}
			if got := heard(); len(got) != 0 {
				t.Errorf("heard %v", got)
			}
		})
	}
}

func TestFront_AnAppThatSpeaksFirst(t *testing.T) {
	at, heard := fronted(t, tcpApp(t, func(c *net.TCPConn) {
		_, _ = io.WriteString(c, "220 ready\r\n")
		line, _ := bufio.NewReader(c).ReadString('\n')
		_, _ = io.WriteString(c, "you said "+line)
	}))
	for range 2 {
		c := dial(t, at)
		r := bufio.NewReader(c)
		if line, err := r.ReadString('\n'); line != "220 ready\r\n" {
			t.Fatalf("%q %v", line, err)
		}
		_, _ = io.WriteString(c, "HELO\n")
		if line, err := r.ReadString('\n'); line != "you said HELO\n" {
			t.Errorf("%q %v", line, err)
		}
	}
	if got := heard(); len(got) != 0 {
		t.Errorf("heard %v", got)
	}
}

// A browser opens connections before it needs them. They do not keep an app busy that serves one at a time, and what is asked later counts.
func TestFront_AClientThatIsSilentFirst(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	came := 0
	app := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "hello") }))
	app.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			mu.Lock()
			came++
			mu.Unlock()
		}
	}
	app.Start()
	defer app.Close()
	at, heard := fronted(t, app.URL)
	var idle []*net.TCPConn
	for range 5 {
		idle = append(idle, dial(t, at))
	}
	time.Sleep(quietFor + firstWord + 300*time.Millisecond)
	for _, c := range idle {
		_, _ = io.WriteString(c, "GET /"+strings.Repeat("x", 6000)+" HTTP/1.1\r\nHost: a\r\nConnection: close\r\n\r\n")
		if resp, err := http.ReadResponse(bufio.NewReader(c), nil); err != nil || resp.StatusCode != 200 {
			t.Fatalf("%v %v", resp, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if got := heard(); !slices.Equal(got, []int{200, 200, 200, 200, 200}) || came > 6 {
		t.Errorf("heard %v, and %d connections came to the app", got, came)
	}
}

// When the environment ends, so does every connection, also one that is no HTTP or that nobody has used yet.
func TestFront_ItsEndEndsAll(t *testing.T) {
	app := tcpApp(t, func(c *net.TCPConn) { _, _ = io.Copy(c, c) })
	at, closeIt, err := OpenFront(app, func(string, int, int64) { t.Error("heard something") })
	if err != nil {
		t.Fatal(err)
	}
	silent, joined := dial(t, at), dial(t, at)
	_, _ = joined.Write([]byte{1})
	if _, err := io.ReadFull(joined, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	closeIt()
	for name, c := range map[string]net.Conn{"silent": silent, "joined": joined} {
		if _, err := c.Read(make([]byte, 1)); err == nil || strings.Contains(err.Error(), "timeout") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if c, err := net.Dial("tcp", strings.TrimPrefix(at, "http://")); err == nil {
		_ = c.Close()
		t.Error("it is still there")
	}
}

// An app that is not there ends the connection, as Docker does it.
func TestFront_WithoutAnApp(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	nobody := "http://127.0.0.1:" + strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	_ = l.Close()
	at, heard := fronted(t, nobody)
	c := dial(t, at)
	_, _ = c.Write([]byte{0, 1})
	if n, err := c.Read(make([]byte, 1)); n != 0 || err == nil {
		t.Errorf("%d %v", n, err)
	}
	if _, err := client.Do(request(t, "GET", at+"/", "", nil).WithContext(context.Background())); err == nil {
		t.Error("an answer of nobody")
	}
	if got := heard(); !slices.Equal(got, []int{0}) {
		t.Errorf("heard %v", got)
	}
}
