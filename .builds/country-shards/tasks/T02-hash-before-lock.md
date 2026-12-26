# T02 Auth: Hash passwords before taking row locks

## Requirements

Q1.

## Guides

`country-shards.md`, `go.md`, `backend.md`, `database.md`, `orgs.md`

## Exemplars

`backend/internal/handlerauth/password.go` `PasswordReset.Run`; `backend/handlers/orgs/users/invitations.go` accept handler.

## Steps

1. In `PasswordReset.Run`, hash between `ResolveUser` and `LockUser`. An unknown token still costs no hash.
2. For an Org invitation, add a read-only query that checks the token without a lock, hash after it, then take `LockOrgForInvitation`, which checks the token again.
3. Search every other caller of `credentials.HashPassword` and move a hash that runs inside a row lock the same way.

## Tests

- Unit tests with a recording fake: resolve, hash, lock, in this order; an unknown token never hashes.
- An invitation cancelled between the check and the lock is refused as today.

## Checks

BRIEF "Common rules".

## Acceptance

- No `HashPassword` call runs while a transaction holds a row lock on `orgs`, `hub_users`, or `org_users`.

## Carried over
