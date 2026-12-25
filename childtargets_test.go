package chromedp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/target"
)

// childSite serves three sites on one server, for a browser that maps every
// host name *.test to 127.0.0.1. The page of a.test holds an iframe from b.test
// and a worker. The iframe holds an iframe from c.test and a worker. Each one
// adds a line to the list "got" of the page.
type childSite struct {
	port string

	mu     sync.Mutex
	agents map[string]string // the User-Agent of the last request, by host and path
}

func (s *childSite) url(site, path string) string {
	return "http://" + site + ".test:" + s.port + path
}

func (s *childSite) agent(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.agents[key]
}

func (s *childSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.Host)
	s.mu.Lock()
	s.agents[host+r.URL.Path] = r.UserAgent()
	s.mu.Unlock()
	w.Header().Set("Content-Type", "text/html")
	switch r.URL.Path {
	case "/page":
		fmt.Fprintf(w, `<script>
			window.got = [];
			onmessage = e => got.push(e.data);
			new Worker('/worker.js').onmessage = e => got.push('page worker');
		</script><iframe id="frame" src="%s"></iframe>`, s.url("b", "/child"))
	case "/child":
		fmt.Fprintf(w, `<script>
			top.postMessage('child ' + navigator.userAgent, '*');
			new Worker('/worker.js').onmessage = e => top.postMessage('child worker', '*');
		</script><img src="/image.png"><iframe src="%s"></iframe>`, s.url("c", "/grandchild"))
	case "/grandchild":
		fmt.Fprint(w, `<script>top.postMessage('grandchild ' + navigator.userAgent, '*')</script>`)
	case "/worker.js":
		w.Header().Set("Content-Type", "text/javascript")
		fmt.Fprint(w, `postMessage('started')`)
	default:
		http.NotFound(w, r)
	}
}

// childTargetsContext starts a browser and a childSite, and returns a context of
// a tab with opts.
func childTargetsContext(t *testing.T, browserOpts []ContextOption, opts ...ContextOption) (context.Context, *childSite) {
	t.Helper()
	site := &childSite{agents: make(map[string]string)}
	s := httptest.NewServer(site)
	t.Cleanup(s.Close)
	_, site.port, _ = net.SplitHostPort(s.Listener.Addr().String())

	allocCtx, cancel := NewExecAllocator(context.Background(),
		append(slices.Clone(allocOpts), Flag("host-resolver-rules", "MAP *.test 127.0.0.1"))...)
	t.Cleanup(cancel)
	ctx, cancel := NewContext(allocCtx, browserOpts...)
	t.Cleanup(cancel)
	if err := Do(ctx); err != nil {
		t.Fatal(err)
	}
	ctx, cancel = NewContext(ctx, opts...)
	t.Cleanup(cancel)
	ctx, cancel = context.WithTimeout(ctx, 60*time.Second)
	t.Cleanup(cancel)
	return ctx, site
}

// waitGot waits until the page has a line with each prefix, and returns the lines.
func waitGot(t *testing.T, ctx context.Context, prefixes ...string) []string {
	t.Helper()
	for {
		got, err := Run(ctx, Evaluate[[]string]("window.got"))
		if err != nil {
			t.Fatalf("waiting for the lines %q, got %q: %v", prefixes, got, err)
		}
		if !slices.ContainsFunc(prefixes, func(prefix string) bool {
			return !slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, prefix) })
		}) {
			return got
		}
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for the lines %q, got %q: %v", prefixes, got, ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// skipNoIframeTarget skips a test that needs a target for a cross-site iframe.
func skipNoIframeTarget(t *testing.T) {
	t.Helper()
	if os.Getenv("HEADLESS_SHELL") != "" {
		t.Skip("headless-shell runs a cross-site iframe in the process of the tab")
	}
}

