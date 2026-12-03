package remote

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/chromedp/chromedp/remote/internal/websocket"
)

// discoveryTimeout is how long the request to "/json/version" can take.
const discoveryTimeout = 20 * time.Second

// finder finds the websocket address of a browser. The tests set its fields.
// The allocator uses defaultFinder.
type finder struct {
	// lookupIP finds the IP addresses of a host name.
	lookupIP func(ctx context.Context, host string) ([]net.IPAddr, error)
	// client sends the request to "/json/version".
	client *http.Client
}

var defaultFinder = finder{
	lookupIP: net.DefaultResolver.LookupIPAddr,
	client:   http.DefaultClient,
}

// modifyURL returns the websocket address to dial for urlstr. It changes only
// the bare address of the debugging port of Chrome:
//
//   - An address with no query and a path of "", "/", "/json" or
//     "/json/version", such as "ws://127.0.0.1:9222", is the debugging port
//     of Chrome. modifyURL asks "/json/version" for the websocket address. If
//     the answer is not 200 OK, the address is not a debugging port, and
//     modifyURL returns it as it is.
//   - An address with "/devtools/browser/" in its path is the websocket of
//     Chrome. modifyURL replaces the host name with its IP address when the
//     scheme is "ws" or "http", and returns the address.
//   - Any other address, which has another path or a query, is the address
//     of a hosted service. modifyURL returns it as it is.
func modifyURL(ctx context.Context, urlstr string) (string, error) {
	return defaultFinder.find(ctx, urlstr)
}

// find implements [modifyURL].
func (f finder) find(ctx context.Context, urlstr string) (string, error) {
	u, err := parseAddress(urlstr)
	if err != nil {
		return "", err
	}
	secure := u.Scheme == "wss" || u.Scheme == "https"
	switch {
	case strings.Contains(u.Path, "/devtools/browser/"):
		if secure {
			// TLS needs the name of the certificate.
			return urlstr, nil
		}
		host, err := f.resolveHost(ctx, u.Hostname())
		if err != nil {
			return "", err
		}
		u.Host = joinHostPort(host, u.Port())
		return u.String(), nil
	case u.RawQuery != "" || u.ForceQuery || !isBarePath(u.Path):
		return urlstr, nil
	}
	return f.discover(ctx, urlstr, u, secure)
}

// isBarePath reports whether path is a path of the debugging port of Chrome
// that discovery can replace.
func isBarePath(path string) bool {
	switch strings.TrimSuffix(path, "/") {
	case "", "/json", "/json/version":
		return true
	}
	return false
}

// discover asks "/json/version" of the debugging port at u for the websocket
// address of the browser.
func (f finder) discover(ctx context.Context, urlstr string, u *url.URL, secure bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()

	// The request has the path "/json/version" and no query, user or
	// fragment.
	d := &url.URL{Scheme: "http", Host: u.Host, Path: "/json/version"}
	if secure {
		d.Scheme = "https"
	} else {
		// Since Chrome 66, the debugging port refuses a "Host" header that
		// is not an IP address or "localhost".
		host, err := f.resolveHost(ctx, u.Hostname())
		if err != nil {
			return "", err
		}
		d.Host = joinHostPort(host, u.Port())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.String(), nil)
	if err != nil {
		return "", err
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// Chrome always answers. This is another service, and the address
		// is its websocket.
		return urlstr, nil
	}
	// Chrome makes the address from the "Host" header of the request. For
	// example, with a container that publishes the port 9222 of Chrome as
	// 9000, the answer of "http://127.0.0.1:9000/json/version" has
	// "ws://127.0.0.1:9000/devtools/browser/...".
	var v struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return "", fmt.Errorf("reading %s: %w", d, err)
	}
	if v.WebSocketDebuggerURL == "" {
		return "", fmt.Errorf("reading %s: no webSocketDebuggerUrl", d)
	}
	return v.WebSocketDebuggerURL, nil
}

// resolveHost returns an IP address of host. An IP address and "localhost"
// stay as they are.
func (f finder) resolveHost(ctx context.Context, host string) (string, error) {
	if host == "localhost" || net.ParseIP(host) != nil {
		return host, nil
	}
	addrs, err := f.lookupIP(ctx, host)
	if err != nil {
		return "", err
	}
	if len(addrs) == 0 {
		return "", &net.DNSError{Err: "no addresses", Name: host, IsNotFound: true}
	}
	return addrs[0].IP.String(), nil
}

// joinHostPort joins host and port as the host of a URL. The port can be
// empty.
func joinHostPort(host, port string) string {
	if port != "" {
		return net.JoinHostPort(host, port)
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

// redactURL returns urlstr with no user, query or fragment, for an error
// message. A hosted address can hold a token in its query.
func redactURL(urlstr string) string {
	return websocket.RedactURL(urlstr)
}

// parseAddress parses the address of a browser. When the address does not
// parse, the error keeps the reason and drops the text that it quotes.
func parseAddress(urlstr string) (*url.URL, error) {
	return websocket.ParseAddress(urlstr)
}
