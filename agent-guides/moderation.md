# Moderation

Applies to reports by Hub users, decisions by administrators on content and
accounts, and every read or write that a decision changes: contracts, tables,
handlers, commands, events, workers, and the screens of all three portals.

## Terms

| Term | Meaning |
| --- | --- |
| Target | The item or account that a case is about |
| Content | A target of type `post`, `reply`, `article`, or `opening` |
| Account | A target of type `hub_user` or `org` |
| Report | One Hub user's claim that a target breaks a rule |
| Case | One target in its home tenant, with all its reports and decisions |
| Decision | One action of an administrator on a case |
| Hide | Take content from every reader but its author. An administrator can restore it. |
| Delete | End hidden content for good |
| Suspend | End an account's access until an administrator reinstates it |
| Reason code | The permanent code of why a report or a decision was made |

## General

- **MOD-GEN-001** The tenant that holds the target's account owns its case. Only
  the administrators of that tenant read it and decide. No decision crosses
  the mesh as a command.
- **MOD-GEN-002** One case exists for each target. A new report on a closed case
  opens it again.
- **MOD-GEN-003** Write the decision row, its effect, its events, its notice, and
  its audit event in one transaction with the target account's
  `country_shard` number.
- **MOD-GEN-004** No audit event and no log holds the words of a target, a
  report note, the text for the author, or the internal note. An audit event
  holds the case ID, the target type, the action, and the reason code.
- **MOD-GEN-005** Every decision carries the case `version` that the
  administrator read. Another version is `moderation-case-version-conflict`
  (`409`).
- **MOD-GEN-006** Not built: automatic detection, reports of messages, Listings,
  and profile pictures alone, blocking of domains, appeals, and a message to
  the reporter about the outcome. The quote of a hidden post stays; its embed
  is `unavailable`.

## Reason codes

- **MOD-RSN-001** `typespec/common/moderation` holds the one catalog, in
  TypeSpec, Go, and TypeScript. Every tenant uses the same codes. Never rename,
  reuse, or remove a code.

  | Code | Meaning | Who uses it |
  | --- | --- | --- |
  | `V101` | Spam | reporter, administrator |
  | `V102` | Scam or fraud | reporter, administrator |
  | `V103` | False information | reporter, administrator |
  | `V104` | Impersonation | reporter, administrator |
  | `V201` | Harassment or hate | reporter, administrator |
  | `V202` | Violence or threats | reporter, administrator |
  | `V203` | Sexual content | reporter, administrator |
  | `V204` | Discrimination | reporter, administrator |
  | `V205` | Private data of another person | reporter, administrator |
  | `V301` | Political content | reporter, administrator |
  | `V302` | Off-topic for a professional network | reporter, administrator |
  | `V303` | Repeated violations | administrator |
  | `V401` | Illegal content | reporter, administrator |
  | `V402` | Order of a court or an authority | administrator |
  | `V403` | Copyright or trademark | reporter, administrator |
  | `V901` | Other | reporter, administrator |

- **MOD-RSN-002** The first digit is the group: 1 spam and deception, 2 harm to
  people, 3 platform rules, 4 legal, 9 other. A portal lists the codes by group.
- **MOD-RSN-003** `V901` needs a note in a report, and a text for the author in a
  decision (`validation-failed` naming `note` or `author_text`).
- **MOD-RSN-004** The wire type is extensible on responses. A portal shows the
  code and its translated name, and the code alone when it does not know it. The
  database checks only the form `^V[0-9]{3}$`.

## Reports

- **MOD-REP-001** Any authenticated Hub user reports a target that they can read:
  a live post or quote post, a live reply, a published Article, an Opening and
  an Org that the Hub shows, or an active Hub user.
  `POST /api/hub/moderation/report` takes a target, `reason_code`, an optional
  `note`, and an `Idempotency-Key`. It answers `202`.
