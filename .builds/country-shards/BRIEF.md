# Country shards and row locks: brief

## Summary

Implement `docs/shard-design/README.md` (the design) and the candidates Q1 to Q6
of `docs/query-locking.md` before launch, while all data is disposable. Accounts
get a permanent `country_shard` number, writes name it, messages between
accounts use it, sign-in finds the tenant by itself, and Opening search asks
every tenant. The specification is `agent-guides/country-shards.md` (rules
`CS-*`); the design gives reasons and the search rules (section 9).

## Decisions

| Question | Answer |
| --- | --- |
| Design section 14, 1: send the ideal-job text to every tenant? | Yes, with a notice next to the control. Hub Home searches only the home tenant |
| Design section 14, 2: is the weaker hiding of accounts at sign-in acceptable? | Yes, as section 6 describes |
| Q1 to Q6 are "proposals" | The developer asked to implement the document: Q1 to Q4 and Q6 are built, Q5 is measured |
| Q4: the agency's own chat request | Keeps the Org lock. Its caps stay exact |
| Who creates numbers? | An identity column in the directory, filled by `country-shards apply` from the country table |
| One key for each number, but two portals with separate root secrets | One key for each number and portal, so orgs-api still cannot read Hub secrets |
| Branch name | `country-shards` |

## Surface

| Operation | Change |
| --- | --- |
| `POST /api/hub/find-hub-account` | New, no session. `{email_address}` -> `200 {tenant_id}`; `503` when the directory is down |
| `POST /api/orgs/find-org` | New, no session. `{domain}` -> `200 {tenant_id}`; `404 org-domain-unknown`; `503` |
| `POST /api/hub/request-signup` | `resident_country` becomes `data_country` |
| `POST /api/orgs/request-signup` | Gains `data_country`; `complete-signup` loses `org_country` |
| `POST /api/hub/search-openings`, `/suggest-opening-orgs` | `region` goes; gain `scope` (`all`, `home`) and `retry_unavailable`; the response gains `unavailable_locations` |
| Coordinator `list-country-shards` | New |
| Mesh commands, events, reads | Numbers in place of tenant ids |

| Screen | Path from the signed-out or signed-in home page |
| --- | --- |
| Hub signup, sign-in, forgot password | Hub portal start page, existing links |
| Org signup, sign-in, forgot password | Orgs portal start page, existing links |
| Opening search | Hub home, existing Openings menu item; the region picker goes |

## Out of scope

The migration procedure and its tools, Hub user search over all tenants, a
change of data country, account deletion, demo videos (`video-demos/` is never
edited).

## Common rules for every task

- Read the task, `AGENTS.md`, `agent-guides/country-shards.md`, and the guides
  the task names. `facts/*.md` are surveys of `main` before this build with
  `file:line`; lines move, so search by name.
- Edit `db/migrations/00001_init.sql` and
  `db/global-migrations/00001_init.sql` in place. No new migration files.
- Each task changes the rules in `agent-guides/` that it makes false, in the
  same commit. The design's section "Rules that the build changes" lists them.
- Checks: `make fmt`, `git diff --check`, `make sqlc sql-check` after SQL,
  `make typespec-check` after contracts, `make test-go`, `make test-go-static`,
  `make test-go-lint`, the check of each portal touched, `make
  playwright-check`, and the Playwright specs of the touched area against
  `make test-environment`. The last task of each milestone runs all of
  `make test`. Send output to a file and read only failures.
- Keep checks quick: run independent checks at the same time, and only the
  packages and specs that a change can affect while you work. Before each commit
  run every check above once. Rebuild the test stack only when backend, schema,
  or portal code changed since it was built.
- A failure listed in `facts/baseline.md` is not yours. Any other failure is.
- Never weaken a test to pass. Change one only when it asserts a rule that this
  build replaces, and say which rule in Notes.
- Write no compatibility code: no old config keys, no dual formats, no data
  migration. Remove what a change makes unused, in the same commit.
- No AI attribution in commits. Do not touch `video-demos/`.
- Do not stop to ask. Choose by the guides, record the choice in Notes, and use
  `BLOCKED` only when no guide or document settles a product rule.
