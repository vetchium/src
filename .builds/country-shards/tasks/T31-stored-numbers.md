# T31 Database: Store the country_shard of other accounts, not their tenant

## Requirements

CS-TBL-004, CS-CPY-003.

## Guides

`country-shards.md`, `posts.md`, `federation.md`, `database.md`

## Exemplars

`facts/federation.md` section 5 lists each column, query, and Go use.

## Steps

1. Rename the tenant columns of the nine tables and `hub_signup_completions.conflicting_home_tenant_id` to `*_country_shard_id integer`, with their constraints and indexes.
2. Change the readers: where a stored tenant selected the route, use `countryshards.Table.Tenant(number)`. A group for a fan-out read is a tenant, found at read time.
3. Payload fields `follower_tenant_id`, `owner_tenant_id`, and `author_tenant_id` become `*_country_shard_id`; also the mesh read types of `typespec/hub/posts/mesh.tsp`. The number of a third account in a payload is stored only in that message's row, as a routing hint; it never enters `account_country_shards`.
4. Update the rules of `posts.md` that the design lists.

## Tests

- Existing cross-tenant suites.
- A stored row routes to the new tenant after the copy says that the number moved.

## Checks

BRIEF "Common rules".

## Acceptance

- No column of an account table and no payload holds a tenant id.
- `git grep "TEMPORARY(T31)"` finds nothing.

## Carried over

From T29: command handlers still store `Command.SourceTenantID` (checked to
hold the source number) and have no `TEMPORARY(T31)` mark. Find them with
`git grep SourceTenantID` and store `Command.InitiatorCountryShardID`.

From T30: event handlers read `Event.SourceTenantID` (the certificate's
tenant) to fill tenant columns, as in `hubquotes`, `hubrepeats`, and
`agencycontacts`. `Event.SourceCountryShardID` is the sender's checked number.
