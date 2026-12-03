package remote

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote/internal/websocket"
)

// fakeWS is the websocket address that the fake debugging port gives.
const fakeWS = "ws://127.0.0.1:1/devtools/browser/fake"

// debugPort is a fake debugging port of Chrome. It records each request and
// answers "/json/version" with fakeWS.
type debugPort struct {
	*httptest.Server

	mu   sync.Mutex
	reqs []*http.Request
}

func newDebugPort(t *testing.T, tls bool) *debugPort {
	t.Helper()
	p := &debugPort{}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.reqs = append(p.reqs, r)
		p.mu.Unlock()
		if r.URL.Path != "/json/version" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"Browser":"Chrome/fake","webSocketDebuggerUrl":"` + fakeWS + `"}`))
	})
	if tls {
		p.Server = httptest.NewTLSServer(h)
	} else {
		p.Server = httptest.NewServer(h)
	}
	t.Cleanup(p.Close)
	return p
}

// hostPort returns the host and the port of the server, such as
// "127.0.0.1:1234".
func (p *debugPort) hostPort() string {
	return p.Listener.Addr().String()
}

// requests returns the recorded requests, and forgets them.
func (p *debugPort) requests() []*http.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	reqs := p.reqs
	p.reqs = nil
	return reqs
}

// noLookup is a lookupIP that fails the test.
func noLookup(t *testing.T) func(context.Context, string) ([]net.IPAddr, error) {
	return func(_ context.Context, host string) ([]net.IPAddr, error) {
		t.Errorf("lookupIP(%q) was called", host)
		return nil, errors.New("no lookup")
	}
}

// lookupTo returns a lookupIP that gives ip for every name, and counts the
// calls in n.
func lookupTo(ip string, n *atomic.Int32) func(context.Context, string) ([]net.IPAddr, error) {
	return func(context.Context, string) ([]net.IPAddr, error) {
		n.Add(1)
		return []net.IPAddr{{IP: net.ParseIP(ip)}}, nil
	}
}

// checkOneDiscovery fails the test unless reqs is one request "GET
// /json/version" with no query.
func checkOneDiscovery(t *testing.T, reqs []*http.Request) {
	t.Helper()
	if len(reqs) != 1 {
		t.Fatalf("got %d requests, want 1", len(reqs))
	}
	r := reqs[0]
	if r.Method != http.MethodGet || r.URL.Path != "/json/version" || r.URL.RawQuery != "" {
		t.Fatalf("got %s %s, want GET /json/version with no query", r.Method, r.URL)
	}
}

func TestModifyURLDiscovers(t *testing.T) {
	t.Parallel()

	p := newDebugPort(t, false)
	var lookups atomic.Int32
	f := finder{lookupIP: lookupTo("127.0.0.1", &lookups), client: p.Client()}
	_, port, _ := net.SplitHostPort(p.hostPort())
	for _, addr := range []string{
		"ws://" + p.hostPort(),
		"ws://" + p.hostPort() + "/",
		"http://" + p.hostPort() + "/",
		"http://" + p.hostPort() + "/json",
		"http://" + p.hostPort() + "/json/version",
		"ws://headless-shell:" + port + "/",
	} {
		got, err := f.find(t.Context(), addr)
		if err != nil {
			t.Fatalf("%s: %v", addr, err)
		}
		if got != fakeWS {
			t.Errorf("%s: got %q, want %q", addr, got, fakeWS)
		}
		checkOneDiscovery(t, p.requests())
	}
	// Only the host name needs a lookup.
	if n := lookups.Load(); n != 1 {
		t.Errorf("got %d lookups, want 1", n)
	}
}

func TestModifyURLKeepsACompleteAddress(t *testing.T) {
	t.Parallel()

	p := newDebugPort(t, false)
	f := finder{lookupIP: noLookup(t), client: p.Client()}
	for _, addr := range []string{
		"ws://" + p.hostPort() + "/gateway/session?grant=G",
		"ws://" + p.hostPort() + "/session/ID",
		"ws://browser.invalid/session/ID",
		"ws://browser.invalid:8080/session/ID?token=T",
		"wss://browser.invalid/session/ID?token=T",
		"wss://browser.invalid:443/session/ID",
		"wss://browser.invalid/devtools/browser/ID",
		"wss://browser.invalid/?token=T",
	} {
		got, err := f.find(t.Context(), addr)
		if err != nil {
			t.Fatalf("%s: %v", addr, err)
		}
		if got != addr {
			t.Errorf("got %q, want %q", got, addr)
		}
	}
	if reqs := p.requests(); len(reqs) != 0 {
		t.Errorf("the debugging port got %d requests, want 0", len(reqs))
	}
}

func TestModifyURLResolvesOnlyPlainWebSocket(t *testing.T) {
	t.Parallel()

	var lookups atomic.Int32
	f := finder{lookupIP: lookupTo("192.0.2.1", &lookups), client: http.DefaultClient}
	tests := []struct {
		addr, want string
		lookups    int32
	}{
		{"ws://name:9222/devtools/browser/ID", "ws://192.0.2.1:9222/devtools/browser/ID", 1},
		{"ws://localhost:9222/devtools/browser/ID", "ws://localhost:9222/devtools/browser/ID", 0},
		{"ws://127.0.0.1:9222/devtools/browser/ID", "ws://127.0.0.1:9222/devtools/browser/ID", 0},
		{"wss://name/devtools/browser/ID", "wss://name/devtools/browser/ID", 0},
	}
	for _, test := range tests {
		lookups.Store(0)
		got, err := f.find(t.Context(), test.addr)
		if err != nil {
			t.Fatalf("%s: %v", test.addr, err)
		}
		if got != test.want {
			t.Errorf("%s: got %q, want %q", test.addr, got, test.want)
		}
		if n := lookups.Load(); n != test.lookups {
			t.Errorf("%s: got %d lookups, want %d", test.addr, n, test.lookups)
		}
	}
}

func TestModifyURLDiscoversOverTLS(t *testing.T) {
	t.Parallel()

	p := newDebugPort(t, true)
	f := finder{lookupIP: noLookup(t), client: p.Client()}
	got, err := f.find(t.Context(), "wss://"+p.hostPort()+"/")
	if err != nil {
		t.Fatal(err)
	}
	if got != fakeWS {
		t.Errorf("got %q, want %q", got, fakeWS)
	}
	reqs := p.requests()
	checkOneDiscovery(t, reqs)
	if reqs[0].TLS == nil {
		t.Error("the request was not over TLS")
	}
}

func TestModifyURLSendsNoQuery(t *testing.T) {
	t.Parallel()

	p := newDebugPort(t, false)
	f := finder{lookupIP: noLookup(t), client: p.Client()}
	// The address has a query, so it is complete.
	addr := "ws://" + p.hostPort() + "/?token=T"
	got, err := f.find(t.Context(), addr)
	if err != nil {
		t.Fatal(err)
	}
	if got != addr {
		t.Errorf("got %q, want %q", got, addr)
	}
	if reqs := p.requests(); len(reqs) != 0 {
		t.Errorf("the debugging port got %d requests, want 0", len(reqs))
	}
}

func TestModifyURLAnswers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		status  int
		body    string
		same    bool
		wantErr string
	}{
		{name: "not found", status: http.StatusNotFound, same: true},
		{name: "unauthorized", status: http.StatusUnauthorized, same: true},
		{name: "no address", status: http.StatusOK, body: `{"Browser":"Chrome/fake"}`, wantErr: "no webSocketDebuggerUrl"},
		{name: "not JSON", status: http.StatusOK, body: `<html>`, wantErr: "reading"},
		{name: "not a string", status: http.StatusOK, body: `{"webSocketDebuggerUrl":1}`, wantErr: "reading"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(test.status)
				w.Write([]byte(test.body))
			}))
			defer srv.Close()
			f := finder{lookupIP: noLookup(t), client: srv.Client()}
			addr := "ws://" + srv.Listener.Addr().String() + "/"
			got, err := f.find(t.Context(), addr)
			switch {
			case test.wantErr != "":
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("got %q, %v, want an error with %q", got, err, test.wantErr)
				}
			case err != nil:
				t.Fatal(err)
			case test.same && got != addr:
				t.Fatalf("got %q, want %q", got, addr)
			}
		})
	}
}

func TestRedactURL(t *testing.T) {
	t.Parallel()

	for addr, want := range map[string]string{
		"wss://user:pass@browser.example.com/session/ID?token=T#f": "wss://browser.example.com/session/ID",
		"ws://127.0.0.1:9222/devtools/browser/ID":                  "ws://127.0.0.1:9222/devtools/browser/ID",
	} {
		if got := redactURL(addr); got != want {
			t.Errorf("redactURL(%q) = %q, want %q", addr, got, want)
		}
	}
}

// TestAllocatorHostedAddress connects through a proxy, as for a hosted
// service. The proxy forwards the websocket on one path with a query to
// Chrome, and answers 404 for any other path.
func TestAllocatorHostedAddress(t *testing.T) {
	t.Parallel()

	chromeWS, err := url.Parse(startChrome(t))
	if err != nil {
		t.Fatal(err)
	}
	var other atomic.Int32
	proxy := &httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
		pr.Out.URL.Scheme = "http"
		pr.Out.URL.Host = chromeWS.Host
		pr.Out.URL.Path = chromeWS.Path
		pr.Out.URL.RawQuery = ""
		// Chrome needs the "Host" header of its IP address.
		pr.Out.Host = ""
	}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/gateway/session/fixture" || r.URL.Query().Get("grant") != "example" {
			other.Add(1)
			http.NotFound(w, r)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer srv.Close()

	addr := "ws://" + srv.Listener.Addr().String() + "/gateway/session/fixture?grant=example"
	allocCtx, allocCancel := NewAllocator(t.Context(), addr)
	defer allocCancel()
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()
	if err := chromedp.Do(ctx, chromedp.Navigate("data:text/html,<title>hosted</title>")); err != nil {
		t.Fatal(err)
	}
	title, err := chromedp.Run(ctx, chromedp.Title())
	if err != nil {
		t.Fatal(err)
	}
	if title != "hosted" {
		t.Errorf("got title %q, want %q", title, "hosted")
	}
	if n := other.Load(); n != 0 {
		t.Errorf("the proxy got %d requests for other paths, want 0", n)
	}
}

// TestAllocatorErrorHidesQuery checks that the error of a failed dial does
// not hold the query of the address, which can hold a token.
func TestAllocatorErrorHidesQuery(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	addr := "ws://" + srv.Listener.Addr().String() + "/session?token=secret"
	allocCtx, allocCancel := NewAllocator(t.Context(), addr)
	defer allocCancel()
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()
	err := chromedp.Do(ctx)
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), "secret") {
		t.Fatalf("the error holds the token: %v", err)
	}
}

// closedPort returns a port that nothing listens on.
func closedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(l.Addr().String())
	l.Close()
	return port
}

// entryPoints are the funcs of the package that take the address of a browser
// from a user. Each one returns the error of the address.
var entryPoints = map[string]func(t *testing.T, addr string) error{
	"modifyURL": func(t *testing.T, addr string) error {
		_, err := modifyURL(t.Context(), addr)
		return err
	},
	"DialContext": func(t *testing.T, addr string) error {
		_, err := DialContext(t.Context(), addr)
		return err
	},
	"NewAllocator": func(t *testing.T, addr string) error {
		allocCtx, allocCancel := NewAllocator(t.Context(), addr)
		defer allocCancel()
		ctx, cancel := chromedp.NewContext(allocCtx)
		defer cancel()
		return chromedp.Do(ctx)
	},
	"WebSocket": func(t *testing.T, addr string) error {
		_, err := dial(t.Context(), addr)
		return err
	},
}

// checkChain fails the test when the message of err, or of an error that it
// wraps, or the address in a *url.Error of the chain, shows one of the secrets.
func checkChain(t *testing.T, err error, secrets []string) {
	t.Helper()
	var walk func(error)
	walk = func(e error) {
		if e == nil {
			return
		}
		for _, secret := range secrets {
			if strings.Contains(e.Error(), secret) {
				t.Errorf("an error of the chain (%T) shows %q: %v", e, secret, e)
			}
		}
		var uerr *url.Error
		if errors.As(e, &uerr) {
			for _, secret := range secrets {
				if strings.Contains(uerr.URL, secret) {
					t.Errorf("the address of a *url.Error shows %q: %q", secret, uerr.URL)
				}
			}
		}
		switch u := e.(type) {
		case interface{ Unwrap() error }:
			walk(u.Unwrap())
		case interface{ Unwrap() []error }:
			for _, c := range u.Unwrap() {
				walk(c)
			}
		}
	}
	walk(err)
}

// TestEntryPointsHideAnAddressThatDoesNotParse checks that the error of an
// address that url.Parse refuses keeps its reason and shows no part of the
// address.
func TestEntryPointsHideAnAddressThatDoesNotParse(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name, addr, want string
		secrets          []string
	}{
		{"newline", "wss://h.example/session?token=SECRET\n", "invalid control character",
			[]string{"SECRET", "h.example"}},
		{"port", "wss://h.example:x/session?token=SECRET", `invalid port "…" after host`,
			[]string{"SECRET", "h.example", ":x"}},
		{"user and port", "wss://user:PASSWORD@h.example:x/session?token=SECRET", `invalid port "…" after host`,
			[]string{"SECRET", "PASSWORD", "user", "h.example"}},
		{"slash in the password", "wss://user:ab/cd@h.example/session?token=SECRET", `invalid port "…" after host`,
			[]string{"SECRET", "ab", "cd", "user", "h.example"}},
		{"query mark in the password", "wss://user:12ab?cd@h.example/session?token=SECRET", `invalid port "…" after host`,
			[]string{"SECRET", "12ab", "cd", "user", "h.example"}},
		{"bad escape in the password", "wss://user:p%zzw@h.example/session?token=SECRET", `invalid URL escape "…"`,
			[]string{"SECRET", "zz", "user", "h.example"}},
	} {
		for name, call := range entryPoints {
			t.Run(test.name+"/"+name, func(t *testing.T) {
				t.Parallel()

				err := call(t, test.addr)
				if err == nil {
					t.Fatal("want an error")
				}
				checkChain(t, err, test.secrets)
				if !strings.Contains(err.Error(), test.want) {
					t.Errorf("got %q, want the reason %q", err, test.want)
				}
			})
		}
	}
}

// TestEntryPointsHideAnAddressThatFailsToDial checks that no error of a dial
// that fails, and no error that it wraps, shows the user, the password or the
// query, and that the errors still wrap the cause.
func TestEntryPointsHideAnAddressThatFailsToDial(t *testing.T) {
	t.Parallel()

	port := closedPort(t)
	for _, test := range []struct {
		name, addr string
		secrets    []string
	}{
		{
			"user and password",
			"ws://user:pass@127.0.0.1:" + port + "/devtools/browser/x?token=SECRET",
			[]string{"SECRET", "pass", "user", "token="},
		},
		{
			"quote in the query",
			"ws://127.0.0.1:" + port + "/devtools/browser/x?token=SECRET\"MORE",
			[]string{"SECRET", "MORE", "token="},
		},
		{
			"wss with a fragment",
			"wss://user:pass@127.0.0.1:" + port + "/session?token=SECRET#FRAGMENT",
			[]string{"SECRET", "pass", "user", "FRAGMENT", "token="},
		},
		{
			"wss with a quote and a fragment",
			"wss://127.0.0.1:" + port + "/session?token=SECRET\"MORE#FRAGMENT",
			[]string{"SECRET", "MORE", "FRAGMENT", "token="},
		},
		{
			"encoded user",
			"ws://us%40er:p%3Ass@127.0.0.1:" + port + "/session?token=SECRET",
			[]string{"SECRET", "p%3Ass", "p:ss", "us%40er", "us@er", "token="},
		},
	} {
		for name, call := range entryPoints {
			if name == "modifyURL" {
				// It does not dial.
				continue
			}
			t.Run(test.name+"/"+name, func(t *testing.T) {
				t.Parallel()

				err := call(t, test.addr)
				if err == nil {
					t.Fatal("want an error")
				}
				checkChain(t, err, test.secrets)
				// The rest of the message stays.
				if !strings.Contains(err.Error(), "127.0.0.1:"+port) {
					t.Errorf("the error lost the host and port of the address: %v", err)
				}
				if runtime.GOOS != "windows" && !errors.Is(err, syscall.ECONNREFUSED) {
					t.Errorf("errors.Is does not find ECONNREFUSED: %v", err)
				}
				var opErr *net.OpError
				if !errors.As(err, &opErr) {
					t.Errorf("errors.As does not find a *net.OpError: %v", err)
				}
				var uerr *url.Error
				if !errors.As(err, &uerr) {
					t.Errorf("errors.As does not find a *url.Error: %v", err)
				}
			})
		}
	}
}

// TestDialErrorKeepsOtherText checks that the error of a dial shows the text
// around the address as it is, and that the body of a response that is not 101
// is as the server sent it.
func TestDialErrorKeepsOtherText(t *testing.T) {
	t.Parallel()

	// The scheme is not ws or wss, so the dialer quotes the address in the
	// message with no other part of the dial.
	addr := "http://user:pass@127.0.0.1:1/devtools/browser/x?token=SECRET"
	_, err := DialContext(t.Context(), addr)
	if err == nil {
		t.Fatal("want an error")
	}
	checkChain(t, err, []string{"SECRET", "pass", "user", "token="})
	if !strings.Contains(err.Error(), "is not ws or wss") {
		t.Errorf("the error lost its own text: %v", err)
	}
	if !errors.Is(err, websocket.ErrHandshake) {
		t.Errorf("errors.Is does not find ErrHandshake: %v", err)
	}

	// An address with no host.
	_, err = DialContext(t.Context(), "ws:///x?token=SECRET")
	if err == nil {
		t.Fatal("want an error")
	}
	checkChain(t, err, []string{"SECRET", "token="})
	if !errors.Is(err, websocket.ErrHandshake) {
		t.Errorf("errors.Is does not find ErrHandshake: %v", err)
	}

	// A server that names a part of the address in its answer gets no change.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "try 127.0.0.1:9/devtools/browser/x and token=other", http.StatusTeapot)
	}))
	defer srv.Close()
	addr = "ws://" + srv.Listener.Addr().String() + "/devtools/browser/x?token=SECRET"
	_, err = DialContext(t.Context(), addr)
	if err == nil {
		t.Fatal("want an error")
	}
	checkChain(t, err, []string{"SECRET"})
	for _, kept := range []string{"try 127.0.0.1:9/devtools/browser/x and token=other", "418"} {
		if !strings.Contains(err.Error(), kept) {
			t.Errorf("the error lost %q: %v", kept, err)
		}
	}
}
