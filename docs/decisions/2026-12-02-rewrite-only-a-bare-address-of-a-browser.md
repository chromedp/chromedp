# Rewrite only a bare address of a browser

Status: Decided on 2026-12-02.

This decision changes how `remote.NewAllocator` treats the address that it
gets. The discussion https://github.com/chromedp/chromedp/discussions/1650
asked to document `remote.NoModifyURL` for the complete address of a hosted
browser. The maintainer asked on 2026-12-02 for a fix of the cause instead,
with the tests that it needs. The maintainer accepted the proposal on the same
day, and asked to remove `NoModifyURL` if no address needs it.

## Context

By default, `NewAllocator` changes the address before it connects, in
`modifyURL` of `remote/util.go`. It does this for two reasons:

1. The WebSocket of a browser is `ws://HOST:PORT/devtools/browser/ID`, and
   Chrome picks a new random ID each time it starts. A person knows the host
   and the port, from the flag `--remote-debugging-port` or from a port that a
   container publishes. Chrome gives the full address at
   `http://HOST:PORT/json/version`. So when the address has no
   `/devtools/browser/`, `modifyURL` replaces its path with `/json/version`,
   reads the address there, and connects to it.
2. Since Chrome 66, the debugging port refuses a request with a `Host` header
   that is not an IP address or `localhost`. The rule stops DNS rebinding. So
   `forceIP` replaces a host name with its IP address, also in a complete
   `/devtools/browser/` address. A name of a container, such as
   `headless-shell:9222`, then works.

Both reasons hold for the debugging port of Chrome. A hosted browser service is
different. It gives a complete address with a path and a query of its own, such
as `wss://browser.example.com/session/ID?token=TOKEN`, behind a proxy with a
certificate for its name. For such an address, the steps fail or do harm:

- `modifyURL` drops the path, keeps the query, and sends the request to
  `/json/version?token=TOKEN`. The service has no such path, and the token
  goes to an address where it does not belong.
- `modifyURL` sets the scheme to `http` also for `wss`, so the request is not
  encrypted.
- `net.SplitHostPort` fails on an address with no port, such as
  `wss://browser.example.com/session`, so `NewAllocator` stops before it
  sends any request.
- `forceIP` replaces the name with an IP address, and TLS then fails, because
  the certificate names the host.

Today such a user must know to add `remote.NoModifyURL`.

## The decision

`modifyURL` rewrites only a bare address of the debugging port of Chrome. It
leaves every other address as the user gave it.

1. Discovery runs only for an address with no query and a path of `""`, `/`,
   `/json` or `/json/version`. It asks `/json/version` with no query. The
   scheme of the request is `https` for `wss` and `https`, and `http` for `ws`
   and `http`. An address with no port uses the default port of its scheme.
   If the answer is not 200 OK, the address is not a debugging port, because
   Chrome always answers. The allocator then connects to the address as it
   is. This covers a hosted service at the root path.
2. An address with `/devtools/browser/` connects as it is, except that the
   host name is replaced with its IP address when the scheme is `ws`. With
   `wss`, the name stays, for TLS.
3. Any other address, which has another path or a query, connects as it is.
   This is the case of a hosted service.
4. `NoModifyURL` is removed. The rules above leave each complete address as
   it is, so no address needs it. The package is not at v1, so the API can
   lose a name that has no use.
5. The error of a failed dial shows the address with no user, query or
   fragment, because a query can hold a token. v0.24.3 applies the rule in
   the dialer too, so the errors that the error wraps hide the address. An
   address that does not parse gives its reason with no quoted text.

One case is not covered. A plain `ws` proxy that routes by host name, with a
`/devtools/browser/` path, gets an IP address in place of its name. Chrome
needs the IP address, and a proxy that routes by name usually has TLS, with
`wss`, which keeps the name.

