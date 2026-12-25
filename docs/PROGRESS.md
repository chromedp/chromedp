# Progress

This file records where the work stands, so that a session that ends or
crashes can resume. Update it when a piece of work starts or ends. Work that
is known and not done goes in [`BACKLOG.md`](BACKLOG.md), and a decision goes
in [`decisions/`](decisions/README.md).

## Changes after v0.25.0

These changes are not in a release yet. No Go code of the package changed.

- Changed: the workflow `macos.yml` uses the runner `macos-15-intel`, no longer `macos-latest`, because GitHub is always short of `arm64` runners for macOS. No CI job runs the tests on Apple silicon now. The decision is in `decisions/2026-12-26-the-macos-tests-run-on-an-intel-runner.md`.

## Changes in v0.25.0

These changes are in the release v0.25.0.

- Added: the context option `WithChildTargets` calls a func for each cross-site iframe and each worker of the tab, before Chrome runs it. So a program can change a setting of the child in time. The proposal is in the discussion 1654. The decision is in `decisions/2026-12-25-prepare-a-child-target-before-it-runs.md`.
- Fixed: the subtest `program that never answers` of `TestExecAllocatorPipeStartFailure` always failed on a macOS machine. macOS scans a new script before its first run, and that takes longer than the limit of 500 milliseconds in the test. The limit on macOS is now 15 seconds. Only the test changed.
- Changed: `test` requires the core v0.24.9, no longer v0.24.8.

## Changes in v0.24.9

These changes are in the release v0.24.9. No Go code of the package changed.

- Changed: the core and `test` require `cdproto` v0.162.7, which has the protocol of Chrome 162. `test` requires the core v0.24.8, no longer v0.21.0.
- Added: the workflow `release.yml` publishes a GitHub release from the message of an annotated version tag.
- Changed: the macOS tests are no longer in the workflow `test.yml`. They are in `macos.yml`, which a person starts, because GitHub often has no free macOS runner. `test.yml` runs `go build` and `go vet` for macOS on Linux. The decision is in `decisions/2026-12-25-macos-tests-start-by-hand.md`.

## Changes in v0.24.8

These changes are in the release v0.24.8. Each one has its own test.

- Fixed: `SetValue(sel, "")` failed with "could not set value on node". `CallFunctionOn` passed an argument that encodes as `""`, `null`, `{}` or `[]` as `undefined`. The cause was in `cdproto` v0.160.12. The tag of `runtime.CallArgument.Value` had `omitempty`, so the JSON package left out these four values. `pdlgen` now writes only `omitzero` for a raw JSON value. The decision is `2026-12-09-a-raw-json-value-is-left-out-only-when-nil.md` in `pdlgen`. The core and `test` now require `cdproto` v0.161.4, which has the fix. The tests `TestSetValueEmpty` and `TestCallFunctionOnEmptyArguments` fail with v0.160.12 and pass with v0.161.4. `Clear` does not use an argument since v0.24.7, so this did not affect it.
- Fixed: `ExecAllocator.Allocate` waited with no limit for the first answer of the browser on the pipe. On macOS CI for the tag v0.24.7, Chrome kept the pipe open and sent no answer, and `ExampleEvents_consoleLog` hung until the test timeout of 10 minutes. The allocator now waits 30 seconds by default. Then it kills the browser and returns an error that wraps the new `ErrStartTimeout`, with the output of the browser. The new option `StartTimeout` changes the limit. A context that ends first still gives the error of the context. The decision is in `decisions/2026-12-09-limit-the-wait-for-the-first-answer-of-the-browser.md`, and the maintainer has not confirmed it.
- Fixed: the subtest `program that exits` of `TestExecAllocatorPipeStartFailure` appended to the shared `allocOpts`. Parallel subtests that do the same can overwrite the `ExecPath` of each other. The subtests now copy the list first. Only the test changed.

## Changes in v0.24.7

These changes are in the release v0.24.7. Each one has its own test.

