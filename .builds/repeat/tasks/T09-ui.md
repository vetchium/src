# T09 Hub portal: Add the re-share menu and Repeat headers

## Requirements

PST-UI-019, PST-UI-020, PST-UI-021, PST-UI-010, PST-UI-012, PST-RPT-002,
PST-RPT-008, PST-RPT-013, PST-RPT-014

## Guides

`agent-guides/ui.md`, `agent-guides/ux.md`, `agent-guides/typescript.md`,
`hub-ui/AGENTS.md` if present, `agent-guides/posts.md`

## Exemplars

- `hub-ui/src/features/posts/QuoteComposer.tsx` (`QuoteButton`,
  `QuoteForm`)
- `hub-ui/src/features/posts/PostCard.tsx` (`ActionSlot`, `quoteReason`)
- `hub-ui/src/features/posts/PostOwnerMenu.tsx` (a menu that saves at once
  and says what happened)
- `hub-ui/src/features/posts/queries.ts` (`useCreateQuoteMutation` and its
  idempotency draft; cache invalidation)

## Steps

1. `hub-ui/src/api/hub.ts`: add `repeatPost(body, idempotencyKey)` for
   `/posts/repeat` and `undoRepeat(body)` for `/posts/undo-repeat`.
2. `hub-ui/src/features/posts/queries.ts`:
   - Add `useRepeatMutation`. Keep one idempotency key per original until
     a definite answer.
   - Add `useUndoRepeatMutation`.
   - On success, both invalidate the post, posts-list, timeline, and
     quotes queries.
3. `QuoteComposer.tsx`: export a `QuoteDialog` (controlled `open` and
   `onClose`), so a menu can open it. `QuoteButton` keeps its non-icon use
   on the Opening page.
4. New `hub-ui/src/features/posts/ReshareMenu.tsx` (PST-UI-019):
   - The `RetweetOutlined` icon button opens an Ant Design `Dropdown` menu
     with "Repeat", or "Undo repeat" when `post.viewer_repeated`, and
     "Quote". Quote is disabled with `posts.quote.own` on the viewer's own
     post.
   - The icon is disabled with `follows.blockedByThem` when
     `post.blocked_by_owner`.
   - Repeat and Undo repeat call the mutations and show a message:
     "Repeated" or "Repeat undone". A problem shows its text:
     `hub-post-repeat-refused`, `hub-post-not-found`,
     `hub-post-limit-reached`, `hub-post-unavailable`.
5. `PostCard.tsx`:
   - Replace the icon-only `QuoteButton` with `ReshareMenu`.
   - Above the owner row, when `post.repeated_by` is set, show "Repeated
     by @handle" linking to `/u/<handle>`, or "You repeated" when the
     handle is the viewer's (PST-UI-020).
   - Show `posts.repeatCount` as plain text beside the quote count when
     `repeat_count > 0` (PST-UI-021).
   - Embeds keep no icon.
6. In `TimelinePage.tsx`, `PostsTab.tsx`, `PostQuotesPage.tsx`, and any
   other list of `Post`s, key items by `post_id` plus
   `repeated_by?.repeated_at`. A Posts tab can hold a post and its owner's
   Repeat of it.
7. Locale keys in `hub-ui/src/i18n/locales/en.ts`, `de.ts`, and `ta.ts`:
   `posts.repeat.menu` ("Repeat or quote"), `posts.repeat.button`
   ("Repeat"), `posts.repeat.undo` ("Undo repeat"), `posts.repeat.done`
   ("Repeated"), `posts.repeat.undone` ("Repeat undone"),
   `posts.repeatedBy` ("Repeated by @{{handle}}"), `posts.repeatedByYou`
   ("You repeated"), plural `posts.repeatCount`, and one key per problem
   above that has none yet.

## Tests

T10 covers the screens. `make hub-ui-check` must stay clean.

## Checks

- `make hub-ui-check`
- `make fmt`, `git diff --check`, then `make test`

## Acceptance

- The re-share menu works on Timeline, the profile Posts tab, the post
  page, and the quotes page.
- Each click path in BRIEF.md reaches it.

## Carried over
