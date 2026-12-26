# T42 Docs: Finish the country shards build

## Requirements

All.

## Guides

`country-shards.md`, `writing.md`, `review.md`, `verification.md`, `feature-build.md`

## Exemplars

`git log` of this branch.

## Steps

1. `docs/query-locking.md`: count the inventory again at the new commit; state what is built, measured, and still open.
2. `docs/shard-design/README.md`: status "built", corrected counts and names, sections 13 to 15 as they are now. Keep the migration notes of section 10.
3. `docs/todo.md`: remove what is built under "Data country", keep the rest, add what this build left out.
4. `README.md` and the deployment runbooks: country table, `country-shards apply` and `check`, new config keys, seeded accounts.
5. `deploy/production/README.md`: standby databases and backups stay in the tenant's country (design rule 8). `docs/todo.md`: account deletion must also remove the `account_country_shards` entry in every tenant. Search audit payloads for `home_tenant_id`.
6. Search the branch for leftovers: `TEMPORARY`, unused queries, components, locale keys, config keys, `home_tenant`, and stale guide rules. Read `git diff main --stat` for files that no task needed and restore them.
7. Run all of `make test`.

## Tests

- `make test`.

## Checks

BRIEF "Common rules", and all of `make test`.

## Acceptance

- `git grep "TEMPORARY("` finds nothing.
- `make test` passes.

## Carried over

From T09: `ui/hub-follows.spec.ts` "a refused follow starts the next follow
with a new Idempotency-Key" failed once in a full run and passed alone: two
clicks on the Follow button can collapse into one request. Add it to the
flaky specs in `docs/todo.md`, or fix the spec.
