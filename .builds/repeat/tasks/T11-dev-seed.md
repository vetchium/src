# T11 Dev seed: Add Repeats to the fixtures

## Requirements

PST-RPT-001, PST-RPT-002, PST-RPT-005

## Guides

`agent-guides/database.md` (seeds), `agent-guides/go.md`,
`backend/cmd/dev-seed` comments

## Exemplars

- `backend/cmd/dev-seed/hub_posts.go` (quotes created through the portal
  API)

## Steps

1. `backend/cmd/dev-seed/hub_posts.go`: through `/api/hub/posts/repeat`,
   add:
   - a same-region Repeat;
   - a cross-region Repeat;
   - a user's Repeat of their own post;
   - a Repeat of a quote post;
   - a Repeat undone with `/api/hub/posts/undo-repeat`.

   Choose repeaters with followers in the existing fixtures, so seeded
   Timelines show "Repeated by".
2. Keep the seed idempotent, as the file's other fixtures are.

## Tests

`make dev-seed` or the repository's seed run command, if it exists,
against `make test-environment`.

## Checks

- `make test-go`, `make test-go-static`
- `make fmt`, `git diff --check`, then `make test`

## Acceptance

- A seeded follower's Timeline shows at least one "Repeated by" item.

## Carried over