- **MOD-REP-002** A target names `type` and the browser address of the item:
  `owner` and `post_id` (`post`, `article`), `owner`, `post_id`, and `reply_id`
  (`reply`, where `owner` is the post's owner), `domain` and `opening_number`
  (`opening`), `address` (`hub_user`), or `domain` (`org`).
- **MOD-REP-003** `note` has 1 to 1,000 code points after trimming.
- **MOD-REP-004** A report of the reporter's own item or account is
  `hub-report-own-target` (`422`).
- **MOD-REP-005** A Hub user makes at most 20 reports in a rolling 24 hours, by
  `hub_sent_reports` in the reporter's tenant. Refuse the next with
  `hub-report-limit-reached` (`429`). The `Prepare` hook counts and inserts in
  one statement, as PST-RPL-001 does.
- **MOD-REP-006** The report is the command `hub-report-submit`. Its initiator
  is the reporter. Its authority is the target's Hub user or Org. For a reply
  that is the reply's author, whom the reporter's hub-api reads first, as
  PST-RPL-004 does. The payload has the target, the code, the note, and the
  reporter's handle.
- **MOD-REP-007** The handler finds the target by the owner's DID and refuses one
  that is missing or not visible with `hub-report-target-not-found` (`404`). An
  outcome that is not known yet still answers `202`. A tenant that no command
  reached answers `hub-report-unavailable` (`503`).
- **MOD-REP-008** A second report of one target by one reporter, while the first
  is open, adds nothing and answers `202`.
- **MOD-REP-009** The reporter's DID, handle, and number are stored with the
  report. Only administrators with `admin:view_moderation` see the handle. The
  author never learns who reported, or how many did.

## Permissions

| Permission | Allows |
| --- | --- |
| `admin:view_moderation` | read cases, reports, and decisions |
| `admin:moderate_content` | dismiss reports, hide content, restore content |
| `admin:delete_content` | delete hidden content |
| `admin:suspend_accounts` | suspend and reinstate Hub users and Orgs |

- **MOD-PRM-001** Each of the last three implies `admin:view_moderation`. None
  implies another. One administrator can hold any combination.
- **MOD-PRM-002** No moderation action needs step-up authentication.

## Cases

- **MOD-CAS-001** `list-moderation-cases` lists by `(last_activity_at, case_id)`,
  newest first, default limit 20, maximum 50. Filters: `state` (`open`,
  `closed`), `target_type`, `reason_code` (a case with a report or decision of
  that code), and `status` (`visible`, `hidden`, `deleted`, `suspended`). Bind
  the filters into the pagination key.
- **MOD-CAS-002** A case is `open` while it has an open report. A decision ends
  every open report of its case: `dismissed` or `actioned`.
- **MOD-CAS-003** `count-moderation-cases` returns the number of open cases for
  each target type and in total.
- **MOD-CAS-004** `get-moderation-case` returns the target as it is now, every
  decision, and one page of reports (default 20, maximum 50, newest first).
  For content it has the full words, and the signed images of an Article. For
  an account it has the card, the state, and its plan. An edit after the report
  shows in place of the reported words. Removed content returns `words_removed`.
- **MOD-CAS-005** The response lists `allowed_actions`: what the state allows
  and the caller's permissions grant. The server decides again on each write.
- **MOD-CAS-006** `open-moderation-case` takes a `reference`: a Hub URL of a
  post, reply, Article, profile, Org, or Opening, a handle or active alias, or
  an Org domain. It returns the case, and creates one without reports when none
  exists. A reference that this tenant does not hold is
  `moderation-target-not-found` (`404`), whose text says that another tenant
  can hold it. It needs `admin:moderate_content` or `admin:suspend_accounts`.
  A case without a report starts `closed`.
- **MOD-CAS-007** admin-api signs the images of an Article, a profile picture,
  and an Org logo with `internal/objectstorage`, for ten minutes. The Admin
  portal's CSP allows its region's media origin only.

## Decisions

| Action | From | To | Permission |
| --- | --- | --- | --- |
| `dismiss-moderation-reports` | a case with an open report | reports `dismissed` | `admin:moderate_content` |
| `hide-content` | visible content | hidden | `admin:moderate_content` |
| `restore-content` | hidden content | visible | `admin:moderate_content` |
| `delete-content` | hidden content | deleted | `admin:delete_content` |
| `suspend-account` | an active account | suspended | `admin:suspend_accounts` |
| `reinstate-account` | a suspended account | active | `admin:suspend_accounts` |

- **MOD-DEC-001** An action from another state is `moderation-state-conflict`
  (`409`).
- **MOD-DEC-002** `hide-content`, `delete-content`, and `suspend-account` take
  `reason_code`, an optional `author_text` (1 to 1,000 code points), an optional
  `internal_note` (1 to 2,000 code points), and `notify`. The other actions take
  an optional `internal_note`. `restore-content` and `reinstate-account` also
  take `notify`.
- **MOD-DEC-003** `notify` defaults to `false`. Nobody gets a message without it.
  With it, the author gets one email (MOD-NTC).
- **MOD-DEC-004** Deletion never runs on visible content, for any caller.

## Posts, replies, and Articles

- **MOD-PST-001** Hide sets `hub_posts.state` or `hub_reply_texts.state` to
  `hidden`. `hidden` is not live: every read, reply, quote, and Repeat by
  another user treats it as missing. Cleanup never takes it. Replies, quotes,
  Repeats, and counts stay. The `purge-hub-posts` job retires a hidden post and
  a hidden reply as it does a live one. The fan-out job also handles a hidden
  post as a live one, because restore inserts no row for it.
- **MOD-PST-002** Restore sets the state back to `live`, or to `unpublished` for
  an Article that was not published when it was hidden. It inserts no fan-out
  row and no Timeline entry.
- **MOD-PST-003** Delete sets `taken_down`, clears the body, deletes the
  revisions, sets `removed_at`, and adds 1 to `version`. Then post cleanup runs
  (PST-RPL-013), and a quote or a Repeat enqueues the event of its removal. For
  an Article it also deletes the rows that ART-PUB-008 names.
- **MOD-PST-004** Hiding or restoring a reply adds 1 to its `version` and
  enqueues `hub-reply-moderated` to the post owner with `hidden`. It has a
  watermark of its own, because a decision and an edit change different fields
  and each must apply in any order of arrival. The receiver sets
  `hidden_by_moderation` on the structure row, keeps the copy, and applies the
  count rule only when the row is otherwise `live`. Deleting a reply enqueues
  `hub-reply-removed`.
- **MOD-PST-005** A row with `hidden_by_moderation` shows as PST-THR-004 says to
  everyone, the post owner included. It shows its words only to its author, with
  the label of MOD-PST-006. The post owner cannot unhide it.
- **MOD-PST-006** The author's own reads return hidden content with
  `moderation`: `reason_code`, `author_text`, and `decided_at`. These reads are
  `posts/get`, `posts/list`, `posts/get-many`, the Replies tab, `list-replies`,
  `articles/get`, `articles/list-mine`, and `articles/get-mine`. No other viewer
  gets hidden content or the field. The author's tenant compares the viewer's
  DID with the author's.
- **MOD-PST-007** While content is hidden, `edit`, `set-replies`, `edit-reply`,
  and every Article write but `delete` answer `hub-content-hidden` (`409`). The
  author can still remove it. Then its case shows `words_removed`, and restore
  and delete are `moderation-state-conflict`.
- **MOD-PST-008** Deleted content leaves the author's own reads too.

## Openings

- **MOD-OPN-001** Hide sets `org_openings.moderation_hidden_at` and changes no
  Opening state. A draft or a discarded Opening is never a target.
- **MOD-OPN-002** Every Hub read, search, quote target, and embed leaves a hidden
  Opening out. Its detail is `hub-opening-not-found`.
  `hub-apply` answers `hub-opening-not-accepting`. Search results that another
  region keeps in memory can list it for the `ttl` of OPN-SRCH-018.
- **MOD-OPN-003** While an Opening is hidden, hiring on it is frozen. Every Org
  write on the Opening, its pipeline, its requests, and its applications, and
  every provider write on its work, answers `org-opening-hidden` (`409`). Check
  it under the lock that the write already takes, in one shared place for each
  lock. Three writes stay open:
  - Duplicate of a hidden Opening into a new draft. Duplicate of a deleted one
    answers `org-opening-hidden`.
  - `set-job-owner`, because the job owner is the agency's own record.
  - The end of an engagement, with its cascade to the routed work (MKT-ENG-004).
- **MOD-OPN-004** The applicant can withdraw from a hidden Opening. Every other
  answer of the applicant (offer, interview, consent) is
  `hub-opening-hidden` (`409`). `MyApplicationDetail` carries `opening_hidden`.
- **MOD-OPN-005** Openings expire while hidden. `expire-application-offers`
  skips the offers of a hidden Opening. Restore moves each open offer's
  `respond_by` later by the time the Opening was hidden, and re-reports those
  applications to the Hub.
- **MOD-OPN-006** Users who can read the Opening see `moderation` (MOD-PST-006)
  on its detail and a hidden tag in the list.
- **MOD-OPN-007** Delete closes a `published` or `paused` Opening and keeps the
  state of a `closed` or `expired` one. It sets `moderation_deleted_at`, deletes
  the working copy, replaces the live title with `Removed Opening`, clears the
  description, location details, and questions, cancels a pending request, and
  marks every application that is not terminal `not_progressing`, with the
  effects of HP-STA-002. The number stays used. Applications keep their
  retention (HP-RET-001). The history gets a `deleted` entry with the actor
  `admin`. Responses carry `deleted: true`. Portals and emails show a title in
  the reader's language, never the stored one.

## Suspended Hub users

- **MOD-USR-001** Suspend sets `hub_user_state` to `disabled` and deletes every
  session, login challenge, and password reset token in the same transaction.
- **MOD-USR-002** `login` answers `hub-user-disabled` (`403`) with `reason_code`
  and `author_text`, only after the correct password. Forgot password sends
  no email to a suspended user and answers as it does for any address.
- **MOD-USR-003** The home tenant shows nothing of a suspended user: profile,
  posts, Articles, replies, and user search treat the account as missing.
- **MOD-USR-004** Suspend and reinstate enqueue `hub-account-moderated` to every
  `country_shard` number of the country table, with the user's DID, handle,
  number, `suspended`, and a version that only grows. The receiver writes
  `hub_suspended_accounts` for its number. Thread reads show the replies of a
  listed author as PST-THR-004 says. The Timeline leaves out a Repeat entry
  whose repeater is listed. Counts do not change.
- **MOD-USR-005** The `withdraw-suspended-applications` job withdraws every open
  application of a suspended user with `hub-withdraw`. Its idempotency key
  derives from the decision ID and the application, so a retry replays.
  Reinstating brings no application back.
- **MOD-USR-006** Plans, follows, handles, and the alias stay. Subscription
  periods keep running. A notice email of another feature to a suspended user is
  dropped with an audit event.
- **MOD-USR-007** Reinstate sets `active`. It restores no session.

## Suspended Orgs

- **MOD-ORG-001** Suspend sets `org_state` to `admin_suspended`, which is not
  `suspended` (a lost domain, [`orgs.md`](orgs.md)). It deletes every Org
  session, login challenge, and password reset token.
- **MOD-ORG-002** `login` of an Org user answers `org-admin-suspended` (`403`)
  with `reason_code` and `author_text`, only after the correct password.
- **MOD-ORG-003** Each read that needs `org_state = 'active'` hides the Org's
  page, Openings, and Listings. Nobody can apply. Applicants still see their
  last status (HP-APP-006) and can withdraw.
- **MOD-ORG-004** Domain checks, release, and re-claim keep running and never
  change `admin_suspended`. Reinstate sets `active` when the domain is
  `verified` or `failing`, else `suspended`.

## Notices

- **MOD-NTC-001** A decision with `notify` inserts a `moderation_notices` row. The
  `queue-moderation-emails` job turns it into an outbox email, because only the
  workers hold the outbox key.
- **MOD-NTC-002** The email goes to the Hub user's account address, or to each
  active Org user with `org:superadmin`. It has the kind of item, the action,
  the code with its translated name, and the text for the author. It never has
  the title or words of the item, the reporter, or the internal note. It names
  the item as follows.

  | Item | Stored | Deleted |
  | --- | --- | --- |
  | Opening | number and link to its Orgs portal page | number |
  | Post, reply, Article | link to its Hub portal page | date of publication |
  | Hub user, Org | nothing more | nothing more |
- **MOD-NTC-003** The kinds are `moderation-decision` (hub) and
  `moderation-decision` (org), each in every email locale.

## Retention

- **MOD-RET-001** The daily `purge-moderation-records` job deletes a case, its
  reports, and its decisions 365 days (`retention.moderationRecords`) after its
  last activity. It keeps a case that is open, whose content is still stored as
  hidden, or whose account is suspended. A case of status `hidden` whose content
  its author or a retention job removed is not kept. It deletes
  `hub_sent_reports` rows older than 24 hours.

## Portals

| Portal | Route | Click path from Home | Shows and does |
| --- | --- | --- | --- |
| Hub | dialog on a post | Timeline, post menu, Report | the codes by group, the note, Send |
| Hub | dialog on a reply | Timeline, post, reply menu, Report | same |
| Hub | dialog on an Article | Timeline, Article card, Read more, menu, Report | same |
| Hub | dialog on a profile | Timeline, author name, menu, Report | same |
| Hub | dialog on an Opening | Openings, Opening, Report | same |
| Hub | dialog on an Org | Openings, Opening, Org name, Report | same |
| Hub | own profile | Home "View as others see it", Posts, Replies, or Articles | the "Hidden by Vetchium" label |
| Orgs | Opening detail | Openings, Opening | the hidden alert; frozen actions say why |
| Admin | `/moderation` | sidebar Moderation | count cards, the list with filters, the reference field |
| Admin | `/moderation/:caseId` | sidebar Moderation, a case | the target, reports, decisions, and a side panel with the actions |

- **MOD-UI-001** Report shows on every item of MOD-REP-001 that is not the
  viewer's own. After Send the dialog says "Report sent" and that Vetchium does
  not reply to reports.
- **MOD-UI-002** The label names the code, its translated name, and the text for
  the author. Hidden content offers Remove and no Edit.
- **MOD-UI-003** The sidebar count of Moderation is the number of open cases, by
  `NavigationLabel` of kind `action`.
- **MOD-UI-004** Each decision opens a dialog that names the consequence. Delete
  and Suspend are `danger`. The dialog of Suspend on a Hub user says that open
  applications are withdrawn for good. "Notify the author" starts off.
- **MOD-UI-005** An action that the administrator's permissions do not grant
  shows disabled, with the permission it needs.
- **MOD-UI-006** An administrator without `admin:view_moderation` sees no sidebar
  entry, and the route shows the refusal of the other Admin pages.
- **MOD-UI-007** The sign-in page shows the suspension, the code, its name, and
  the text in place of the generic error.
- **MOD-UI-008** Reported words render as in the Hub, with links inactive. An
  Article and an Opening use the shared components of their own page.
- **MOD-UI-009** Ship every string in every locale of each portal.
