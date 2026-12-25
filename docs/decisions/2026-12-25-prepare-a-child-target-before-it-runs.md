# Prepare a child target before it runs with WithChildTargets

Status: Decided.

The maintainer decided on 2026-12-25 to add the context option
`WithChildTargets`. The proposal is in the discussion
https://github.com/chromedp/chromedp/discussions/1654.

## Context

Chrome runs an iframe from another site, and a worker, as a separate target. A
setting of the tab, such as the User-Agent, does not reach that target. A
program must send the setting to the child before the first script of the child
runs. `WithTargetID` attaches after the child started, so it is too late.

Chrome can pause each new child. `Target.setAutoAttach` with
`waitForDebuggerOnStart` does it, and `Runtime.runIfWaitingForDebugger` on the
new session releases the child. But chromedp dropped the messages of that
session, so a program had no way to use it.

## Decision

1. `WithChildTargets(fn)` makes Chrome pause each new child of the tab.
   chromedp calls fn with the `Target` of the child, and releases the child when
   fn returns. Without the option, chromedp sends the same commands as before.
2. fn is a func and not an iterator. chromedp must know when the program is
   done, and with an iterator a program can forget to release a child. A child
   that stays paused can block the page.
3. chromedp releases the child also when fn returns an error, and logs the
   error. An error in one child does not stop the page.
4. Each call has its own goroutine, because fn waits for replies.
5. chromedp pauses the children of each child in the same way.
6. The routing loop of the browser adds a child to its map before it reads the
   next message, and ends the child after the last one. When a session ends,
   its children end too.
7. With `WithDetachOnCancel`, the tab stays open after the program leaves it. So
   chromedp releases every child before it detaches from the tab. It first stops
   the pause and waits for the reply, because a new child can be on its way.
8. A child target enables no domain and follows no document. So the actions that
   use a selector do not work on it, and `WithTargetID` stays the way to run them.
9. A child context does not inherit the option, as for `WithListener`.

## What Chrome does

These facts come from tests with Chromium 159 and headless-shell 160:

- A paused iframe answers the commands that change a setting, enable a domain or
  add a script for new documents. It answers `Runtime.evaluate` only after the
  release. A paused worker answers `Runtime.evaluate` too.
- The URL in the `target.Info` of a paused iframe is empty.
- The request for the document of the iframe has the settings of the parent.
- An iframe that moves to a third site keeps its target and its settings.
- A worker accepts `Emulation.setUserAgentOverride` and ignores it. It keeps the
  User-Agent of the page or the iframe that started it.
- When a session ends, Chrome does not release the child that the session paused if
  another client is attached to the tab. A paused worker then never starts.
- Chrome attaches to the new children of a session before it answers
  `Target.setAutoAttach` on that session.
- A popup is not a child.
- headless-shell runs a cross-site iframe in the process of the tab, so only
  workers are children there. The tests of the iframe skip there.

## What was not done

- `FromNode` still does not reach a cross-site iframe, and the events of the
  iframe still do not arrive in the context of the tab.
- The first context of a remote browser ends its connection when the program
  cancels it, with no release of the children. A child stays paused only if fn
  still holds it and another client is attached to the same tab.
- chromedp sets no time limit for fn. The context of the program limits it.
