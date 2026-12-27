package traffic

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	awsprovider "preflight/providers/aws"
)

// Recorder stands between the code of each part and the one local AWS of an environment. It passes every call on as it is, and tells the
// Watch who made it, what it was about and how it went. In an answer it changes only where a queue is (queuesThroughHere).
//
// The code of a part is known by the address that only it was given: a name of its own in the network of the apps (Name), or a port of
// its own on this computer (Listen). What comes in under another name is passed on too, and told as a call of nobody (Call.Stray).
//
// Wherever a call says that it wants to go, it goes to that one local AWS. Nothing else can be reached through here.
type Recorder struct {
	upstream *url.URL
	host     string // the Host header that the local AWS gets
	bind     string
	word     string
	proxy    *httputil.ReverseProxy
	shards   iterators

	mu      sync.Mutex
	names   map[string]string // the names that containers have for this recorder, and whose they are
	servers []*http.Server
	note    func(Call)
	where   *Resolver
	closed  bool
}

// bodyLimit is how much of a body is read to find out what a call is about. A longer one is passed on and read no further.
const bodyLimit = 1 << 20

// NewRecorder makes the recorder for the local AWS at endpoint, which is how the runner reaches it. host is its host and port in the words
// of a container, and what the local AWS gets as Host header: Floci tells the bucket of a call by it (S3VirtualHostFilter, Floci 2.2.0).
// The recorder listens on the address bind of this computer and on no other.
func NewRecorder(endpoint, host, bind string) (*Recorder, error) {
	at, err := awsprovider.NormalizeFlociEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(at)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(bind); ip == nil || ip.IsUnspecified() {
		return nil, errors.New("the recorder listens on one address of this computer only")
	}
	var word [12]byte
	_, _ = rand.Read(word[:])
	r := &Recorder{upstream: u, host: host, bind: bind, word: hex.EncodeToString(word[:]), names: map[string]string{}}
	r.proxy = &httputil.ReverseProxy{
		Rewrite: r.rewrite,
		Transport: &http.Transport{ // no Proxy: a variable of this computer does not send a call elsewhere
			DisableCompression: true, MaxIdleConnsPerHost: 100, IdleConnTimeout: 90 * time.Second,
			TLSHandshakeTimeout: 10 * time.Second, ExpectContinueTimeout: time.Second,
		},
		FlushInterval:  -1,
		ErrorLog:       log.New(io.Discard, "", 0),
		ModifyResponse: answered,
		ErrorHandler:   unanswered,
	}
	return r, nil
}

// Name gives the code of node a name of its own for the recorder.
func (r *Recorder) Name(name, node string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.names[strings.ToLower(name)] = node
}

// Listen opens a port. All that comes in there is from the code of node; with "" it is the name that tells (Name).
func (r *Recorder) Listen(node string) (port int, err error) {
	l, err := net.Listen("tcp", net.JoinHostPort(r.bind, "0"))
	if err != nil {
		return 0, err
	}
	srv := &http.Server{Handler: r.handler(node), Protocols: withoutTLS(), ReadHeaderTimeout: time.Minute, ErrorLog: log.New(io.Discard, "", 0)}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		_ = l.Close()
		return 0, net.ErrClosed
	}
	r.servers = append(r.servers, srv)
	go func() { _ = srv.Serve(near{l}) }()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// Probe is a path that the recorder answers itself, with word. Who gets the word has reached it.
func (r *Recorder) Probe() (path, word string) { return "/_preflight/" + r.word, r.word }

// Record says who takes note of the calls from now on, and how a call finds its part of the drawing.
func (r *Recorder) Record(note func(Call), where *Resolver) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.note, r.where = note, where
}

// Close ends the recorder and every call that is under way.
func (r *Recorder) Close() {
	r.mu.Lock()
	servers := r.servers
	r.servers, r.note, r.closed = nil, nil, true // a call that is cut off here is nobody's fault
	r.mu.Unlock()
	for _, s := range servers {
		_ = s.Close()
	}
	r.proxy.Transport.(*http.Transport).CloseIdleConnections()
}

// caller says whose code sent a call to host and what the local AWS has to read there. A bucket can stand in front of the name.
func (r *Recorder) caller(node, host string) (from, to, bucket string) {
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	name = strings.ToLower(name)
	r.mu.Lock()
	defer r.mu.Unlock()
	for known, whose := range r.names {
		if front, ok := strings.CutSuffix(name, known); ok && (front == "" || strings.HasSuffix(front, ".")) {
			return cmp.Or(node, whose), front + r.host, strings.TrimSuffix(front, ".")
		}
	}
	return node, host, ""
}

type exchangeKey struct{}

