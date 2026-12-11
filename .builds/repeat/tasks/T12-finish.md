# T12 Build: Finish the Repeat build

## Requirements

All PST-RPT and PST-UI-019 to PST-UI-021 requirements.

## Guides

`agent-guides/review.md`, `agent-guides/verification.md`,
`agent-guides/feature-build.md`

## Exemplars

- The commit "Builds: Finish the agency chat requests build" (`c0d8b15`)

## Steps

1. `README.md`: document any developer-facing change (new seeded data). If
   nothing changed, leave it.
2. `docs/todo.md`:
   - In the "Timeline posts, not built" item, change "replies and reposts
     without words in the Timeline" to "replies in the Timeline".
   - Add the deferred Repeat items: a list of who repeated a post, Repeat
     notifications, Repeats of Openings, and view-based "seen".
3. Run `make test`.
4. Run `bash dev/feature-build-commit.sh`. After the last task it removes
   `.builds/repeat/`.

## Tests

`make test`.

## Checks

- `make fmt`, `git diff --check`, then `make test`

## Acceptance

- `make test` passes and `.builds/repeat/` is gone.

## Carried over
