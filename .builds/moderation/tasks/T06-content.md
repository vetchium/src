# T06 Admin API: Hide, restore, and delete posts, replies, and Articles

## Requirements

MOD-GEN-003 to MOD-GEN-005, MOD-CAS-002, MOD-DEC-001 to MOD-DEC-004,
MOD-PST-001 to MOD-PST-008.

## Guides

`go.md`, `backend.md`, `database.md`, `country-shards.md`, `federation.md`,
`posts.md`, `articles.md`, `moderation.md`.

## Exemplars

- `RemoveHubPost` in `hub_posts.sql`, `RemoveHubReplyText` in `hub_replies.sql`,
  `DeleteHubArticle` in `hub_articles.sql`, and their handlers.
- `backend/internal/hubreplies/events.go`: `applyRemoved` and its count rule.

## Steps

1. `backend/internal/moderation/decide.go`: lock the case, check version, state,
   and permission, apply the effect of the target type, end the open reports,
   insert the decision, the notice when `notify` is set, and the audit event.
   T07, T09, and T10 add their effects to it.
2. `backend/handlers/admin/moderation/decisions.go`: the operations
   `dismiss-moderation-reports`, `hide-content`, `restore-content`,
   `delete-content`.
3. The effects for a post, a quote, a reply, and an Article. Lock an Article's
   row first (ART-VER-006).
4. `hub-reply-moderated`: register it in `backend/internal/hubreplies/events.go`
   with the shared watermark. Extend `ShapeReply`, `SetHubPostReplyState`, and
   the four reply list queries with `hidden_by_moderation`.
5. The author's reads (MOD-PST-006) and writes (MOD-PST-007). The viewer DID is
   already in each mesh read.
6. Add `hidden` to the retirement step of `purge-hub-posts` and its reply
   counterpart.
7. Update `posts.md` and `articles.md` where a rule names the states.

## Tests

Integration tests: each transition for each type, a stale version, two
administrators at once, a reply in another tenant hidden and restored with the
counts, an edit event delayed past a hide, a hide of an owner-hidden reply, an
Article that was unpublished, delete of visible content, the author's remove of
hidden content, the label for the author only, the cleanup after delete.

## Checks

`make sqlc`, `make sql-check`, `make test-go`, `make test-go-static`,
`make test-go-lint`, `make fmt`.

## Acceptance

- No reader but the author gets a hidden word from any Hub, mesh, or Timeline
  read.

## Carried over

From T01: `moderation` (`common.ModerationLabel`) is on `posts.Post`, `Reply`,
`AuthorReply`, `articles.MyArticle`, and `MyArticleSummary`; `articles/get`
carries it in `post`. The problem is `hubproblem.ContentHiddenError`.
`federation.HubReplyModeratedPayload` refuses a body without `hidden`.

From T02: `hidden` is in `hub_post_state` and `hub_reply_text_state`;
`hub_post_replies.hidden_by_moderation` exists and only
`GetHubPostReplyForUpdate` selects it. The author-list indexes include `hidden`.
A decision sets `moderation_cases.status` and `current_decision_id` (required
while the status is not `visible`), and moves `version`. Check what cleanup of a
removed post does with a `hidden` reply text.

From T04: `backend/handlers/admin/moderation/view.go` has `readCaseRow` (in
cases.go), `readContent`, and `allowedActions`. `allowed_actions` offers `hide`
only for a stored state of `live` (or `unpublished` for an Article) and
`restore`/`delete` only for `hidden`, so a `post_removed` reply gets neither;
the decision writes must refuse the same states. An Opening counts as gone once
`moderation_deleted_at` is set.