- Fixed: `SendKeys` read the attributes of the node before it took the lock of the node. The target rewrites them under the lock when a DOM event arrives, so `go test -race` reported a data race when the page changed the element during the action. `SendKeys` now reads them under the lock. The report is in the discussion 1653, with the test.
- Fixed: `Clear` did not clear the text that the user typed. It removed the `value` attribute of an input and emptied the text node of a textarea, and both are only the default value. A field stops to follow its default value when the user types. `Clear` also failed with "does not have child #text node" on an empty textarea and on the second `Clear` of a textarea, because Chrome removes the empty text node. `Clear` now sets the `value` property to `""`, and sends the `input` and `change` events, as `SetValue` does. It keeps the default value, which a reset of the form brings back. It no longer reads the children of the node, so the data race of the discussion 1653 in `Clear` is gone too.

## Changes in v0.24.6

These changes are in the release v0.24.6.

- Fixed: `TestAttachWhileDOMEventsArrive` sometimes hung until the timeout of the tests. Its fake browser wrote the DOM events on the goroutine that read the commands. `io.Pipe` has no buffer, so the fake blocked on an event while chromedp blocked on the write of its next command. The fake now writes on its own goroutine. Only the test changed. It hung on Windows CI for the tag v0.24.5.

## Changes in v0.24.5

These changes are in the release v0.24.5. Each one has its own test.

- Fixed: `Events`, `BrowserEvents` and `Console` sometimes ended without an error when their context ended, although their docs promise the error of the context. When the context ends, `endWith` and `Console` close the channel of the subscription. The iterator then saw the closed channel and the end of the context at the same time, and a `select` picked the closed channel at random. Now the iterator yields the error of the context when the channel closes after the context ended. `TestEventsCancel` failed once on macOS CI because of it.

## Changes in v0.24.4

These changes are in the release v0.24.4. Each one has its own test.

- Fixed: when a browser started and then failed, for example when it exited before the connection, the next action on the same context started a second browser. Each browser closed the channel `allocated` of the context when its process exited, so the second exit panicked with "close of closed channel". The context now keeps the error of the failed start, and the next action returns it and starts no browser. An allocator that attaches, such as `remote.NewAllocator`, starts no process, so its context still tries to attach again after a failed attach. The report is in the discussion 1652, with the fix.

## Changes in v0.24.3

These changes are in the release v0.24.3. Each one has its own test.

- Fixed: the error of a failed dial in `remote` still showed the token of the address in two cases. When the address did not parse, for example with a newline at its end or a port that is not a number, the error of `url.Parse` quoted the whole address. The error of the dialer quoted the address too, as `Get "http://...?token=T"`, so redacting only the outer message was not enough. Now `NewAllocator` and `DialContext` parse the address first, and `WebSocket` gets it through `DialContext`. An address that does not parse gives its reason with no quoted text, such as `invalid port "…" after host`, because a part of a password can sit in that text. The dialer in `remote/internal/websocket` redacts at the source: its messages, and the `*url.Error` that it wraps, hold the address with no user, query or fragment, with the original `ws` or `wss` scheme. `errors.Is` and `errors.As` still find the cause. The body of a response that is not 101 is shown as the server sent it, and is not redacted. The decision `decisions/2026-12-02-rewrite-only-a-bare-address-of-a-browser.md` promises that the error hides the query. The report of the two cases is in the discussion 1651, with the fix.

## Changes in v0.24.2

These changes are in the release v0.24.2. Each one has its own test.

- Changed: `remote.NewAllocator` asks `/json/version` only for a bare address of the debugging port of Chrome, with no query and a path of `""`, `/`, `/json` or `/json/version`. It asks over `https` for `wss`, and with no query. If the answer is not 200 OK, it uses the address as it is. It uses any other address as it is, so the complete address of a hosted service works with no option. It replaces a host name with an IP address only for `ws`, never for `wss`. The error of a failed dial no longer shows the query of the address, which can hold a token. The discussion 1650 reported the case. The decision is in `decisions/2026-12-02-rewrite-only-a-bare-address-of-a-browser.md`.
- Removed: `remote.NoModifyURL`. No address needs it.

