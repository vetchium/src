# Moderation build progress

branch: moderation
current: T15
phase: implement

## Tasks

### M1 Contract and storage

T01 done Contracts: Declare reports, moderation cases, and decisions
T02 done Database: Store moderation cases, decisions, and hidden states

### M2 Reports and cases

T03 done Hub API: Report content and accounts across regions
T04 done Admin API: List, read, and open moderation cases
T05 done Playwright: Cover reports and moderation cases

### M3 Content decisions

T06 done Admin API: Hide, restore, and delete posts, replies, and Articles
T07 done Admin API: Hide, restore, and delete Openings
T08 done Playwright: Cover decisions on content
T18 done Moderation: Close the gaps in hidden and deleted content

### M4 Account decisions

T09 done Admin API: Suspend and reinstate Hub users
T10 done Admin API: Suspend and reinstate Orgs
T11 done Workers: Email moderation notices and purge old cases
T12 done Playwright: Cover suspended accounts and notices
T19 done Workers: Name the item in moderation emails

### M5 Portals

T13 done Admin portal: Work through moderation cases
T14 done Hub portal: Report items and show moderation labels
T15 todo Orgs portal: Show hidden Openings and the suspension
T16 todo Playwright: Cover the moderation screens

### M6 Finish

T17 todo Dev seed and documents: Add moderation

## Notes
