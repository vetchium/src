# T07 Playwright: Cover the Articles API

## Requirements

Every ART requirement that an API response shows.

## Guides

`playwright.md`, `typescript.md`, `articles.md`.

## Exemplars

- `playwright/api/hub-posts.spec.ts`, `playwright/lib/hub-posts.ts`.
- `playwright/api/media-origin.spec.ts`.
- The picture upload specs (search `picture/upload`).

## Steps

1. `playwright/lib/hub-articles.ts`: a typed client with a raw method for
   malformed input, and a helper that creates and publishes an Article.
2. `playwright/api/hub-articles.spec.ts`: every operation with every non-`5xx`
   response of its contract. Journeys: draft to publish to unpublish to publish;
   a Save version of a published Article seen by a reader in another region;
   autosaved text that no reader sees; slug change and the old slug; a slug in
   Tamil; version 11 drops version 1; the limit of Articles through
   `lib/admin-db.ts` setup; replies, a quote, and a Repeat from another region; an
   Article in a follower's Timeline; a downgraded author; another user's draft.
3. `playwright/api/hub-article-images.spec.ts`: upload, read through the signed
   URL in the author's region and from another, each refusal, and an image that
   leaves the text. Move `unreferenced_at` back with a database helper to test
   the job.
4. `media-origin.spec.ts`: the new bucket path.
5. `playwright/degraded/country-copy.spec.ts` must pass without a change.

## Checks

`make playwright-check`, then `make test`.

## Acceptance

- The contract coverage report has no gap for an Articles operation.

## Carried over
From T04: `unpublish` answers `hub-article-not-found` for a draft and for an
Article that is already unpublished. `publish` of a published Article ignores
`allow_replies` (`posts/set-replies` changes it). `count-mine` takes no body
and declares only `200` and `hub-authentication-required`. `hub-post-limit-reached`
of `publish` and `hub-article-limit-reached` of `create` have no test yet.
From T05: a card carries signed URLs only for the author's images that its
excerpt names. `articles/get` answers `hub-post-not-found` for every slug that
is not a published Article, and `hub-post-unavailable` when the author's region
does not answer. A `posts/list` key does not page a list with another `kind`
(`invalid-pagination-key`).