## Changes after v0.24.0

These changes are in the release v0.24.1. Each one has its own test.

- Fixed: an attach to a target that exists, with `WithTargetID`, raced with the DOM events of the page. `newTarget` walked the document into the nodes of the frame on the goroutine of the caller, under the lock of the frame, while `domEvent` read the nodes on the goroutine of the target without that lock. `domEvent` now reads the nodes only under the lock. The report is in the discussion 1649, with the fake browser that `TestAttachWhileDOMEventsArrive` uses.

## Changes after v0.23.1

These changes are not in a release yet. The first release that has them is v0.24.0. Each one has its own test.

- Added: the context option `WithRuntimeDisabled` attaches without `Runtime.enable`, so that a page cannot tell from the console that the protocol drives it. The queries and `Poll` then run in an isolated world. `ExposeFunc` returns an error that wraps the new `ErrRuntimeDisabled`. The proposal is in the discussion 1647. The decision is in `decisions/2026-11-18-attach-with-the-runtime-domain-disabled.md`.
- Fixed: a `Poll` in a frame took a read lock on `frameMu` twice, and hung when a frame event waited for the write lock between the two.

## Changes after v0.22.1

These changes are not in a release yet. The first release that has them is v0.23.0. Each one has its own test.

- Fixed: the browser routed the detach of a target before a reply or an event that Chrome sent earlier, about half of the time. The command then returned `ErrTargetDetached`, and `Listen` missed the event. The decision is in `decisions/2026-11-05-route-the-detach-after-the-messages.md`.
- Added: `Detached` returns a channel that closes when the browser detaches the target of the context. The decision is in `decisions/2026-11-05-export-the-detach-of-a-target.md`.
- Added: the context option `WithListener` adds a func of `Listen` before the first command to the target, so that the func sees the events of the start of the tab. The decision is in `decisions/2026-11-05-listen-from-the-start-of-a-target.md`.

## Changes after v0.20.1

These changes are not in a release yet. The first release that has them is v0.21.0.

- Changed: the package `github.com/chromedp/chromedp/remote` is part of the core module. The nested module `remote` is gone, with its `go.mod` and `go.sum`. The tag `remote/v0.2.0` is the last tag of that module. The import path does not change, and the public API of the package is the same. A program that has `require github.com/chromedp/chromedp/remote` in its `go.mod` must remove that line, because Go reports an ambiguous import while the old module and the core module both have the package. `go mod tidy` removes the line. The decision is in `decisions/2026-10-11-remote-is-a-package-of-the-core-module.md`.
- Changed: `remote` has its own WebSocket client in `remote/internal/websocket`, and no longer uses `gobwas/ws`. The client follows RFC 6455. It supports fragmented messages, the control frames, close codes, a limit of 256 MiB for a message and the check that a text message is UTF-8. `Close` waits at most one second for the close frame of the server, and the dial has a connect timeout of 30 seconds and a TLS handshake timeout of 10 seconds. It does not support extensions, so it never negotiates `permessage-deflate`. The tests use a server that shares no code with the client, in `remote/internal/wstest`. The client has a fuzz test and benchmarks.
- Changed: CI and `contrib/docker-test.sh` run `remote` with the core, and only `test` keeps a `replace` directive at run time.

## Changes in v0.20.0

These commits are in the release v0.20.0. The nested module `remote` had the tag `remote/v0.2.0`, and it required `chromedp` v0.20.0. The `go.mod` of `test` requires it too.

- Changed: the module needs Go 1.25 or newer, no longer Go 1.27. The JSON types come from `github.com/chromedp/cdproto/cdp/jsonv2`, which uses the standard library on Go 1.27 and later. The types of the public API are the same on Go 1.27. The code has no feature of Go 1.26 (issue 1536). The release also uses `cdproto` v0.157.8. The decision is in `decisions/2026-10-06-support-go-1-25-and-later.md`.
- Changed: the workflows use `actions/checkout` v7 and `actions/setup-go` v7. CI tests Go 1.25, Go 1.26 and the newest stable release on Linux, and has two more jobs for the JSON layer of `cdproto` with `GOEXPERIMENT=jsonv2` and with the tag `cdproto_jsoncompat`.