func TestWithChildTargets(t *testing.T) {
	t.Parallel()
	skipNoIframeTarget(t)

	setAgent := func(ctx context.Context, t *Target, agent string) error {
		_, err := cdp.Call(ctx, t, emulation.SetUserAgentOverride, emulation.SetUserAgentOverrideParams{UserAgent: agent})
		return err
	}
	var (
		mu     sync.Mutex
		types  []string
		iframe int
	)
	requests := make(chan string, 100)
	ctx, site := childTargetsContext(t, nil, WithChildTargets(func(ctx context.Context, t *Target, info *target.Info) error {
		mu.Lock()
		types = append(types, info.Type)
		if info.Type == "iframe" {
			iframe++
		}
		agent := fmt.Sprintf("iframe-%d", iframe)
		mu.Unlock()
		if info.Type != "iframe" {
			return nil
		}
		if _, err := cdp.Call(ctx, t, network.Enable, network.EnableParams{}); err != nil {
			return err
		}
		// The target stays usable after the func returned.
		events := cdp.Events(ctx, t, network.RequestWillBeSent)
		go func() {
			for ev, err := range events {
				if err != nil {
					return
				}
				requests <- ev.Request.URL
			}
		}()
		return setAgent(ctx, t, agent)
	}))
	if err := Do(ctx,
		func(ctx context.Context, t *Target) (Void, error) { return Void{}, setAgent(ctx, t, "tab") },
		Navigate(site.url("a", "/page")),
	); err != nil {
		t.Fatal(err)
	}
	got := waitGot(t, ctx, "page worker", "child worker", "child iframe-1", "grandchild iframe-2")
	if len(got) != 4 {
		t.Errorf("want 4 lines, got %q", got)
	}

	for key, want := range map[string]string{
		"b.test/child":      "tab",      // the settings of the parent
		"b.test/image.png":  "iframe-1", // the settings of the child
		"c.test/grandchild": "iframe-1",
	} {
		if got := site.agent(key); got != want {
			t.Errorf("want the User-Agent %q in the request for %s, got %q", want, key, got)
		}
	}

	mu.Lock()
	slices.Sort(types)
	if want := []string{"iframe", "iframe", "worker", "worker"}; !slices.Equal(types, want) {
		t.Errorf("want calls for %q, got %q", want, types)
	}
	mu.Unlock()

	image := site.url("b", "/image.png")
	for {
		select {
		case url := <-requests:
			if url == image {
				return
			}
		case <-ctx.Done():
			t.Fatalf("no request event for %s: %v", image, ctx.Err())
		}
	}
}

// TestWithChildTargetsWorker needs no cross-site iframe, so it also runs with
// headless-shell.
func TestWithChildTargetsWorker(t *testing.T) {
	t.Parallel()

	paused := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	ctx, site := childTargetsContext(t, nil, WithChildTargets(func(ctx context.Context, _ *Target, info *target.Info) error {
		if info.Type != "worker" {
			return nil
		}
		once.Do(func() { close(paused) })
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	}))
	if err := Do(ctx, Navigate(site.url("a", "/page"))); err != nil {
		t.Fatal(err)
	}
	select {
	case <-paused:
	case <-ctx.Done():
		t.Fatal("no call for the worker")
	}
	// The worker must not start before the func returns.
	time.Sleep(300 * time.Millisecond)
	got, err := Run(ctx, Evaluate[[]string]("window.got"))
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(got, "page worker") {
		t.Errorf("the worker started before the func returned: %q", got)
	}
	close(release)
	waitGot(t, ctx, "page worker", "child worker")
}

func TestWithChildTargetsError(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var logged []string
	errf := func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		logged = append(logged, fmt.Sprintf(format, args...))
	}
	ctx, site := childTargetsContext(t, []ContextOption{WithErrorf(errf)},
		WithChildTargets(func(context.Context, *Target, *target.Info) error { return errors.New("no luck") }))
	if err := Do(ctx, Navigate(site.url("a", "/page"))); err != nil {
		t.Fatal(err)
	}
	// Every child runs, although the func failed for each one.
	waitGot(t, ctx, "page worker", "child worker", "child ", "grandchild ")
	mu.Lock()
	defer mu.Unlock()
	if !slices.ContainsFunc(logged, func(s string) bool {
		return strings.Contains(s, "of the type worker: no luck")
	}) {
		t.Errorf("want the error of the func in the log, got %q", logged)
	}
}

func TestWithChildTargetsDetach(t *testing.T) {
	t.Parallel()
	skipNoIframeTarget(t)

	type child struct {
		typ string
		ctx context.Context
		t   *Target
	}
	children := make(chan child, 10)
	ctx, site := childTargetsContext(t, nil, WithChildTargets(func(ctx context.Context, t *Target, info *target.Info) error {
		children <- child{info.Type, ctx, t}
		return nil
	}))
	if err := Do(ctx, Navigate(site.url("a", "/page"))); err != nil {
		t.Fatal(err)
	}
	waitGot(t, ctx, "page worker", "child worker", "grandchild ")
	if _, err := Run(ctx, Evaluate[int]("document.getElementById('frame').remove(), 1")); err != nil {
		t.Fatal(err)
	}
	// Both iframes and the worker of the first one end. The worker of the page
	// stays.
	ended := 0
	for range 4 {
		c := <-children
		select {
		case <-c.ctx.Done():
			ended++
			if _, err := cdp.Call(ctx, c.t, network.Enable, network.EnableParams{}); !errors.Is(err, ErrTargetDetached) {
				t.Errorf("want ErrTargetDetached from the %s, got %v", c.typ, err)
			}
		case <-time.After(2 * time.Second):
			if c.typ != "worker" {
				t.Errorf("the context of the %s did not end", c.typ)
			}
		}
	}
	if ended != 3 {
		t.Errorf("want 3 children that ended, got %d", ended)
	}
}

