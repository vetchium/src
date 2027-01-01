# T11 Playwright: Cover the Article screens

## Requirements

ART-SLG-004, ART-SLG-005, ART-MD-002, ART-MD-005 to ART-MD-007, ART-UI-001 to
ART-UI-012.

## Guides

`playwright.md`, `ux.md`, `articles.md`.

## Exemplars

- `playwright/ui/hub-posts.spec.ts`, `hub-post-journeys.spec.ts`,
  `hub-timeline.spec.ts`.

## Steps

1. `playwright/ui/hub-article-editor.spec.ts`: journey "Home to the editor";
   autosave and reload; the three status texts; the leave guard; a conflict from
   a second page; Save version; restore; publish with the proposed slug; a slug
   that is taken; an image by the toolbar and by paste; unpublish and publish;
   delete; a Free user; each refusal.
2. `playwright/ui/hub-articles.spec.ts`: journeys "Timeline to the Article",
   "Profile to the Articles tab", and "Reply time to the reply link"; the page
   by handle and by alias; the redirect from the post ID; a quote of an Article
   from another region and its embed; a Repeat; an unpublished Article for a
   reader; an image that fails to load once.
3. `playwright/ui/hub-article-markdown.spec.ts`: one Article with each
   construct. No request goes to an external host, no script runs, no console
   message reports a policy violation, and the page does not scroll sideways at
   390 px.

## Checks

`make playwright-check`, then `make test`.

## Acceptance

- Each click path of the "Hub portal" table has a journey test.

## Carried over

From T10: specs for the editor and the reader screens already ran green and
wait outside the repository; T11 adds them. The Publish dialog has "Allow
replies" at the first publish only. The status says "Saving" from the first
unsaved change. An autosave test waits for the text "Saved <time>", never a
fixed time. Routes: `/articles`, `/articles/:articleId/edit`.
