# T09 Load: Add the timeline, openings, pipeline, and mixed scenarios

## Requirements

PRF-LOAD-003, PRF-LOAD-004, PRF-LOAD-006 to PRF-LOAD-010

## Guides

`agent-guides/profiling.md`, `typescript.md`, `posts.md`, `openings.md`,
`hiring-pipeline.md`, `writing.md`.

## Exemplars

- `deploy/profiling/k6/lib/` and `deploy/profiling/k6/scenarios/seed-content.ts` (T08).
- Read operations: `typespec/hub/` (Timeline feed, Openings list and view),
  `typespec/orgs/` (applications, candidacies, interviews, offers).

## Steps

1. Put each workload's request mix in `lib/workloads.ts` as functions
   (`timelineIteration`, `openingsIteration`, `pipelineIteration`), so the
   single scenarios and `mixed` share them.
2. `scenarios/timeline.ts` per PRF-LOAD-006, `scenarios/openings.ts` per
   PRF-LOAD-007, `scenarios/pipeline.ts` per PRF-LOAD-008: one
   `ramping-arrival-rate` scenario each, ramping to `RATE` over the first 20%
   of `DURATION` and holding. Defaults: `RATE` 50, `DURATION` `10m`.
   `preAllocatedVUs` and `maxVUs` scale with `RATE`.
3. `scenarios/mixed.ts` per PRF-LOAD-009: three scenarios with 60%, 30%, and
   10% of `RATE`.
4. Thresholds per PRF-LOAD-010 in a shared `lib/options.ts`, with
   `abortOnFail: false`.
5. A pipeline iteration that finds no candidacy in a movable stage reads
   another page instead of failing; record this as a tagged counter
   `pipeline_empty`.

## Tests

- `make profiling-k6-check` passes.
- Local check (not committed): against the seeded dev stack, run each scenario
  with `RATE=5 DURATION=1m`; failure rate below 1%. Record the results in the
  Notes.

## Checks

`make profiling-k6-check`, `make fmt`, `git diff --check`.

## Acceptance

- Each scenario runs at a fixed arrival rate and reports per-operation
  latency to VictoriaMetrics and the HTML report.

## Carried over