| Address | Before | After |
| --- | --- | --- |
| `ws://127.0.0.1:9222` or `ws://127.0.0.1:9222/` | discovery | discovery |
| `http://127.0.0.1:9222/` or `http://127.0.0.1:9222/json/version` | discovery | discovery |
| `ws://headless-shell:9222/` | discovery, by IP address | discovery, by IP address |
| `ws://headless-shell:9222/devtools/browser/ID` | name replaced by IP address | name replaced by IP address |
| `wss://browser.example.com/devtools/browser/ID` | fails: no port | connects as it is |
| `wss://browser.example.com/session/ID?token=TOKEN` | fails: no port | connects as it is |
| `ws://127.0.0.1:8080/gateway/session?grant=G` | asks `/json/version?grant=G`, and fails | connects as it is |
| `wss://browser.example.com:443/` | asks `http://IP:443/json/version`, and fails | asks `https://browser.example.com:443/json/version` |
| `wss://browser.example.com/` with no `/json/version` | fails | asks `/json/version`, gets 404, and connects as it is |

The first four rows, which are the cases that work today, do not change.

## The tests

The tests are in `remote/address_test.go`. The tests of `modifyURL` run with
no browser. The type `finder` has two fields that only the tests set:
`lookupIP`, the lookup of a host name, which is
`net.DefaultResolver.LookupIPAddr` by default, and `client`, the HTTP client
of discovery, which is `http.DefaultClient` by default. Each test makes its
own `finder`, so the tests run in parallel.

1. `TestModifyURLDiscovers` runs a fake debugging port with
   `httptest.NewServer`. The server records each request and answers
   `/json/version` with a `webSocketDebuggerUrl`. For each bare address of
   the table, the test checks that `modifyURL` returns that address, and that
   the server got one request, `GET /json/version`, with no query. A host
   name needs one lookup.
2. `TestModifyURLKeepsACompleteAddress` gives addresses with another path or
   a query, with `ws` and `wss`, with and without a port, and with a host name
   that does not resolve, such as `browser.invalid`. The test checks that
   `modifyURL` returns each address as it is, that the fake server got no
   request, and that `lookupIP` was not called.
3. `TestModifyURLResolvesOnlyPlainWebSocket` sets `lookupIP` to a func that
   returns `192.0.2.1` and counts its calls. It checks that
   `ws://name:9222/devtools/browser/ID` becomes
   `ws://192.0.2.1:9222/devtools/browser/ID`, and that
   `wss://name/devtools/browser/ID` stays as it is, with no call.
4. `TestModifyURLDiscoversOverTLS` runs the fake debugging port with
   `httptest.NewTLSServer`, sets `client` to the client of that
   server, and checks that `wss://HOST:PORT/` asks
   `https://HOST:PORT/json/version`.
5. `TestModifyURLSendsNoQuery` gives
   `ws://HOST:PORT/?token=T`. That address has a query, so it is complete,
   and the test checks that the fake server got no request.
6. `TestAllocatorHostedAddress` runs Chrome, as the other tests of `remote`
   do, behind a test proxy. The proxy forwards a WebSocket upgrade on
   `/gateway/session/fixture?grant=example` to Chrome, and answers 404 for
   any other path. The test calls `NewAllocator` with that address and no
   option, reads the title of a page, and checks that the proxy got no
   request for another path. This is the case of the discussion.
7. `TestModifyURLAnswers` checks that a 404 or a 401 gives the address as it
   is, and that an answer with no `webSocketDebuggerUrl`, or that is not
   JSON, gives an error and does not panic.
8. `TestAllocatorErrorHidesQuery` and `TestRedactURL` check that the error
   of a failed dial does not show the token in the query.

The test `TestAllocator` covers discovery from `ws`, from `http` and from
`/json/version`, and a host name. Its case of `NoModifyURL` is gone with the
option. `TestDialTimeout` and `TestAllocatorDialHTTPHeader` used
`NoModifyURL` to dial a fake server. They now give a complete address.

## The documents

- The doc comment of `NewAllocator` lists the three cases.
- The doc comment of `WithDialHTTPHeader` no longer says to use `NoModifyURL`
  for a hosted service, because a complete address needs no option.
- `docs/MIGRATION.md` and `docs/PROGRESS.md` name the change. The README
  section "Remote browser" and the guide "Connect to a browser" of
  chromedp.dev name the case of a hosted service.
- The example `remote` of `chromedp/examples` no longer prints the address in
  an error, because a hosted address can hold a token. The README of the
  example says that a complete address works as it is.

## What is not decided

- Discovery for an address with a query. A service that needs a token for
  `/json/version` gives the complete address of the WebSocket, and that
  address works as it is.
- A link to a hosted service in the documents of chromedp.
