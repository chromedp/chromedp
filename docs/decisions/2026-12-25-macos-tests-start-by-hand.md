# The macOS tests start by hand

Status: Amends 2019-04-30-test-under-headless-shell.md and 2026-10-06-support-go-1-25-and-later.md. Amended by 2026-12-26-the-macos-tests-run-on-an-intel-runner.md.

The maintainer decided on 2026-12-25 that macOS cannot fail the regular CI. The
macOS job is now in a workflow of its own, and a person starts it.

## Why

GitHub does not have enough macOS runners. A job that gets no runner fails
before it starts, and then the whole run fails. Such a failure says nothing
about the code.

The setting `continue-on-error` is not enough. In another project, GitHub still
failed the run when the macOS job got no runner.

## What was done

1. The `Test` workflow in `.github/workflows/test.yml` has no macOS job.
2. The workflow `.github/workflows/macos.yml` runs the same tests with Chrome on
   macOS. It starts only by hand, from the Actions page.
3. The `Test` workflow has a new job on Linux. It runs `go build` and `go vet`
   for macOS on `arm64` and `amd64`, so code that does not compile there still
   fails the run.

## Consequences

- A green run of the `Test` workflow does not say that the tests pass on macOS.
  The job on Linux compiles the code and does not run it. It cannot find a
  browser that hangs or a race. The macOS tests found both before, see
  `docs/PROGRESS.md` under v0.24.5 and v0.24.8.
- Before the maintainer tags the core, the tests must pass on macOS. Run them on
  a Mac or in a macOS VM, or start `macos.yml`.
- A change to the code for macOS, such as `allocate_darwin.go`, needs the same
  test.
