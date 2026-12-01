package remote

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/chromedp/chromedp"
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