## Changes in v0.19.0 and v0.19.1

These commits are in the releases v0.19.0 and v0.19.1, which come after v0.18.0. The release v0.19.1 changed the documents only. Each other commit has its own test.

- Added: `Tap` and `TapXY` send a touch tap (issue 1174).
- Added: the nightly workflow `nightly.yml` tests the channels `stable`, `beta` and `dev` of the `chromedp/headless-shell` image.
- Documented in v0.19.1: `termcast`, which streams a page to a terminal, and the examples repository, in the README and in the package documentation.
- Fixed: `Evaluate[T]` returned the zero value and no error for the expression `null` when `T` cannot be nil, for example `Evaluate[int]` with the expression `null`. It returns `ErrJSNull` now, as the documentation says. The example `ExampleEvaluate` had a case for it, and its output did not show the error.
  `CallFunctionOn[T]` follows the same rule. `Poll` never returns it, because `null` is not truthy. `JavascriptAttribute[T]` and `Value` keep the zero value and no error for a `null` attribute, and a test covers each function.
- Added: `EvalAwaitPromise`, an evaluate option that waits for a promise that the expression returns.
- Fixed: `Text` on a text node, which a search for plain text finds, failed with a JavaScript error. It returns the text of the node now, when its parent element is visible.
- Fixed: the exec allocator keeps the order of the flags, so `--flag-switches-begin` and `--flag-switches-end` can surround the switches that Chrome needs between them (issue 1483).
- Fixed: a call on a `Target` or a `Browser` with a context that never ends hung for ever after the browser died. It returns an error now (issue 1529).
- Added: the allocator option `NoInheritEnv` starts the browser with only the variables of `Env` (issue 1584).
- Fixed: `WaitNotPresent` with a `JSPath` that gives null, undefined or an empty `NodeList` never succeeded. A `JSPath` can give a `NodeList` of nodes, and a value that is not a node is an error at once (issue 1600).
- Added: `WithDetachOnCancel` leaves the tab open when the context ends (issue 1613).
- Documented: contexts that share a browser run in separate tabs and are safe in parallel, and actions on one context can race (issue 541).
- Documented: the limit for a cross-site iframe, and two ways around it: `WithTargetID` and the flags that turn off site isolation (issues 1398, 1467 and 1471).
- Documented: `SendKeys` sends `\n` as Enter with a char event, an editor such as Lexical can insert two line breaks, and a rawKeyDown event avoids it. Sending `kb.Enter` does not help, because it is the same as `\n` (issue 1401).
- Documented: the first `Run` binds the life of the browser to its context, so a timeout on that context closes the browser, and a derived context limits one action (issue 1539).
- Documented: the default flag `disable-dev-shm-usage`, why it is on, its cost, and `Flag("disable-dev-shm-usage", false)` to turn it off (issue 1627).
- Documented: the set of selector types is closed, and `ByFunc` is the extension point for a custom lookup (issue 1641).
- Added: `DragAndDrop` and `DragAndDropXY` drag an element and drop it on another element or on a point. They work for a page with mouse events and for a page with HTML5 drag and drop. `DragAndDrop` returns the error `ErrDragOutsideViewport` when the two nodes do not fit in the viewport together, and `DragAndDropXY` releases the mouse button when an error ends the drag.
- Added: `Console` turns the console API calls, the uncaught exceptions, the unhandled promise rejections and the browser log into one iterator of `ConsoleMessage` values, in order.
- Added: `ExposeFunc` makes a Go func available to the page as `window.<name>`. A call from the page returns a promise that the result or the error of the func settles. It works after a navigation and in an iframe.
- Added: `PrintToPDF` with the options `PDFLandscape`, `PDFPaper`, `PDFMargin`, `PDFMargins`, `PDFScale`, `PDFPageRanges`, `PDFPreferCSSPageSize`, `PDFPrintBackground`, `PDFHeaderTemplate`, `PDFFooterTemplate`, `PDFOutlineAndTagged` and `PDFStream`, so that a program does not build `page.PrintToPDFParams` by hand. It is new in v0.19.0, and `cdp.Call` with `page.PrintToPDF` still works.

