# T09 Hub portal: Show Articles in the Timeline, on profiles, and on a page

## Requirements

ART-SLG-004, ART-SLG-005, ART-RD-006, ART-QTE-001, ART-IMG-007, ART-UI-001,
ART-UI-012, and the rows of "Hub portal" except `/articles`.

## Guides

`ui.md`, `ux.md`, `articles.md`, `posts.md`.

## Exemplars

- `hub-ui/src/features/posts/PostCard.tsx`, `PostEmbed.tsx`, `PostsTab.tsx`,
  `PostOwnerMenu.tsx`, `queries.ts`; `hub-ui/src/pages/PostPage.tsx`,
  `ProfileViewPage.tsx`; routes in `hub-ui/src/app/App.tsx`.

## Steps

1. `features/articles/ArticleCardBody.tsx`: tag, title link, excerpt through a
   lazy `ArticleMarkdown`, "Read more", and reading time. `PostCard` and
   `EmbeddedPostBody` show it for kind `article`. The quote dialog's preview
   uses it too.
2. `pages/ArticlePage.tsx` and both routes. Move the tabs for replies and quotes
   out of `PostPage` into a shared component, so both pages use one.
3. `PostPage` redirects an Article to its slug, and keeps the reply ID and
   `?tab=`.
4. The "Articles" tab of a profile, with Load more, the muted notice, and an
   empty state.
5. `PostOwnerMenu` for an Article: Edit (opens the editor), Turn on or off
   replies, and Unpublish. No Remove.
6. Error texts for the new problem types in `APIErrorAlert`.
7. The sidebar selects "Articles" on the author's own Article page.

## Tests

Node tests for path helpers. Browser tests are in T11.

## Checks

`make hub-ui-check`, `make fmt`. On the dev stack, check each screen at 390 px
and at 1280 px, in both themes.

## Acceptance

- Each click path in the "Hub portal" table works for a Free and a Silver user.

## Carried over
From T01: `Post.body` is optional and `Post.article` carries the card.
`PostCard`, `PostEmbed`, and `PostPage`'s editor render nothing for kind
`article` yet. `ArticleImage` and `ArticleCard` are in
`typespec/hub/posts/article_card`.

From M2: `articles/get` answers `hub-post-not-found` or
`hub-post-unavailable`. A `posts/list` pagination key is bound to its `kind`.

From T08: `ArticleMarkdown` (lazy) takes `source`, `images`, `idPrefix`,
`onImageError`. Verify in the built portal (nginx CSP) that KaTeX fonts and the
Mermaid `data:` image load; T08 had no screen that renders them. A diagram whose
source names `url(`, `<img`, `img:`, `@import`, or a CSS or HTML escape shows
its source (`mermaidMayRender`).