func (r *Recorder) handler(node string) http.Handler {
	path, word := r.Probe()
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.URL.Path == path:
			_, _ = io.WriteString(w, word+"\n")
			return
		case req.Method == http.MethodConnect: // it asks for a way to somewhere else
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		from, host, bucket := r.caller(node, req.Host)
		x := &exchange{method: req.Method, url: req.URL, header: req.Header, called: req.Host, host: host, bucket: bucket, start: time.Now()}
		x.done = sync.OnceFunc(func() { r.tell(from, x) })
		req = toPassOn(req, exchangeKey{}, x)
		if strings.HasPrefix(req.URL.Path, "/_") { // a page of Floci itself, which is no call to AWS
			x.done = func() {}
		} else if req.ContentLength != 0 {
			req.Body = &seenBody{ReadCloser: req.Body, seen: &x.asked, left: -1}
		}
		asItWasSaid(w)
		r.proxy.ServeHTTP(w, req)
	})
}

func (r *Recorder) rewrite(p *httputil.ProxyRequest) {
	x := p.In.Context().Value(exchangeKey{}).(*exchange)
	p.Out.URL.Scheme, p.Out.URL.Host, p.Out.Host = r.upstream.Scheme, r.upstream.Host, x.host
	asItCame(p)
	if strings.EqualFold(p.Out.Header.Get("Upgrade"), "h2c") { // an offer that a server need not take, and what follows it could not be read
		p.Out.Header.Del("Upgrade")
		p.Out.Header.Del("Connection")
		p.Out.Header.Del("Http2-Settings")
	}
	// A server that checks signatures needs the host that the code signed. Of S3 it reads that here first (S3HeaderSignatureFilter and
	// PreSignedUrlFilter, Floci 2.2.0; it checks no other calls but those to an API of one's own).
	if x.host != p.In.Host && p.In.Header.Get("X-Forwarded-Host") == "" && x.scope() == "s3" {
		p.Out.Header.Set("X-Forwarded-Host", p.In.Host)
	}
}

// asItCame puts back what ReverseProxy takes out: a part of the query that it cannot read, and what is said about proxies before it.
func asItCame(p *httputil.ProxyRequest) {
	p.Out.URL.RawQuery = p.In.URL.RawQuery
	for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
		if v, ok := p.In.Header[h]; ok {
			p.Out.Header[h] = v
		}
	}
}

// asItWasSaid keeps the server of Go from adding these two to an answer where they are missing.
func asItWasSaid(w http.ResponseWriter) { w.Header()["Date"], w.Header()["Content-Type"] = nil, nil }

// toPassOn is a request of our own with what belongs to it. The one of the server keeps its body: by that the server knows a client that
// sends it only when it is told to (Expect: 100-continue). One that is refused does not send it, and up to Go 1.26 the server waits for it
// all the same when a body is closed of which nothing was read.
func toPassOn(req *http.Request, key, value any) *http.Request {
	out := req.WithContext(context.WithValue(req.Context(), key, value))
	if req.Header.Get("Expect") != "" && req.Body != nil {
		out.Body = &laterBody{ReadCloser: req.Body}
	}
	return out
}

type laterBody struct {
	io.ReadCloser
	begun atomic.Bool
}

func (b *laterBody) Read(p []byte) (int, error) {
	b.begun.Store(true)
	return b.ReadCloser.Read(p)
}

func (b *laterBody) Close() error {
	if !b.begun.Load() {
		return nil
	}
	return b.ReadCloser.Close()
}

// answered follows the answer on its way to the code.
func answered(resp *http.Response) error {
	x := resp.Request.Context().Value(exchangeKey{}).(*exchange)
	x.status, x.said = resp.StatusCode, resp.Header.Clone()
	if resp.StatusCode == http.StatusSwitchingProtocols || resp.Body == http.NoBody || resp.ContentLength == 0 {
		x.done() // there is nothing to read, or a connection that is now a conversation
		return nil
	}
	if x.asksForQueue() && resp.ContentLength > 0 && resp.ContentLength <= bodyLimit && resp.Header.Get("Content-Encoding") == "" {
		if err := queuesThroughHere(resp, x.called); err != nil {
			return err
		}
	}
	resp.Body = &seenBody{ReadCloser: resp.Body, seen: &x.answer, left: resp.ContentLength, done: x.done}
	return nil
}

// queueAddress is the address of a queue up to its account, in an answer in JSON or XML.
var queueAddress = regexp.MustCompile(`https?://[^/"<>\s]+(/\d{12}/)`)

// queuesThroughHere has the queues in an answer lead back to where the code called. Floci names them by a host of its own (effectiveBaseUrl
// in SqsService, 2.2.0), and the SDK for JavaScript sends to the host of the queue and not to AWS_ENDPOINT_URL: past the recorder, so that
// code which did send its message would seem not to have.
func queuesThroughHere(resp *http.Response, called string) error {
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return err
	}
	body = queueAddress.ReplaceAll(body, []byte("http://"+called+"$1"))
	resp.Body, resp.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
	return nil
}