## Changes in v0.18.0

These commits are in the release v0.18.0. Each one has its own test.

- Fixed: the data race on `Context.Target` between the cancellation watcher and `attachTarget` (issue 1638).
- Fixed: the kernel killed Chrome when the OS thread that started it ended. Chrome now starts from a goroutine that stays on its thread (issue 1566).
- Fixed: the default options passed the name `site-per-process` as a feature. It did nothing and is removed (issue 1605). The decision is in `decisions/2026-10-04-keep-site-isolation-on.md`.
- Fixed: the target logged `unhandled node event` for four DOM events, and `DOM.scrollableFlagUpdated` changed nothing. A test fails when a new event of the `dom` or `page` package is neither handled nor ignored (issue 1530).
- Fixed: the websocket did not answer ping frames, and `DialContext` panicked when the server sent frames with the handshake (pull request 1611).
- Fixed: a key with Ctrl, Alt or Meta typed its character (issue 1384).
- Added: `remote.WithDialHTTPHeader` and `remote.WithConnHTTPHeader` (pull request 1631). The commit named them `WithRemoteDialHTTPHeader` and `WithConnHTTPHeader` in the core, and the split below moved and renamed them.
- Fixed: on macOS, helper processes of a browser that was killed stayed alive and made the allocator leave its temporary user data directory. `killLeftovers` now works on macOS, with the list of processes from `ps`, as it works on Linux with `/proc`.
- Added: each test binary starts a browser once before the tests and prints one line that starts with `browser:`. The line has the product and version, the revision, the executable path and the operating system, so the log of a CI run says which browser ran the tests.
- Added: on Windows, the default browser lookup falls back to Microsoft Edge (`msedge`) when it finds no Chrome.
- Added: `WithNewWindow(bool)`. By default, each new tab opens in a new window, as before in this version. `WithNewWindow(false)` opens it as a tab in the window of the browser. Switch tabs with `target.ActivateTarget`.
- Fixed: a tab in a browser context that has no window, with `WithNewWindow(false)`, failed with `Failed to open new tab - no browser is open`. The first tab of a new browser context now opens in a new window, and a tab for an existing browser context retries in a new window (the error of issue 1601).
- Added: the exit error of a browser process that died is in the error of `Run`, `Do`, `Call` and `CallBrowser` (issue 408).
- Added: `LoadError` and `ErrPageLoad` for a page that did not load (issue 793).
- Not reproduced: `WaitReady` after a fresh navigation (issue 1593). A test covers it.
- Not reproduced: the remote allocator error `no browser is open` (issue 1601). It works with Chrome 154 in the new headless mode, and with headless-shell 131.
- Already fixed: the race in the removal of the user data directory (issue 1544). A test covers the retry, and the example test no longer leaves a directory.
- Checked: a result of 30 MB works on the pipe and on the websocket (issue 401).
- Changed: the core module uses only the standard library and `cdproto`. The websocket code, the remote allocator and the websocket mode of the exec allocator moved to the new module `github.com/chromedp/chromedp/remote`. The tests that need `pdf` or `pixelmatch` moved to the new module `github.com/chromedp/chromedp/test`. The core has the new names `Dialer`, `WithDialer`, `WithAllocatorOptions`, `Attacher`, `NewAllocatorContext` and `ErrNoDialer`. `KeepOpen` and the flags for a debugging port need `remote.WebSocket`. `docs/MIGRATION.md` lists the old and new names, and the decision is in `decisions/2026-10-04-the-core-uses-only-the-standard-library.md`. The tag `remote/v0.1.0` came later on the same day, after the `go.mod` of `remote` and `test` required the released core and lost the `replace` directive.
- Added: the pipe transport works on Windows. The allocator passes two inheritable handles to the browser and names them in the switch `--remote-debugging-io-pipes`, so a program for Windows needs no `remote.WebSocket`. The tests ran on Windows 11 with Chrome 154 and Edge 154. The decision is in `decisions/2026-10-04-the-pipe-works-on-windows.md`.
- Fixed: a canceled context gave an `exec` error on Windows when the browser program did not exist, and the exit error of a dead browser sometimes arrived too late on Windows. The middle button test skips on Windows, because autoscroll swallows `auxclick`.

