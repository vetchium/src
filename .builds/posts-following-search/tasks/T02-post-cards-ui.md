# T02 Hub UI: Open posts in a new tab and preview 10 replies on cards

## Requirements

PST-UI-031, PST-UI-032, PST-UI-023 (changed), PST-UI-021 (changed),
PST-THR-012 (changed), PST-THR-002, PST-QTE-012, PST-UI-028, PST-UI-017.

## Guides

`agent-guides/posts.md`, `ui.md`, `ux.md`, `typescript.md`, `playwright.md`,
`verification.md`, `writing.md`. Read `hub-ui/AGENTS.md` and
`playwright/AGENTS.md` if present.

## Exemplars

- `hub-ui/src/features/posts/PostCard.tsx` (time link, `postPath`, `link`
  prop), `PostEmbed.tsx` (`EmbeddedPostBody`, "Open original post" link,
  click anywhere), `LatestReplies.tsx` ("View all replies",
  `useLatestRepliesQuery`), `ReplyThread.tsx` (`ReplyItem` author name),
  `queries.ts` (`useLatestRepliesQuery`: `limit: 2, sub_reply_limit: 1`).
- Locale files `hub-ui/src/i18n/locales/en.ts`, `de.ts`, `ta.ts`
  (`posts.thread.viewAll`, `posts.embed.openOriginal`).
- Ant Design icons: read `node_modules/@ant-design/icons` for an
  open-in-new-tab icon (`ExportOutlined`).
- Playwright: `playwright/ui/hub-post-journeys.spec.ts` lines ~162 and ~198
  click a post's time; line ~277 comments on it. Also grep `playwright/ui`
  for `View all replies`, `Open original post`, and time-link clicks.

## Steps

1. Add a small shared component in `hub-ui/src/features/posts/` (for example
   `OpenPostInNewTab.tsx`): an `<a>` with `href` the post path,
   `target="_blank"`, `rel="noopener noreferrer"`, `ExportOutlined`, secondary
   color, `aria-label` and Ant Design `Tooltip` from the locale key
   `posts.openInNewTab` ("Open the post in a new tab").
2. `PostCard`: render the time as plain `<time>` always. When `link` is true,
   render the icon beside the time. The post page passes `link={false}`, so
   it shows no icon. A repeat entry's icon uses `postPath(post)` (the
   original).
3. `EmbeddedPostBody`: render the time as plain text and add the icon beside
   it unless `preview`. Remove the "Open original post" link from
   `PostEmbed`. Keep the click-anywhere navigation (same tab) and keep
   clicks on links and the icon from triggering it.
4. `ReplyItem` in `ReplyThread.tsx`: render the author name with
   `fontSize: token.fontSizeSM` (still `strong`), on cards and on the post
   page. Keep the reply time link (PST-UI-029).
5. `useLatestRepliesQuery`: `limit: 10, sub_reply_limit: 2`, keep
   `newest_first: true`; update its doc comment. `LatestReplies`: replace
   "View all replies" with a link "Load more replies" plus `ExportOutlined`
   that opens the post page in a new tab (`target="_blank"`,
   `rel="noopener noreferrer"`), shown under the same condition as today.
   Update the component doc comment.
6. Locale keys in `en.ts`, `de.ts`, `ta.ts`: add `posts.openInNewTab` and
   `posts.thread.loadMoreReplies`; remove `posts.thread.viewAll` and
   `posts.embed.openOriginal` when nothing uses them. Write German and Tamil
   text, not English copies.
7. Check that the post page lists replies, sub-replies ("Show N more
   replies", then Load more), and quotes one page of 20 at a time with Load
   more, and that no list follows `next_pagination_key` in a loop
   (`ui.md`). Fix any list that does.
8. Run the screen on the dev stack and check screenshots per `ux.md`
   "Check before done" (light, dark, 390px, German).

## Tests

Update `playwright/ui/hub-post-journeys.spec.ts` and any other spec that
clicks a post's time, "View all replies", or "Open original post". Add tests
(put them in `playwright/ui/hub-post-thread.spec.ts`,
`hub-timeline.spec.ts`, or `hub-post-quotes.spec.ts` by subject):

- A Timeline card's time is not a link; its icon link has `target="_blank"`,
  `rel` containing `noopener`, and the post page `href`; clicking it opens a
  popup at the post page (`context.waitForEvent("page")`).
- A repeat entry's icon opens the original's post page.
- A quoted post shows no "Open original post"; its icon opens the original in
  a new tab; a click on the quoted post body still opens the original in the
  same tab.
- The post page's own post has no icon; the quote dialog preview has no icon.
- Reply and sub-reply author names have a smaller computed `font-size` than
  the post author's name, on a card and on the post page.
- Card preview: a post with 12 top-level replies (one holding 3 sub-replies)
  shows 10 replies and the 2 newest sub-replies, newest first, and "Load more
  replies"; its link opens the post page in a new tab. A post whose replies
  all fit shows no "Load more replies".
- Post page pagination: a post with 21 top-level replies shows 20, then Load
  more shows the 21st; a reply with 24 sub-replies shows 3, "Show 21 more
  replies" shows 20 more, then Load more shows the rest; a post with 21
  quotes shows 20 in the Quotes tab, then Load more shows the 21st.
- The journey test from Home reaches a post page through the Timeline icon.

Create data through the API helpers the existing specs use; respect the 100
posts and 500 replies per 24 hours limits by spreading writes over several
test users.

## Checks

`make hub-ui-check`, `make playwright-check`, the changed UI specs against
`make test-environment`, `make fmt`, `git diff --check`.

## Acceptance

- Every PST-UI-031 and PST-UI-032 rule holds on Timeline, profile Posts,
  quotes list, and post page.
- Cards preview 10 replies with 2 newest sub-replies and open the post page
  in a new tab for more.
- No literal text in TSX; all three locales updated.

## Carried over