// unanswered ends the connection, which is what the code would have seen without a recorder.
func unanswered(_ http.ResponseWriter, req *http.Request, err error) {
	x := req.Context().Value(exchangeKey{}).(*exchange)
	x.failure = "the local AWS did not answer"
	if req.Context().Err() != nil {
		x.gone, x.failure = true, "the code did not wait for the answer"
	}
	x.done()
	panic(http.ErrAbortHandler)
}

// tell passes a call that is over on to who takes note.
func (r *Recorder) tell(from string, x *exchange) {
	r.mu.Lock()
	note, where := r.note, r.where
	r.mu.Unlock()
	if note == nil {
		return
	}
	ms := time.Since(x.start).Milliseconds()
	for _, c := range x.calls(&r.shards) {
		c.At, c.From, c.Ms, c.Stray = x.start, from, ms, from == ""
		c.To = where.Node(from, c.Service, c.Resource)
		note(c)
	}
}

// seenBody is a body of which the first part is kept while it goes through. left is how much is still to come, or -1 where that is not
// known. done is called when it is over, and before the last of it is handed on: who has the whole answer finds the call noted.
type seenBody struct {
	io.ReadCloser
	seen *seen
	left int64
	done func()
}

func (b *seenBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.seen.add(p[:n])
	if b.left > 0 {
		b.left -= int64(n)
	}
	if b.done != nil && (err != nil || b.left == 0) {
		b.done()
	}
	return n, err
}

func (b *seenBody) Close() error {
	if b.done != nil {
		b.done()
	}
	return b.ReadCloser.Close()
}

// seen is what was kept of a body.
type seen struct {
	mu   sync.Mutex
	b    []byte
	over bool
}

func (s *seen) add(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.over = s.over || len(s.b)+len(p) > bodyLimit; s.over {
		s.b = nil
		return
	}
	s.b = append(s.b, p...)
}

// text is the body, or nil when it was too long to be read.
func (s *seen) text() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b
}

// any reports whether there was a body.
func (s *seen) any() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.over || len(s.b) > 0
}

// long reports whether the body was too long to be read.
func (s *seen) long() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.over
}

// OpenFront opens an address on this computer for an app that Docker has published at to. It passes everything on, and tells of each
// request (its method and path) how it was answered, and after how long: once, when the answer begins, so also for one that never ends.
// status is 0 when the app did not answer. It is there until close is called.
//
// It says nothing of what it cannot judge: a connection that does not speak HTTP (door), an answer of gRPC, which tells only at its end
// whether the call worked, and an app that does not take the HTTP/2 of a client.
func OpenFront(to string, heard func(request string, status int, ms int64)) (at string, closeIt func(), err error) {
	u, err := url.Parse(to)
	if err != nil {
		return "", nil, err
	}
	if ip := net.ParseIP(u.Hostname()); u.Scheme != "http" || ip == nil || !ip.IsLoopback() {
		return "", nil, errors.New("only an app on this computer gets a front")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	type asked struct{}
	type question struct {
		at  time.Time
		two bool // it came as HTTP/2, and goes on as that: gRPC works with nothing else
	}
	name := func(req *http.Request) string { return req.Method + " " + req.URL.Path }
	of := func(req *http.Request) question { return req.Context().Value(asked{}).(question) }
	since := func(req *http.Request) int64 { return time.Since(of(req).at).Milliseconds() }
	one := &http.Transport{DisableCompression: true, MaxIdleConnsPerHost: 20, IdleConnTimeout: 30 * time.Second, ExpectContinueTimeout: time.Second}
	two := one.Clone()
	two.Protocols = new(http.Protocols)
	two.Protocols.SetUnencryptedHTTP2(true)
	quiet := log.New(io.Discard, "", 0)
	proxy := &httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			asItCame(p)
			p.Out.URL.Scheme, p.Out.URL.Host = u.Scheme, u.Host
			p.Out.Host = p.In.Host // the app makes its own links from it, and those lead here again
		},
		Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
			if of(req).two {
				return two.RoundTrip(req)
			}
			return one.RoundTrip(req)
		}),
		FlushInterval: -1, ErrorLog: quiet,
		ModifyResponse: func(resp *http.Response) error {
			if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/grpc") {
				heard(name(resp.Request), resp.StatusCode, since(resp.Request))
			}
			return nil
		},
		ErrorHandler: func(_ http.ResponseWriter, req *http.Request, _ error) {
			if req.Context().Err() == nil && !of(req).two { // else the person has closed the page
				heard(name(req), 0, since(req))
			}
			panic(http.ErrAbortHandler) // as Docker does it: the connection ends
		},
	}
	srv := &http.Server{Protocols: withoutTLS(), ReadHeaderTimeout: time.Minute, ErrorLog: quiet, Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		asItWasSaid(w)
		proxy.ServeHTTP(w, toPassOn(req, asked{}, question{time.Now(), req.ProtoMajor == 2}))
	})}
	go func() { _ = srv.Serve(newDoor(near{l}, u.Host)) }()
	return "http://" + l.Addr().String(), func() { _ = srv.Close(); one.CloseIdleConnections(); two.CloseIdleConnections() }, nil
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
