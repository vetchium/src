# T10 Docs: Finish the profiling environment build

## Requirements

All PRF requirements (documentation and final checks).

## Guides

`agent-guides/profiling.md`, `writing.md`, `review.md`, `verification.md`.

## Exemplars

- `deploy/staging/README.md` (runbook shape), root `README.md` sections on
  staging and observability, `docs/todo.md`.

## Steps

1. Add `deploy/profiling/README.md`, the runbook: host prerequisites (Docker
   and Compose for the SSH user, key-based SSH, ports between hosts), making
   the ghcr.io packages public, `make publish` then `make profiling`,
   `make profiling-seed`, `make profiling-load` with each scenario and its
   variables, reading the dashboards and the HTML reports, how to turn a
   sustained rate into a user count, `make profiling-clean`, and what differs
   from production (plain HTTP, SMTP sink, tuned PostgreSQL, no limits,
   special-use domains, seeded accounts).
2. Root `README.md`: a short Profiling section pointing to the runbook and
   listing the make targets.
3. `docs/todo.md`: add deferred items: dataset snapshots, TLS in profiling,
   `pprof` endpoints on the metrics listener, and verification on real hosts if
   not yet done.
4. Check `agent-guides/profiling.md` against what was built; fix any drift in
   the guide or the code.
5. Run `make test`.

## Tests

`make test`.

## Checks

`make test`, `git diff --check`.

## Acceptance

- A developer can follow the runbook alone.
- `make test` passes.
- `.builds/profiling-environment/` is removed by the commit script.

## Carried over
