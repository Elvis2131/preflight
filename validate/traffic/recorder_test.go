package traffic

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"preflight/core"
)

type heard struct {
	mu    sync.Mutex
	calls []Call
}

func (h *heard) add(c Call) { h.mu.Lock(); h.calls = append(h.calls, c); h.mu.Unlock() }

// want waits for n calls: one is noted before the code has the whole answer, or right after where nobody knew how long it would be.
func (h *heard) want(t *testing.T, n int) []Call {
	t.Helper()
	for range 200 {
		h.mu.Lock()
		got := slices.Clone(h.calls)
		h.mu.Unlock()
		if len(got) >= n {
			if len(got) > n {
				t.Errorf("%d calls, want %d: %+v", len(got), n, got)
			}
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("fewer than %d calls", n)
	return nil
}

// recorded is a recorder before a local AWS that answers with floci. Its one port is that of all apps; api is the name that the code of the
// part "api" has for it.
func recorded(t *testing.T, floci http.HandlerFunc) (at string, h *heard, r *Recorder) {
	t.Helper()
	srv := httptest.NewServer(floci)
	t.Cleanup(srv.Close)
	r, err := NewRecorder(srv.URL, "floci:4566", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	r.Name("floci-api", "api")
	h = &heard{}
	doc := core.CanvasDocument{Nodes: []core.CanvasNode{{ID: "api"}, {ID: "jobs"}, {ID: "photos"}}}
	r.Record(h.add, NewResolver(doc, map[string]string{"jobs": "aws_sqs_queue.j", "photos": "aws_s3_bucket.p"}, map[string]string{"sqs_queue_j_url": "http://localhost:4566/0/jobs", "s3_bucket_p_bucket": "photos"}))
	port, err := r.Listen("")
	if err != nil {
		t.Fatal(err)
	}
	return "http://127.0.0.1:" + strconv.Itoa(port), h, r
}

// client says nothing by itself and follows nothing, so that what arrives is what was sent.
var client = &http.Client{Transport: &http.Transport{DisableCompression: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func request(t *testing.T, method, url, host string, body io.Reader, headers ...string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header[headers[i]] = append(req.Header[headers[i]], headers[i+1])
	}
	return req
}

func do(t *testing.T, req *http.Request) (*http.Response, []byte) {
	t.Helper()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, b
}

// What arrives at the local AWS and what comes back are the same with the recorder and without it.
func TestRecorder_ChangesNothing(t *testing.T) {
	type arrived struct {
		Method, URI, Host string
		Header            http.Header
		Length            int64
		Chunked           []string
		Body              string
	}
	big := make([]byte, 3<<20)
	_, _ = rand.Read(big)
	var mu sync.Mutex
	var got []arrived
	floci := func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		mu.Lock()
		got = append(got, arrived{r.Method, r.RequestURI, r.Host, r.Header.Clone(), r.ContentLength, r.TransferEncoding, string(b)})
		mu.Unlock()
		switch r.URL.Path {
		case "/moved":
			w.Header().Set("Location", "http://floci:4566/elsewhere")
			w.WriteHeader(http.StatusTemporaryRedirect)
		case "/bare":
			w.Header()["Date"], w.Header()["Content-Type"] = nil, nil
			w.Header()["X-Twice"] = []string{"a", "b"}
			w.WriteHeader(http.StatusTeapot)
			_, _ = w.Write([]byte("<html>"))
		case "/photos/chunked":
			for i := range 3 {
				_, _ = fmt.Fprintf(w, "part %d;", i)
				w.(http.Flusher).Flush()
			}
		case "/empty":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.Header().Set("Content-Length", strconv.Itoa(len(big)))
			_, _ = w.Write(big)
		}
	}
	at, h, r := recorded(t, floci)
	reader := func(b []byte) io.Reader { return struct{ io.Reader }{bytes.NewReader(b)} } // its length is not known
	for i, send := range []func(to, host string) *http.Request{
		func(to, host string) *http.Request {
			return request(t, "PUT", to+"/photos/big%2Fone%20two?x=1;y=%zz&z", host, bytes.NewReader(big), "User-Agent", "sdk/1", "X-Forwarded-For", "10.0.0.1", "Accept-Encoding", "gzip", "X-Amz-Meta-A", "1", "X-Amz-Meta-A", "2")
		},
		func(to, host string) *http.Request {
			return request(t, "PUT", to+"/photos/chunked", host, reader(big[:2<<20]), "Content-Type", "application/octet-stream")
		},
		func(to, host string) *http.Request { return request(t, "GET", to+"/moved", host, nil) },
		func(to, host string) *http.Request { return request(t, "GET", to+"/bare", host, nil) },
		func(to, host string) *http.Request {
			return request(t, "POST", to+"/", host, strings.NewReader(`{"QueueUrl":"http://floci-api:4566/0/jobs"}`), "X-Amz-Target", "AmazonSQS.DeleteQueue")
		},
		func(to, host string) *http.Request { return request(t, "DELETE", to+"/empty", host, nil) },
		func(to, host string) *http.Request { return request(t, "HEAD", to+"/photos/x", host, nil) },
	} {
		mu.Lock()
		got = nil
		mu.Unlock()
		direct, wantBody := do(t, send(r.upstream.String(), "floci:4566"))
		through, body := do(t, send(at, "floci-api:4566"))
		mu.Lock()
		if len(got) != 2 || !reflect.DeepEqual(got[0], got[1]) {
			for i := range got {
				got[i].Body = fmt.Sprint(len(got[i].Body), " bytes")
			}
			t.Errorf("%d: arrived\n%+v", i, got)
		}
		mu.Unlock()
		direct.Header.Del("Date") // it can be a second later
		if through.Header.Get("Date") != "" {
			through.Header.Del("Date")
		}
		if through.StatusCode != direct.StatusCode || !reflect.DeepEqual(through.Header, direct.Header) || !bytes.Equal(body, wantBody) ||
			through.ContentLength != direct.ContentLength || !slices.Equal(through.TransferEncoding, direct.TransferEncoding) {
			t.Errorf("%d: came back %d %v %d bytes\nwant %d %v %d bytes", i, through.StatusCode, through.Header, len(body), direct.StatusCode, direct.Header, len(wantBody))
		}
	}
	for _, c := range h.want(t, 7) {
		if c.From != "api" || c.At.IsZero() || c.Status == 0 {
			t.Errorf("%+v", c)
		}
	}
}

func TestRecorder_SaysWhoCalledWhat(t *testing.T) {
	var asked []string
	at, h, r := recorded(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Host)
		if r.Header.Get("X-Amz-Target") == "AmazonSQS.ReceiveMessage" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"__type":"com.amazonaws.sqs#QueueDoesNotExist","message":"The specified queue does not exist."}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	})
	jobs := func(op, at, host string) {
		do(t, request(t, "POST", at+"/", host, strings.NewReader(`{"QueueUrl":"http://floci-api:4566/0/jobs","MessageBody":"x"}`), "X-Amz-Target", "AmazonSQS."+op))
	}
	jobs("SendMessage", at, "floci-api:4566")
	jobs("SendMessage", at, "FLOCI-API:4566")
	jobs("SendMessage", at, "floci:4566") // whose that is, is not known
	do(t, request(t, "GET", at+"/_floci/health", "floci-api:4566", nil))
	jobs("ReceiveMessage", at, "floci-api:4566")
	do(t, request(t, "PUT", at+"/a.jpg", "photos.floci-api:4566", strings.NewReader("x")))
	port, err := r.Listen("writer")
	if err != nil {
		t.Fatal(err)
	}
	own := "http://127.0.0.1:" + strconv.Itoa(port)
	jobs("SendMessage", own, "host.docker.internal:"+strconv.Itoa(port))
	var got []string
	for _, c := range h.want(t, 6) {
		if c.Stray != (c.From == "") {
			t.Errorf("%+v", c)
		}
		got = append(got, strings.TrimSpace(fmt.Sprint(c.From, " ", c.Operation, " ", c.To, " ", c.Resource, " ", c.Items, " ", c.Status, " ", c.ErrorType, " ", c.ErrorText)))
	}
	if want := []string{"api SendMessage jobs jobs 1 200", "api SendMessage jobs jobs 1 200", "SendMessage jobs jobs 1 200", "api ReceiveMessage jobs jobs 0 400 QueueDoesNotExist The specified queue does not exist.",
		"api PutObject photos photos 1 200", "writer SendMessage jobs jobs 1 200"}; !slices.Equal(got, want) {
		t.Errorf("noted\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if want := []string{"floci:4566", "floci:4566", "floci:4566", "floci:4566", "floci:4566", "photos.floci:4566", "host.docker.internal:" + strconv.Itoa(port)}; !slices.Equal(asked, want) {
		t.Errorf("Floci was asked as %q, want %q", asked, want)
	}
}

// A signature covers the host that the code called. A server that checks it needs that one too, and Floci takes it from this header.
// The SDK for JavaScript sends a message to the host of the queue's address, so that has to be the one that the code was given.
func TestRecorder_AQueueThatIsAskedForLeadsBackHere(t *testing.T) {
	const floci = "http://floci:4566/000000000000/"
	for name, c := range map[string]struct{ kind, target, body, says, want string }{
		"by name":      {"application/x-amz-json-1.0", "AmazonSQS.GetQueueUrl", `{"QueueName":"jobs"}`, `{"QueueUrl":"` + floci + `jobs"}`, `{"QueueUrl":"http://floci-api:4566/000000000000/jobs"}`},
		"all of them":  {"application/x-amz-json-1.0", "AmazonSQS.ListQueues", `{}`, `{"QueueUrls":["` + floci + `jobs","` + floci + `other"]}`, `{"QueueUrls":["http://floci-api:4566/000000000000/jobs","http://floci-api:4566/000000000000/other"]}`},
		"in XML":       {"application/x-www-form-urlencoded", "", "Action=GetQueueUrl&QueueName=jobs", "<QueueUrl>" + floci + "jobs</QueueUrl>", "<QueueUrl>http://floci-api:4566/000000000000/jobs</QueueUrl>"},
		"in a message": {"application/x-amz-json-1.0", "AmazonSQS.ReceiveMessage", `{}`, `{"Messages":[{"Body":"` + floci + `jobs"}]}`, `{"Messages":[{"Body":"` + floci + `jobs"}]}`},
	} {
		t.Run(name, func(t *testing.T) {
			at, h, _ := recorded(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, c.says) })
			req := request(t, "POST", at+"/", "floci-api:4566", strings.NewReader(c.body), "Content-Type", c.kind)
			if c.target != "" {
				req.Header.Set("X-Amz-Target", c.target)
			}
			resp, body := do(t, req)
			if string(body) != c.want || resp.ContentLength != int64(len(c.want)) {
				t.Errorf("the code gets %d bytes: %s\nwant %s", resp.ContentLength, body, c.want)
			}
			h.want(t, 1)
		})
	}
}

