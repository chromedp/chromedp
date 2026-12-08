# Limit the wait for the first answer of the browser

Status: Decided on 2026-12-09.

This decision adds the option `StartTimeout` and the error `ErrStartTimeout`.
The maintainer asked on 2026-12-09 for a default limit on the start of the
browser in the pipe mode, and released the names and the default in v0.24.8.

## Context

In the pipe mode, `ExecAllocator.Allocate` starts the browser and sends
`Browser.getVersion` on the pipe. Then `connectPipe` in `allocate_pipe.go`
waits for the answer or for the end of the pipe. Before this change, it had no
other limit. Only the context of the caller stopped the wait.

On macOS CI for the tag v0.24.7, run 48174081164, Chrome started, kept the pipe
open and sent no answer. `ExampleEvents_consoleLog` uses a context with no
deadline, so `Allocate` waited until the test timeout of 10 minutes. The dump
showed the main goroutine in that wait. The third attempt of the run passed.

The websocket mode already had a limit. `connectWebSocket` waits for the line
`DevTools listening on` for `WSURLReadTimeout`, 20 seconds by default. When the
time ends, it returns an error with the output of Chrome. It does not kill the
process, and the error wraps no error value.

## The decision

1. In the pipe mode, the allocator waits for the first answer for
   `StartTimeout`. The default is 30 seconds. A normal start takes a few
   seconds, also on a slow CI runner.
2. When the time ends, the allocator kills the process and waits until it
   exits and its output is complete. Then `Allocate` returns an error that
   wraps `ErrStartTimeout` and holds the output of the browser.
3. When the context ends first, `Allocate` returns the error of the context,
   as before. If the context ends at the same time as the limit, the error of
   the context wins.
4. A value of zero or less turns the limit off. Then only the context limits
   the wait, as before this change.
5. The option has its own name and does not reuse `WSURLReadTimeout`. The two
   limits wait for different things, and a program can need different values.

## The tests

`TestExecAllocatorPipeStartFailure` in `pipe_test.go` has two new subtests. Both
use a fake browser, a shell script that runs `exec sleep 60`. It keeps the pipe
open and never answers. They skip on Windows, because there the kill of a batch
file does not stop the program that it runs.

1. `program that never answers` sets `StartTimeout` to 500 milliseconds. It
   checks that `Do` returns an error that wraps `ErrStartTimeout`, that the
   error holds the output of the script, and that `Do` returns long before the
   script ends.
2. `context ends before the limit` sets `StartTimeout` to one minute and gives
   `Do` a context of 500 milliseconds. It checks that the error wraps
   `context.DeadlineExceeded` and not `ErrStartTimeout`.

## What is not decided

- Whether the websocket mode must kill the process when `WSURLReadTimeout`
  ends, and wrap `ErrStartTimeout` in its error.
- Whether one option must set both limits.
