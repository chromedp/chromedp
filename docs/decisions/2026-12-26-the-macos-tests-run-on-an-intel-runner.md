# The macOS tests run on an Intel runner

Status: Amends 2026-12-25-macos-tests-start-by-hand.md.

The maintainer decided on 2026-12-26 that the workflow
`.github/workflows/macos.yml` uses the runner `macos-15-intel`. It used
`macos-latest`, which is a machine with Apple silicon (`arm64`).

## Why

GitHub is always short of `arm64` runners for macOS. A job that gets no runner
fails before it starts, also when a person starts it by hand.

## Consequences

- No CI job runs the tests on Apple silicon. The macOS VM of the project has an
  Intel processor too.
- The job `macos-vet` in `test.yml` still runs `go build` and `go vet` for
  `arm64` on Linux. It finds code that does not compile. It does not find a
  failure that occurs only on Apple silicon.
- To test on Apple silicon, run the tests on a Mac that has it.
- The workflow still starts only by hand. Do not add a macOS job to `test.yml`.
