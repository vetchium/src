# T12 Dev seed and documents: Add Articles

## Requirements

The build as a whole.

## Guides

`feature-build.md` (final task), `review.md`, `writing.md`, `database.md`
(seeds).

## Exemplars

- `backend/cmd/dev-seed/hub_posts.go` and its test.

## Steps

1. `make dev-seed-posts` also gives the first seeded Silver user of each region
   one published Article with each Markdown construct and two images, one
   unpublished Article, and one draft. A user of another region replies to and
   quotes the published one. A rerun changes nothing.
2. `README.md`: the seeded Articles.
3. `docs/todo.md`, under "Hub": co-authors with comments and approval;
   Articles as books that other users can get without DRM; Article search;
   notifications; Org Articles; a storage quota for images of one user (200
   Articles with 25 images of 8 MiB allow 40 GB); Article takedown. Write what
   must be decided first for each.
4. `docs/query-locking.md` lists the query locks: add the new queries.
5. `make test`.

## Checks

`make test`.

## Acceptance

- `make test` passes, or only `video-demos-check-ready` fails.

## Carried over
