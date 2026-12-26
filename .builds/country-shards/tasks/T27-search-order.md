# T27 Openings: Return sort values and compare text by bytes

## Requirements

Design section 9, OPN-SRCH-005.

## Guides

`country-shards.md`, `openings.md`, `typespec.md`, `database.md`

## Exemplars

`facts/opening-search.md` sections 1 and 9.

## Steps

1. `COLLATE "C"` in `SearchOpenings` and `SuggestOpeningOrgs` for every text comparison and order. Go compares the same bytes.
2. New type between tenants: each result with publication time, matched tags, and rank as an exact value (no rounding between PostgreSQL, JSON, and Go). The browser type does not get them.
3. Export building and reading a position from sort values in `openingsearch`. The peer accepts a position made from any result.
4. Check that the rank depends only on the Opening and the text.

## Tests

- Order and positions with equal ranks, equal times, and domains that differ by collation.

## Checks

BRIEF "Common rules".

## Acceptance

- Each search query orders identically in every database locale.

## Carried over
