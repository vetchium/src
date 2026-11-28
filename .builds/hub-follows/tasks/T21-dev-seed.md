# T21 Dev seed: Add follows, tags, and Allow replies to the fixtures

## Requirements

PST-TAG-001, PST-POS-004, PST-FOL-001, PST-TL-001

## Guides

`agent-guides/database.md` (seeds), `backend/cmd/dev-seed/AGENTS.md` if
present, `agent-guides/go.md`, `agent-guides/posts.md`

## Exemplars

- `backend/cmd/dev-seed/hub_posts.go`, `hub_posts_test.go`

## Steps

1. `backend/cmd/dev-seed/hub_posts.go`: delete policy and lock fixtures;
   give some posts 1 to 3 catalog tags and one post `allow_replies` false.
2. Add follows through `/api/hub/follows/follow` between seeded Hub users in
   at least two regions, so each seeded user's Timeline has followed
   posts. Add one block between two seeded users.
3. Update `hub_posts_test.go`.
4. Update `README.md` seeded-account notes if they describe posts.

## Tests

`backend/cmd/dev-seed/hub_posts_test.go`.

## Checks

- `cd backend && go test ./cmd/dev-seed/...`
- `make test-go`, `make test-go-static`
- `make fmt`, `git diff --check`, then `make test`

## Acceptance

- `make dev` seeds follows, tags, and a replies-off post without errors.

## Carried over

From T10: follow through `/api/hub/follows/follow` with an `Idempotency-Key`; a follow to a region that answers returns `204`. A block ends follows both ways. `relationships/state` replaces `blocks/state`.

From T16: dev config runs `fan-out-hub-posts` every 1m (`config/<region>.json` `fanOutHubPostsTimer`), so a post written after a seeded follow reaches the follower's Timeline within about a minute; a follow's backfill (the latest 20 posts) and the author's own posts appear at once. Seed all posts before the follows to see them without waiting. In the CI stack only `sgp` (and `ind1`, `deu` by config) offers Silver and `usa1` offers the free tier only, so seeded posts come from `sgp` users; a seeded reader in `usa1` follows and quotes but does not post.

From T19: `README.md` seeded-account notes still say Silver users get "an open post, a post that takes no replies, and a locked post"; rewrite that sentence for Allow replies and tags, and add the seeded follows and the Timeline feed.