// TestWithChildTargetsCancel cancels the tab while the func holds a child.
func TestWithChildTargetsCancel(t *testing.T) {
	t.Parallel()

	started := make(chan struct{}, 10)
	ended := make(chan struct{}, 10)
	ctx, site := childTargetsContext(t, nil)
	tabCtx, _ := NewContext(ctx, WithChildTargets(func(ctx context.Context, _ *Target, _ *target.Info) error {
		started <- struct{}{}
		<-ctx.Done()
		ended <- struct{}{}
		return ctx.Err()
	}))
	if err := Do(ctx); err != nil {
		t.Fatal(err)
	}
	go func() { _ = Do(tabCtx, Navigate(site.url("a", "/page"))) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("no call for a child")
	}
	if err := Cancel(tabCtx); err != nil {
		t.Errorf("canceling the tab: %v", err)
	}
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Error("the context of the child did not end with the tab")
	}
}

// TestWithChildTargetsExistingTab attaches to a tab that runs already, and then
// leaves the tab while the func holds a new child.
func TestWithChildTargetsExistingTab(t *testing.T) {
	t.Parallel()

	ctx, site := childTargetsContext(t, nil)
	if err := Do(ctx, Navigate(site.url("a", "/page"))); err != nil {
		t.Fatal(err)
	}
	waitGot(t, ctx, "page worker", "child worker")

	calls := make(chan struct{}, 10)
	hold := make(chan struct{})
	tabCtx, _ := NewContext(ctx, WithTargetID(FromContext(ctx).Target.TargetID), WithDetachOnCancel(),
		WithChildTargets(func(ctx context.Context, _ *Target, info *target.Info) error {
			if info.Type != "worker" {
				return nil
			}
			calls <- struct{}{}
			select {
			case <-hold:
				<-ctx.Done()
			default:
			}
			return nil
		}))
	if err := Do(tabCtx); err != nil {
		t.Fatal(err)
	}
	waitCall := func(what string) {
		t.Helper()
		select {
		case <-calls:
		case <-ctx.Done():
			t.Fatalf("no call for %s", what)
		}
	}
	waitCall("the worker that runs already")

	close(hold)
	if _, err := Run(ctx, Evaluate[int]("new Worker('/worker.js').onmessage = () => got.push('late worker'), 1")); err != nil {
		t.Fatal(err)
	}
	waitCall("the new worker")
	if err := Cancel(tabCtx); err != nil {
		t.Errorf("canceling the second context: %v", err)
	}
	// The cancellation releases the worker. Chrome does not do it, because the
	// first context is still attached to the tab.
	waitGot(t, ctx, "late worker")
}

// TestWithChildTargetsClosedTab cancels a context whose tab is closed already.
// The cancellation must not wait for replies that never come.
func TestWithChildTargetsClosedTab(t *testing.T) {
	t.Parallel()

	ctx, site := childTargetsContext(t, nil)
	if err := Do(ctx, Navigate(site.url("a", "/page"))); err != nil {
		t.Fatal(err)
	}
	other, _ := NewContext(ctx)
	if err := Do(other, Navigate(site.url("a", "/page"))); err != nil {
		t.Fatal(err)
	}
	tabCtx, _ := NewContext(ctx, WithTargetID(FromContext(other).Target.TargetID), WithDetachOnCancel(),
		WithChildTargets(func(context.Context, *Target, *target.Info) error { return nil }))
	detached, err := Detached(tabCtx)
	if !errors.Is(err, ErrNoTarget) {
		t.Fatalf("Detached before the attach gave %v", err)
	}
	if err := Do(tabCtx); err != nil {
		t.Fatal(err)
	}
	if detached, err = Detached(tabCtx); err != nil {
		t.Fatal(err)
	}
	if err := Cancel(other); err != nil {
		t.Fatal(err)
	}
	select {
	case <-detached:
	case <-ctx.Done():
		t.Fatal("the tab did not detach")
	}
	start := time.Now()
	err = Cancel(tabCtx)
	if d := time.Since(start); d >= closeTargetTimeout {
		t.Errorf("canceling took %v, with the error %v", d, err)
	}
	t.Logf("canceling took %v, with the error %v", time.Since(start), err)
}