## The first runs on three systems

The workflow `test.yml` runs the core, `remote` and `test` on Ubuntu, Windows and macOS with the Chrome of the runner, and the container script on Ubuntu. The first runs failed on all three systems, and the tests pass on Linux and on Windows 11 with Chrome 154 and Edge 154. The runner images list Google Chrome, version 154 on Windows and 152 on macOS. The steps of the three modules and of the container now run even when an earlier step failed, so one run shows every failure.

What the logs showed, and what changed:

- Container: `TestTargetHandlesEveryEvent` needs the `go` command, which the image does not have. It skips. `TestWithNewWindow/SharedWindow` and `/Inherited` skip when `HEADLESS_SHELL` is set, because headless-shell gives each target its own window id. The failure message now prints the window ids.
- All systems, probable cause: the runners are slow when many tests run at once. Several limits were too short: one second to close a tab, two seconds to start a browser in `TestStartsWithNonBlankTab`, five seconds in `TestRunResponse`, and one second per step in `ExampleNewContext_reuseBrowser`. On Windows that example ended the whole test run with `log.Fatal`. The limits are 5 to 30 seconds now. A failure to close a tab names the call that failed.
- Windows, probable cause: `TestExecAllocatorKillBrowser` and `TestExecAllocatorPipeStartFailure/pipe_not_open` also fit a slow machine. The browser needed more than two seconds to print its reason, so the allocator killed it and the error had no output. The wait is 10 seconds now. Both tests pass in under a second on the Windows 11 VM, also with `CI=true`.
- macOS: Ctrl+A is not select all there. `TestKeyEventModifier/ctrl+a` still checks the keydown event, and it skips the check of the selection on macOS.
- macOS: a start that the context ended gave `chrome failed to start` with the messages of the helper processes that lost their parent. It returns the error of the context now.
- Not explained: the macOS run left one empty temporary directory, `chromedp-runner...`, once. The allocator does not kill leftover processes on macOS. The directory did not leave in the second run.
- Decided: the runs on `macos-latest` pass with the longer limits, so the limits are enough. The tests ran on a real Mac only through that runner.

## Where the work stands

On 2026-10-03 `main` was ported to the tagged `cdproto` `v0.157.1`, and the
tests were fixed for current Chrome. See the commits of that day. The `Test`
workflow on GitHub is not stable. The first browser start sometimes does not
print its DevTools address, and Chrome only prints DBus errors. The tests pass
on the local Chrome.

On 2026-10-04 the typed API work was merged into `main`. The maintainer
approved these parts:

- the typed `cdproto` of `pdlgen`, with generics and iterators
- the generic action API and the iterator events of `chromedp`
- the pipe transport as the default
- the visible window options `WithVisibleWindow` and `WithKeepOpen`, and the
  variable `CHROMEDP_VISIBLEWINDOW`
- the port of the `examples` repository

`cdproto` v0.157.3 is the first release of the typed API. `chromedp` v0.17.0
used it. Later releases of this series are v0.18.0, v0.19.0, v0.19.1 and v0.20.0. The full test suite passes. The comments of the Go files and the
documents follow the `simple-english` skill, and `go test ./docs/` tests them.

## Waiting

- The maintainer must answer the open questions at the end of [`PLAN.md`](PLAN.md).
- Known work that is not done is in [`BACKLOG.md`](BACKLOG.md).
