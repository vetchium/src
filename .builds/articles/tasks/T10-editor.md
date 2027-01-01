# T10 Hub portal: Write and publish Articles

## Requirements

ART-GEN-003, ART-LIM-001, ART-SLG-003, ART-VER-001 to ART-VER-005, ART-IMG-001,
ART-IMG-005, ART-UI-002 to ART-UI-011.

## Guides

`ui.md`, `ux.md`, `articles.md`.

## Exemplars

- The Opening editor in `orgs-ui` (side panel, `SidePanel`, state `Tag`).
- `portal-ui/src/unsaved-changes.ts`, `portal-ui/src/idempotency.ts`.
- `hub-ui/src/features/posts/OwnerComposer.tsx` (the upgrade prompt).
- The picture upload form in `hub-ui/src/features/profile/`.

## Steps

1. `features/articles/autosave.ts`: a state machine with no React that takes
   edits and answers, and decides when to send (ART-UI-003, ART-UI-004).
   Save version and Publish first wait for a pending autosave.
2. `features/articles/queries.ts`; `pages/ArticlesPage.tsx`;
   `pages/ArticleEditorPage.tsx`; parts in `features/articles/`: toolbar, image
   upload, publish dialog, slug dialog, versions drawer, conflict dialog, and
   side panel.
3. Insert text with a helper that keeps the browser's undo history and the
   selection.
4. Delay the preview render, so typing in a text of 200,000 characters stays
   responsive.
5. Sidebar "Articles" in the group "Posts", after "Timeline". Routes `/articles`
   and `/articles/:articleId/edit`.
6. Strings in `de.ts`, `en.ts`, and `ta.ts`.

## Tests

Node tests for the state machine (a burst of edits, an edit during a request, a
network error then Retry, a conflict, a Save version with a pending edit) and
for the text helpers.

## Checks

`make hub-ui-check`, `make fmt`. On the dev stack, write, publish, edit, restore,
unpublish, and delete an Article at 390 px and at 1280 px, in both themes.

## Acceptance

- New article is two clicks from Home.
- A reload never loses more than the last 3 seconds of a pause or 30 seconds of
  typing.

## Carried over
From T01: `suggestSlug` returns "" for a title with no letter or digit; the
Publish dialog must then let the author type a slug.

From M2: `count-mine` takes no body. `save-version` replays a refusal too when
the same `Idempotency-Key` comes again, if `handlerauth.RunIdempotent` stores
it: read that function, and use a new key after every refusal. `unpublish` of
an Article that is not published answers `hub-article-not-found`.
`upload-image` checks the image before the plan. Test the lost autosave answer
of ART-UI-004 in the state machine.

From T09: `hubAPI` has every Article operation. Add the sidebar item with key
`/articles` to `navigationPaths` too: `AppShell` already returns `/articles` for
an own Article page. The owner menu and the unpublish of the Article page go to
`articleEditPath`. The empty "Articles" tab of the own profile can link to
`/articles`. `refreshArticleReaders` (`features/articles/queries.ts`) is the
call after any write that readers see.
