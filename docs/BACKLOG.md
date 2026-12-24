# Backlog

This document lists work that is known and not done. A decision is not a
backlog item. It goes in [`decisions/`](decisions/README.md). A question for
the maintainer goes at the end of [`PLAN.md`](PLAN.md). When an item here is
done, delete it. Record in `decisions/` anything that you decided on the way.

## Tooling

### Add a linter configuration

The repository has no `.golangci.yml` and CI runs no linter. Add a
configuration and a CI step, then describe both in the Linting section of
[`../AGENTS.md`](../AGENTS.md). Ask the maintainer which linters to use.

### Run the tests under a race detector in CI

`chromedp_test.go` says that 50 contexts are enough for `go test -race` to find
problems. The workflow runs `go test -v ./...` with no `-race`. Ask the
maintainer whether CI must add it.

## Release

### Keep the replace directive out of the release

The `go.mod` of `test` requires the released core and holds no `replace`
directive. A change to the core that `test` needs must be tagged first, and then
the file must require that tag. Nothing in the repository fails a release when a
directive stays. A Dependabot configuration, if the repository gets one, must
list the directories `/` and `/test`.

## API

### Return the exit error of a dead browser from Cancel

`Run`, `Do`, `Call` and `CallBrowser` return the exit error of a browser that
died on its own. `Cancel` still returns only the errors of its own work. Make
`Cancel` return the exit error too. The error is known only after the process
is reaped, so the code must wait for it with a bound.

### Show the exit status of a browser that closed the pipe with no output

On macOS CI for the tag v0.24.7, `ExampleTitle` failed with `chrome failed to
start:` and no output. The error does not say how the process ended. Add the
exit status or the signal from `cmd.Wait` to the error of `connectPipe`.

### Keep the URL of a frame after a navigation in the same document

The target ignores `Page.navigatedWithinDocument`, so `Frame.URL` keeps the
address of the last full navigation. No code of the package reads it. Update
it from the event if a program needs it.

### Find why a poll that navigates times out under load

`TestPoll/NotSurviveNavigation` fails with `waiting for function failed: timeout`
after 30 seconds when the full suite runs with Chromium 159 on Arch Linux. It
passes alone, and it passes on GitHub. It fails with `cdproto` v0.161.4 and with
v0.162.7. The cause is not known.

## Documentation

### Move the long examples out of the package

Move the long examples of `example_test.go` into the `examples` repository or
into tests. Remove code and files that nothing uses. `ExampleFullScreenshot`
also uses a live website, `https://google.com`, and `go test` runs it.

### Stop the tests from writing files in the root

The tests and the examples write `background.pdf`, `page.pdf`,
`fullScreenshot.jpeg` and `iphone7-ua.png` in the repository root. Git does not
track them, and `.gitignore` lists them. Make each test write its file in a
temporary directory.
