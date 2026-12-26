# Country shards build progress

branch: country-shards
current: T14
phase: implement

## Tasks

### M1 Row locks

T01 done Database: Lock Org, Hub user, and post rows without blocking child inserts
T02 done Auth: Hash passwords before taking row locks
T03 done Contacts: Lock the Org only to create a counted Contact

### M2 Directory of country shards

T04 done Regions: Replace signup regions with a country table
T05 done Directory: Add country_shards and the operator commands
T06 done Directory: Store the country_shard of each account
T07 done Tenants: Keep a copy of country_shards and of looked-up accounts

### M3 Rows and writes name their country_shard

T08 done Database: Give the follow log and the count deltas UUIDv7 keys
T09 done Database: Add country_shard_id to the Hub tables and their keys
T10 done Database: Add country_shard_id to the Org tables and their keys
T11 done Database: Add country_shard_id to ledgers, outboxes, and signup tables
T12 done Backend: Add transactions that name a country_shard
T13 done Backend: Name the country_shard of every write in hub-api
T14 todo Backend: Open tenant transactions by country_shard in orgs-api and admin-api
T15 todo Federation: Open tenant transactions by country_shard
T16 todo Backend: Name the country_shard in the shared domain packages
T17 todo Workers: Use one transaction for each country_shard
T18 todo Signup: Carry the data country from the first request
T19 todo Signup: Name the country and location in links and emails
T20 todo Playwright: Use two countries in each tenant
T21 todo Credentials: Encrypt stored secrets with one key for each country_shard
T22 todo Timeline: Send one event to each country_shard with followers

### M4 Signup and sign-in without a tenant choice

T23 todo Directory: Find released domains and unfinished email changes at sign-in
T24 todo API: Find the tenant of an account before sign-in
T25 todo Hub portal: Sign in without a region
T26 todo Hub portal: Sign up by country
T27 todo Orgs portal: Sign up by country and sign in by domain
T28 todo Playwright: Cover signup and sign-in across tenants

### M5 Messages between accounts

T29 todo Federation: Address commands by country_shard
T30 todo Federation: Address events by country_shard
T31 todo Database: Store the country_shard of other accounts, not their tenant
T32 todo Federation: Use one transaction for each number in local commands
T33 todo Federation: Use one transaction for each number in local events
T34 todo Playwright: Cover messages between numbers, tenants, and moved numbers

### M6 One number for each transaction

T35 todo Database: Refuse a second country_shard in a transaction

### M7 Opening search over all tenants

T36 todo Openings: Return sort values and compare text by bytes
T37 todo Openings: Search every tenant and merge the answers
T38 todo Openings: Cache answers and pause tenants that do not answer
T39 todo Hub portal: Search the Openings of every tenant

### M8 Proof and finish

T40 todo Tests: Copy one country to an empty tenant
T41 todo Profiling: Seed country shards and measure the write check
T42 todo Docs: Finish the country shards build
T43 todo Review: Fix the findings of the branch review

## Notes
