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

From T11: facts for the review and the pull request.

- The Publish dialog offers "Allow replies" at the first publish only: a
  republish keeps the post's setting, which `get-mine` does not return.
- `has_unsaved_changes` stays true after Discard changes or a Restore of the
  newest text, so the editor compares the texts itself.
- A timeline excerpt can end with a footnote mark, such as `[^1]`, whose note
  the server cut off.
- New libraries: remark-gfm 4.0.1, remark-math 6.0.0, rehype-katex 7.0.1,
  katex 0.18.11, rehype-highlight 7.0.2, mermaid 12.4.1, all MIT.
- `api/hub-user-search.spec.ts` can fail when two handles share 10 characters;
  it predates this branch.
