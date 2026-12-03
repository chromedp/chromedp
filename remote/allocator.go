package remote

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/chromedp/chromedp"
)

// defaultDialTimeout is how long the dial of a websocket can take, unless
// [WithDialTimeout] sets another time.
const defaultDialTimeout = 10 * time.Second

// NewAllocator creates a new context with an [Allocator]. Use it with
// chromedp.NewContext. The url is the address of a browser, in one of these
// forms:
//
//   - The bare address of the debugging port of Chrome, such as
//     "ws://127.0.0.1:9222" or "http://127.0.0.1:9222/". It has no query, and
//     its path is "", "/", "/json" or "/json/version". The allocator sends a
//     request to "/json/version" of the port, with "https" for "wss" and
//     "https", and "http" otherwise, and connects to the websocket address in
//     the answer. If the answer is not 200 OK, the allocator connects to the
//     url as it is.
//   - The websocket address of Chrome, such as
//     "ws://127.0.0.1:9222/devtools/browser/ID". The allocator connects to it.
//     With "ws", it first replaces a host name with its IP address, because
//     Chrome refuses a "Host" header that is not an IP address or "localhost".
//   - Any other address, with another path or a query, such as the address of
//     a hosted browser service. The allocator connects to it as it is.
//
// The errors of the allocator, and the errors that they wrap, do not show the
// user, the query or the fragment of the url, because a query can hold a
// token. A url that does not parse gives its reason with no quoted text.
func NewAllocator(parent context.Context, url string, opts ...Option) (context.Context, context.CancelFunc) {
	a := &Allocator{
		wsURL:       url,
		dialTimeout: defaultDialTimeout,
	}
	for _, o := range opts {
		o(a)
	}
	return chromedp.NewAllocatorContext(parent, a)
}

// Option is an option of an [Allocator].
type Option = func(*Allocator)

// Allocator is a chromedp.Allocator which connects to an already running Chrome
// process through a websocket URL.
type Allocator struct {
	wsURL string

	// dialHTTPHeader is set by WithDialHTTPHeader. Allocate sends it with the
	// websocket handshake.
	dialHTTPHeader http.Header

	// dialTimeout is set by WithDialTimeout.
	dialTimeout time.Duration

	wg sync.WaitGroup
}

// Allocate satisfies the chromedp.Allocator interface.
func (a *Allocator) Allocate(ctx context.Context, opts ...chromedp.BrowserOption) (*chromedp.Browser, error) {
	if chromedp.FromContext(ctx) == nil {
		return nil, chromedp.ErrInvalidContext
	}

	wsURL, err := modifyURL(ctx, a.wsURL)
	if err != nil {
		return nil, fmt.Errorf("finding the websocket address: %w", err)
	}

	// Use a different context for the websocket, so that we can close the
	// relevant pages before we close the websocket connection.
	wctx, cancel := context.WithCancel(context.Background())

	// for the entire allocator
	a.wg.Go(func() {
		<-ctx.Done()
		chromedp.Cancel(ctx) // block until all pages are closed
		cancel()             // close the websocket connection
	})

	dialCtx := wctx
	if a.dialTimeout > 0 {
		var dialCancel context.CancelFunc
		dialCtx, dialCancel = context.WithTimeout(wctx, a.dialTimeout)
		defer dialCancel()
	}
	var dialOpts []DialOption
	if len(a.dialHTTPHeader) > 0 {
		dialOpts = append(dialOpts, WithConnHTTPHeader(a.dialHTTPHeader))
	}
	conn, err := DialContext(dialCtx, wsURL, dialOpts...)
	if err != nil {
		return nil, fmt.Errorf("could not dial %q: %w", redactURL(wsURL), err)
	}
	return chromedp.NewBrowserTransport(wctx, conn, opts...)
}

// Wait satisfies the chromedp.Allocator interface.
func (a *Allocator) Wait() {
	a.wg.Wait()
}

// Attaches satisfies the chromedp.Attacher interface. It always returns true,
// because the allocator connects to a browser that runs already.
func (a *Allocator) Attaches() bool {
	return true
}

// WithDialHTTPHeader is an [Option] that sets HTTP headers on the websocket
// handshake request to the remote browser. A hosted browser service can need an
// Authorization header. The option copies the header, so a later change of h has
// no effect.
//
// The headers go with the websocket request only. The request to
// "/json/version", which NewAllocator sends for a bare address, has no
// headers. Give a hosted service its complete websocket address, which the
// allocator connects to as it is. For example:
//
//	remote.NewAllocator(ctx, wsURL,
//		remote.WithDialHTTPHeader(http.Header{
//			"Authorization": {"Bearer " + token},
//		}))
func WithDialHTTPHeader(h http.Header) Option {
	return func(a *Allocator) {
		a.dialHTTPHeader = h.Clone()
	}
}

// WithDialTimeout is an [Option] that sets the timeout for the dial of the
// websocket address of the browser. The default is ten seconds. Use a zero
// duration for no timeout.
func WithDialTimeout(d time.Duration) Option {
	return func(a *Allocator) {
		a.dialTimeout = d
	}
}
