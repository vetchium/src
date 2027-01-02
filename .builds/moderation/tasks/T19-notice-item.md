# T19 Workers: Name the item in moderation emails

## Requirements

MOD-NTC-002, MOD-ORG-003.

## Guides

`go.md`, `backend.md`, `database.md`, `marketplace.md`, `writing.md`,
`moderation.md`.

## Exemplars

- `backend/internal/workers/queue_moderation_emails.go` and its templates.
- The application emails, which link to a page of a portal.

## Steps

1. An Org with many Openings and a user with many posts cannot tell which item
   the email means. Add to the payload and the templates of both kinds, in every
   locale:
   - Opening: its number and the link to its page in the Orgs portal.
   - Post, Article, and reply: the link to its page in the Hub portal.
   - Deleted content: no link. An Opening keeps its number. A post, Article, or
     reply shows the date of publication.
   - Hub user and Org: no change.
   Never add a title or an excerpt. Change MOD-NTC-002 to say this.
2. `handleChatRequest` returns a Go error when the agency Org is not active.
   Find out what the Hub user gets and whether the command retries until it
   expires. If so, refuse it with the problem that the contract declares for an
   Org that cannot be reached.

## Tests

Each item type in each locale, hidden, restored, and deleted. A chat request to an
Org with a lost domain and to an Org in `admin_suspended`.

## Checks

`make sqlc`, `make sql-check`, `make test-go`, `make test-go-static`,
`make test-go-lint`, `make fmt`, and the specs that assert these emails.

## Acceptance

- No email holds words of an item.

## Carried over