func TestRecorder_SaysWhichHostWasSigned(t *testing.T) {
	got := map[string][]string{}
	at, _, _ := recorded(t, func(_ http.ResponseWriter, r *http.Request) {
		got[r.URL.Path] = append(r.Header["X-Forwarded-Host"], r.Host)
	})
	do(t, request(t, "GET", at+"/photos/signed", "floci-api:4566", nil, "Authorization", fmt.Sprintf(signed, "s3")))
	do(t, request(t, "GET", at+"/photos/address?X-Amz-Credential=test%2F20260101%2Fus-east-1%2Fs3%2Faws4_request", "floci-api:4566", nil))
	do(t, request(t, "GET", at+"/other", "floci-api:4566", nil, "Authorization", fmt.Sprintf(signed, "pipes")))
	if want := map[string][]string{"/photos/signed": {"floci-api:4566", "floci:4566"}, "/photos/address": {"floci-api:4566", "floci:4566"}, "/other": {"floci:4566"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// Whatever a call names, it goes to the one local AWS.
func TestRecorder_IsNoWayToSomewhereElse(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("another server was called") }))
	defer other.Close()
	var asked []string
	at, _, r := recorded(t, func(_ http.ResponseWriter, r *http.Request) { asked = append(asked, r.Method+" "+r.URL.Path) })
	there := strings.TrimPrefix(other.URL, "http://")
	for _, line := range []string{"GET " + other.URL + "/x HTTP/1.1\r\nHost: " + there, "GET /x HTTP/1.1\r\nHost: " + there, "CONNECT " + there + " HTTP/1.1\r\nHost: " + there} {
		c, err := net.Dial("tcp", strings.TrimPrefix(at, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(c, line+"\r\nConnection: close\r\n\r\n")
		_, _ = io.Copy(io.Discard, c)
		_ = c.Close()
	}
	if !slices.Equal(asked, []string{"GET /x", "GET /x"}) {
		t.Errorf("the local AWS was asked for %q", asked)
	}
	path, word := r.Probe()
	if resp, b := do(t, request(t, "GET", at+path, "", nil)); resp.StatusCode != 200 || strings.TrimSpace(string(b)) != word || len(asked) != 2 {
		t.Errorf("the probe got %d %q", resp.StatusCode, b)
	}
	for _, bind := range []string{"", "0.0.0.0", "::", "localhost"} {
		if _, err := NewRecorder("http://127.0.0.1:4566", "floci:4566", bind); err == nil {
			t.Errorf("it listens on %q", bind)
		}
	}
	for _, endpoint := range []string{"", "https://sqs.us-east-1.amazonaws.com:443", "http://169.254.169.254:80"} {
		if _, err := NewRecorder(endpoint, "floci:4566", "127.0.0.1"); err == nil {
			t.Errorf("it leads to %q", endpoint)
		}
	}
}

// An answer that comes bit by bit gets to the code bit by bit, and the call is noted when it is over.
func TestRecorder_AnAnswerThatGoesOn(t *testing.T) {
	next := make(chan bool)
	at, h, _ := recorded(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
		for range next {
			_, _ = io.WriteString(w, "event\n")
			w.(http.Flusher).Flush()
		}
	})
	go func() { next <- true }()
	resp, err := client.Do(request(t, "POST", at+"/2021-11-15/functions/pay/response-streaming-invocations", "floci-api:4566", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := bufio.NewReader(resp.Body)
	for i := range 3 {
		if i > 0 {
			next <- true
		}
		if line, err := lines.ReadString('\n'); line != "event\n" {
			t.Fatalf("%q %v", line, err)
		}
	}
	h.want(t, 0)
	close(next)
	if _, err := lines.ReadString('\n'); err != io.EOF {
		t.Error(err)
	}
	if got := h.want(t, 1)[0]; got.Service != "lambda" || got.Resource != "pay" || got.Status != 200 {
		t.Errorf("%+v", got)
	}
}

// The code is told to go on before it sends its body, by the local AWS and not by the recorder.
func TestRecorder_100Continue(t *testing.T) {
	at, h, _ := recorded(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Expect") != "100-continue" {
			t.Errorf("Expect: %q", r.Header.Get("Expect"))
		}
		if r.URL.Path == "/photos/no" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		b, _ := io.ReadAll(r.Body)
		_, _ = fmt.Fprint(w, len(b))
	})
	for path, want := range map[string]string{"/photos/yes": "HTTP/1.1 100 Continue", "/photos/no": "HTTP/1.1 403 Forbidden"} {
		c, err := net.Dial("tcp", strings.TrimPrefix(at, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		_, _ = fmt.Fprintf(c, "PUT %s HTTP/1.1\r\nHost: floci-api:4566\r\nContent-Length: 4\r\nExpect: 100-continue\r\n\r\n", path)
		answer := bufio.NewReader(c)
		if line, _ := answer.ReadString('\n'); strings.TrimSpace(line) != want {
			t.Errorf("%s: %q, want %q", path, line, want)
		}
		if path == "/photos/yes" {
			_, _ = answer.ReadString('\n')
			_, _ = io.WriteString(c, "body")
			if resp, err := http.ReadResponse(answer, nil); err != nil || resp.StatusCode != 200 {
				t.Errorf("%v %v", resp, err)
			}
		}
		_ = c.Close()
	}
	h.want(t, 2)
}

func TestRecorder_WithoutAnAnswer(t *testing.T) {
	leave := make(chan struct{})
	at, h, r := recorded(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/photos/cut" {
			panic(http.ErrAbortHandler)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		<-leave
	})
	defer close(leave)
	if _, err := client.Do(request(t, "PUT", at+"/photos/cut", "floci-api:4566", strings.NewReader("x"))); err == nil {
		t.Error("the code got an answer that the local AWS did not give")
	}
	for _, target := range []string{"AmazonSQS.ReceiveMessage", "AmazonSQS.SendMessage"} { // a question for messages that is left behind is nothing
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		_, err := client.Do(request(t, "POST", at+"/", "floci-api:4566", strings.NewReader(`{"QueueUrl":"jobs"}`), "X-Amz-Target", target).WithContext(ctx))
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Error(err)
		}
	}
	got := h.want(t, 2)
	if got[0].Status != 0 || got[0].To != "photos" || got[0].ErrorText != "the local AWS did not answer" || !got[0].Failed() {
		t.Errorf("%+v", got[0])
	}
	if got[1].Status != 0 || got[1].Operation != "SendMessage" || got[1].ErrorText != "the code did not wait for the answer" || !got[1].Gone || got[0].Gone {
		t.Errorf("%+v", got[1])
	}
	// What the end of the environment cuts off is nobody's fault.
	done := make(chan error)
	go func() {
		_, err := client.Do(request(t, "PUT", at+"/photos/slow", "floci-api:4566", strings.NewReader("x")))
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	r.Close()
	r.Close()
	if <-done == nil {
		t.Error("a call outlived the recorder")
	}
	h.want(t, 2)
	if _, err := r.Listen("late"); err == nil {
		t.Error("it opened a port after its end")
	}
}

func TestRecorder_ManyAtOnce(t *testing.T) {
	at, h, _ := recorded(t, func(w http.ResponseWriter, r *http.Request) { _, _ = io.Copy(w, r.Body) })
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			for range 10 {
				resp, err := client.Do(request(t, "POST", at+"/", "floci-api:4566", strings.NewReader(`{"QueueUrl":"0/jobs"}`), "X-Amz-Target", "AmazonSQS.SendMessage"))
				if err != nil {
					t.Error(err)
					return
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
		})
	}
	wg.Wait()
	for _, c := range h.want(t, 200) {
		if c.To != "jobs" {
			t.Fatalf("%+v", c)
		}
	}
}

// ---- the address of an app ----

func TestFront(t *testing.T) {
	stay := make(chan struct{})
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fails":
			w.WriteHeader(http.StatusInternalServerError)
		case "/dies":
			panic(http.ErrAbortHandler)
		case "/events":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: 1\n\n")
			w.(http.Flusher).Flush()
			<-stay
		case "/socket":
			c, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			_, _ = io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
			line, _ := rw.ReadString('\n')
			_, _ = io.WriteString(c, "you said "+line)
		default:
			_, _ = io.WriteString(w, r.Host+" "+r.RequestURI)
		}
	}))
	defer app.Close()
	defer close(stay)
	var mu sync.Mutex
	var heard []string
	at, closeIt, err := OpenFront(app.URL, func(request string, status int, ms int64) {
		mu.Lock()
		defer mu.Unlock()
		heard = append(heard, fmt.Sprint(request, " ", status))
		if ms < 0 {
			t.Errorf("%d ms", ms)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	host := strings.TrimPrefix(at, "http://")
	if _, b := do(t, request(t, "GET", at+"/a?b=1;c", "", nil)); string(b) != host+" /a?b=1;c" {
		t.Errorf("the app read %q", b)
	}
	do(t, request(t, "GET", at+"/fails", "", nil))
	if _, err := client.Do(request(t, "POST", at+"/dies", "", strings.NewReader("x"))); err == nil {
		t.Error("an answer that the app did not give")
	}
	resp, err := client.Do(request(t, "GET", at+"/events", "", nil))
	if err != nil {
		t.Fatal(err)
	}
	if line, _ := bufio.NewReader(resp.Body).ReadString('\n'); line != "data: 1\n" {
		t.Errorf("the page read %q", line)
	}
	resp.Body.Close()
	c, err := net.Dial("tcp", host)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	_, _ = io.WriteString(c, "GET /socket HTTP/1.1\r\nHost: "+host+"\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	socket := bufio.NewReader(c)
	if resp, err := http.ReadResponse(socket, nil); err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("%v %v", resp, err)
	}
	_, _ = io.WriteString(c, "hello\n") // a client speaks when it has the answer
	if b, _ := io.ReadAll(socket); string(b) != "you said hello\n" {
		t.Errorf("over the socket came %q", b)
	}
	mu.Lock()
	if want := []string{"GET /a 200", "GET /fails 500", "POST /dies 0", "GET /events 200", "GET /socket 101"}; !slices.Equal(heard, want) {
		t.Errorf("heard %v, want %v", heard, want)
	}
	mu.Unlock()
	closeIt()
	if _, err := net.Dial("tcp", host); err == nil {
		t.Error("it is still there")
	}
	for _, to := range []string{"https://127.0.0.1:1", "http://10.0.0.5:80", "http://example.com:80", "::"} {
		if _, _, err := OpenFront(to, nil); err == nil {
			t.Errorf("%s got a front", to)
		}
	}
}
