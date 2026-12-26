# T23 Directory: Find released domains and unfinished email changes at sign-in

## Requirements

CS-LOG-003, CS-LOG-004.

## Guides

`country-shards.md`, `federation.md`, `orgs.md`, `hub-signup.md`, `database.md`

## Exemplars

`facts/signup-signin.md` section 5; `backend/internal/globaldirectory/{org,hub_email}.go`.

## Steps

1. `org_domains` in the directory: a release sets `released_at` instead of deleting. At most one unreleased row for a domain, and one released row. Each Org still has one row.
2. `resolve-org-domain` ignores a released row. New read `resolve-org-sign-in-domain` returns the unreleased active owner, else the released one.
3. Activation of another Org on the domain, or a claim by another active Org, deletes the released row in the same statement. A reservation does not. The Org's own reclaim clears `released_at`. Expiry of a reservation leaves the released row. `LockOrgPrincipal` and `GetOrgPrincipalCommandView` join on `released_at IS NULL`. `ClaimOrgDomain` for the Org's own released domain clears `released_at`, and returns `directory-claim-conflict` when another Org has an unreleased row. One partial unique index on `(domain) WHERE released_at IS NULL` and one on `(domain) WHERE released_at IS NOT NULL` replace the primary key.
4. `resolve-hub-account-email` also finds a `pending_change` claim. Check that signup answers correctly for such an address and update GU-DIR-001.

## Tests

- Integration test for each transition above, and two Orgs racing for one released domain.

## Checks

BRIEF "Common rules".

## Acceptance

- Org signup on a released domain works as before.

## Carried over
