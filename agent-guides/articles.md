# Articles

Applies to Hub Articles: contracts, tables, handlers, mesh reads, images,
workers, and Hub portal screens. A published Article is a post: replies,
quotes, Repeats, the Timeline, blocks, and mutes follow
[`posts.md`](posts.md) unless a rule here says otherwise.

## Terms

| Term | Meaning |
| --- | --- |
| Article | Long Markdown text with a title and images that a Hub user writes |
| Working copy | The one private text that the author edits and autosave writes |
| Version | A copy of the title, text, and tags that Save version or Publish makes |
| Newest version | The version with the highest number. Readers of a published Article see it. |
| Article post | The `hub_posts` row with `kind` `article` and the Article's ID. It exists from the first publish. |
| Excerpt | The first part of the newest version, which a card renders |
| Unused image | An image that no working copy and no newest version of its owner refers to |

## General

- **ART-GEN-001** Only an authenticated Hub user reads Articles. There is no
  anonymous read.
- **ART-GEN-002** Creating, autosaving, saving a version, publishing, changing
  a slug, and uploading an image need `hub-silver-tier` or higher. Put
  `hub_plan_oid = ANY(...)` in the writing statement. Refuse with
  `hub-plan-required`.
- **ART-GEN-003** A downgrade changes no Article. Published Articles stay
  readable. Unpublish, delete, `posts/set-replies`, and every read of the
  author's own Articles stay open to every plan.
- **ART-GEN-004** Every plan reads, replies to, quotes, and repeats an Article.
- **ART-GEN-005** Audit every committed write in the same transaction. No audit
  record and no log holds a title, a text, or a slug.
- **ART-GEN-006** Not built: Org Articles, more than one author, comments on
  the text, approval, notifications, public pages, Article search, books, and
  sale. Nothing in the schema or the contract assumes that they never come.

## Limits

- **ART-LIM-001** Keep each limit in one Go constant with its TypeSpec
  `@maxLength` or `@maxItems` and TypeScript constant. No other code repeats
  the number. The text and the images have tables of their own, so a higher
  limit needs no change of shape.

  | Value | Limit |
  | --- | --- |
  | Title | 200 code points after trimming, no line break |
  | Text | 200,000 code points |
  | Slug | 1 to 80 code points |
  | Articles of one user, every state | 200 (`hub-article-limit-reached`, `429`) |
  | Distinct images in one text | 25 (`validation-failed` naming `body`) |
  | Kept versions | 10 |
  | Unused images of one user | 50 (`hub-article-image-limit-reached`, `429`) |
  | Image file | 8 MiB, JPEG or still PNG |

- **ART-LIM-002** The insert statement counts the user's Articles and inserts
  only below the limit, with no lock. Parallel requests can overshoot by the
  number in flight, as in PST-POS-003.
- **ART-LIM-003** Refuse U+0000 in a title, a text, and a slug with
  `validation-failed`. Keep every other character of a text, surrounding
  whitespace included: it can be Markdown syntax.

## Identity and slug

- **ART-ID-001** An Article ID is a post ID (PST-ID-001), minted at creation.
  The Article post uses the same ID.
- **ART-SLG-001** A slug holds letters, marks, and decimal digits of any
  script, in groups joined by single hyphens. Normalize it to lowercase, then
  NFKC, in Go and TypeScript, before validation. Refuse a slug that is not
  equal to its normalized form, or that holds an uppercase or titlecase
  letter. No zero-width character is allowed.
- **ART-SLG-002** A slug is unique for each author, over all states, by a
  unique index. Refuse a duplicate with `hub-article-slug-taken` (`409`).
- **ART-SLG-003** `set-slug` changes the slug at once, in every state. The
  slug belongs to no version. The old slug is free at once, and nothing
  redirects from it.
- **ART-SLG-004** `/u/<handle-or-alias>/articles/<slug>` opens the Article.
  The portal keeps the address that the reader used.
- **ART-SLG-005** `/u/<address>/posts/<post-id>` of an Article redirects to its
  current slug, and keeps the reply and the tab. Timeline cards, quotes, and
  the Replies tab link by the post ID, so a slug change does not break them.

## Working copy and versions

- **ART-VER-001** `autosave` replaces the title, text, and tags of the working
  copy. It carries the `revision` that the caller read. A stale one returns
  `hub-article-conflict` (`409`) and writes nothing. A success adds 1 to
  `revision`. It makes no version, in every state.
- **ART-VER-002** `save-version` copies the working copy into a new version,
  also when nothing changed. It carries `revision` and an `Idempotency-Key`
  (24-hour replay), so a retry makes one version.
- **ART-VER-003** When the Article is published, `save-version` shows the new
  version to readers at once. In the same transaction it updates the tags,
  `revision`, `version`, and `edited_at` of the Article post. It refuses a blank
  title or text with `hub-article-incomplete` (ART-PUB-001).
- **ART-VER-004** Version numbers start at 1 and are never used again. The
  transaction that makes a version deletes all but the newest 10.
- **ART-VER-005** Restore has no operation. The portal autosaves the text of
  the old version into the working copy. The next Save version makes it the
  newest version.
- **ART-VER-006** Writes to one Article lock its `hub_articles` row
  `FOR NO KEY UPDATE` first.
- **ART-VER-007** A tag missing from the catalog refuses `autosave` with
  `hub-post-tag-unknown`, as PST-TAG-003. An Article has 0 to 3 tags.

## States

| State | Article post | Readers |
| --- | --- | --- |
| `draft` | None | `hub-post-not-found` |
| `published` | `live` | The newest version |
| `unpublished` | `unpublished` | `hub-post-not-found` |

While an administrator hides an Article, its post is `hidden` in either of the
last two states: only the author reads it, and every write but `delete` is
`hub-content-hidden` (MOD-PST-006, MOD-PST-007).

- **ART-PUB-001** `publish` carries `revision` and `allow_replies`. It needs a
  slug, a title, and a text that is not blank in the working copy. Else it
  returns `hub-article-incomplete` (`422`) with every missing field in
  `missing` (`slug`, `title`, `body`).
- **ART-PUB-002** When the working copy changed since the newest version, or no
  version exists, `publish` makes a version in the same transaction. Publish of
  a published Article without a change answers `200` and writes nothing.
- **ART-PUB-003** The first publish inserts the Article post and its
  `hub_post_fanouts` row, adds the author's own Timeline entry (PST-TL-002),
  and counts toward PST-POS-003 (`hub-post-limit-reached`).
  `hub_posts.created_at` is the time of the first publish and never changes.
- **ART-PUB-004** A later publish sets the Article post to `live`. It inserts no
  fan-out row, changes no Timeline entry, and counts toward no cap.
- **ART-PUB-005** `unpublish` sets the Article post to `unpublished` and keeps
  its replies, quotes, Repeats, and counts. Every read treats it as missing.
  Publish shows them again. No event is sent.
- **ART-PUB-006** Post cleanup (PST-RPL-013) and the retention deletes never
  take an `unpublished` post. A reply or quote event that arrives meanwhile
  follows the rule for a post that is not live.
- **ART-PUB-007** The fan-out job handles an `unpublished` Article as a live
  post. An entry holds only a reference, and the read leaves it out. So a
  follower gets the entry also when the author unpublishes within a minute.
- **ART-PUB-008** `delete` removes an Article in every state for good: the
  `hub_articles` row, its working copy, versions, and image references. Its
  Article post becomes `removed` as in PST-POS-007, and post cleanup runs.
- **ART-PUB-009** `posts/edit` and `posts/remove` answer `hub-post-not-found`
  for an Article. `posts/set-replies` changes a published one.

## Images

- **ART-IMG-001** A text refers to an image as
  `![alt text](article-image:<image-id>)`. The image ID is the lowercase UUID
  of the object. Find references with one pattern over the whole text, code
  blocks included. An external image URL shows as its alt text.
- **ART-IMG-002** An image belongs to its author, not to one Article. Each
  Article holds one reference row for each of the author's images that its
  working copy or newest version names. `autosave`, `save-version`, `publish`,
  and `delete` replace the changed rows in their transaction. An ID that is not
  the author's active image gets no row and is not an error.
- **ART-IMG-003** When the last reference of an image ends, set its
  `unreferenced_at`. A new reference clears it. An uploaded image starts with
  `unreferenced_at` set.
- **ART-IMG-004** The `delete-hub-article-images` job deletes an image whose
  `unreferenced_at` is more than one hour old, and abandoned uploads. The hour
  keeps cut, paste, and undo working. It queues and deletes as
  [`object-storage.md`](object-storage.md) says.
- **ART-IMG-005** An old version can name a deleted image. Readers and the
  editor show "Image deleted" in its place.
- **ART-IMG-006** Upload follows the profile picture lifecycle: staged
  `uploading` row, HMAC object ID, 30 s Put, activation, idempotency ledger. It
  supersedes no other image. Answer `hub-article-image-too-large` (`413`) above
  8 MiB before decoding, and `hub-article-image-invalid` (`422`) for any other
  content. Each side is 16 to 7,680 pixels, with at most 33,177,600 pixels.
  Sanitize with `internal/imagesanitize`.
- **ART-IMG-007** Each read of a text or excerpt returns `images`: the ID, a
  signed `GET`/`HEAD` URL, the width, and the height of every active image it
  names. The author's tenant signs it for one hour, because reading takes
  longer than ten minutes. When an image fails to load, the portal reads the
  Article again, at most once in five minutes.

## Reads

- **ART-RD-001** The author's home tenant holds every text. No tenant keeps a
  copy of a remote title, text, excerpt, or slug.
- **ART-RD-002** A `Post` with `kind` `article` has no `body`. It carries
  `article`: `slug`, `title`, `excerpt`, `excerpt_truncated`, `images` of the
  excerpt, `reading_minutes`, and `updated_at`. An embed carries the same.
- **ART-RD-003** Making a version stores its excerpt: at most 1,000 code
  points, cut after the last complete block. Never cut inside a fenced code
  block or a `$$` block. When the first block alone is longer, cut it at a word
  boundary; close an open fence. A list read never reads a full text.
- **ART-RD-004** `reading_minutes` is the word count divided by 200, rounded up,
  at least 1. Count each Han, Hiragana, Katakana, and Thai letter as half a
  word.
- **ART-RD-005** `articles/get` takes `owner` (an address) and `slug`. For a
  remote owner it reads `/mesh/articles/get`, as PST-RD-003 and PST-RD-004 say
  (`hub-post-not-found`, `hub-post-unavailable`). It returns the `Post` and the
  full text with its images. Its mesh client accepts a response of 4 MiB.
- **ART-RD-006** `posts/list` takes an optional `kind`, only `article`. It then
  lists the owner's published Articles, with no Repeats. Bind the filter into
  the pagination key.
- **ART-RD-007** `list-mine` returns the caller's Articles without texts, by
  `(updated_at, article_id)`, newest first, default limit 20, maximum 50, with
  an optional `state`. An edit moves a row to the front, so a later page can
  miss it. `count-mine` returns the count for each state and the limit of
  Articles.
- **ART-RD-008** `list-versions` has no pagination: an Article keeps at most 10.
  It returns no texts. `get-version` returns one.
- **ART-RD-009** `get-mine` returns the working copy, `revision`, the number of
  the newest version, whether the working copy changed since, the state, the
  slug, and the images. Another user's Article returns `hub-article-not-found`
  (`404`).

## Quotes, replies, and retention

- **ART-QTE-001** A quote target can be an Article: type `timeline_post` with
  its post ID. An Article itself quotes nothing: it has no quote target.
- **ART-RPL-001** A reply to an Article is plain text (PST-GEN-002).
- **ART-RET-001** Articles, their Article posts, and images have no age limit.
  `purge-hub-posts` never retires a post of kind `article`. It deletes a
  removed one as PST-RET-001 says.
- **ART-RET-002** A live reply to an Article stays as long as the Article. The
  result of `hub-post-reply-register` carries `on_article`. Settle stores it in
  `hub_reply_texts.on_article`. `purge-hub-posts` keeps those rows and their
  revisions while the reply is `live` or `hidden`.

## Markdown

- **ART-MD-001** Store the Markdown source. Render it in one `portal-ui`
  component for the page, the cards, the editor preview, and the Admin
  moderation case page, with `react-markdown`,
  `remark-gfm`, `remark-math`, `rehype-katex`, `rehype-highlight`, and
  `mermaid`. Never add `rehype-raw`.
- **ART-MD-002** Show raw HTML as nothing. Render a link only when it passes
  the website URL validator (PROF-WEB-002), or is a footnote link in the same
  text, with `rel="noopener noreferrer nofollow ugc"`.
- **ART-MD-003** A heading of the text renders one level lower, at most level
  6, because the title is the level 1 heading. Prefix the IDs of footnotes with
  the Article's ID, so two cards on a page do not collide.
- **ART-MD-004** Load KaTeX, the highlighter, and Mermaid only when the text
  has math, a code block, or a `mermaid` block. Each is a chunk of its own.
- **ART-MD-005** KaTeX runs with `trust: false`, `throwOnError: false`, and
  `maxExpand` 1,000. Mermaid runs with `securityLevel: "strict"` and
  `htmlLabels: false`. Show its SVG as an `img` with a `data:` URL, so the
  diagram runs no script and the Content Security Policy stays as it is.
- **ART-MD-006** A diagram, formula, or text that does not render shows its
  source. It never breaks the page. A text nested more than 200 Markdown nodes
  deep does not render. A table that needs more than 10,000 empty cells to fill
  its short rows leaves them short. Every pattern over a text takes linear time.
- **ART-MD-007** A code block has a Copy button and scrolls sideways inside
  itself. Tables and formulas do the same. The page never scrolls sideways.
- **ART-MD-008** Colors follow the light and dark theme through Ant Design
  tokens.

## Hub portal

| Route | Click path from Home | Shows and does |
| --- | --- | --- |
| `/articles` | Sidebar "Posts", then "Articles" | New article, state tabs with counts, the caller's Articles with title, state, last change, Edit, and View, in server pages |
| `/articles/:articleId/edit` | `/articles`, then New article or a title | The editor (ART-UI-002) |
| `/u/:address/articles/:slug` | "Timeline", then "Read more" on an Article card | The full Article with author, dates, reading time, tags, Reply, re-share menu, and the tabs "Replies (n)" and "Quotes (n)" of the post page |
| `/u/:address/articles/:slug/replies/:replyId` | The Article page, then a reply's time | The same page, scrolled to the reply (PST-THR-009) |
| `/u/:address?tab=articles` | A profile, then the "Articles" tab | The user's published Articles as cards |
| `/timeline`, `/u/:address?tab=posts` | As in `posts.md` | Article cards between the posts |

The menu of another user's Article holds Report
([`moderation.md`](moderation.md), MOD-UI-001). The author's own hidden Article
shows the "Hidden by Vetchium" label in `/articles`, on its page, and in its
read-only editor, and offers Delete in place of every other write (MOD-UI-002).

- **ART-UI-001** An Article card shows the post header, an "Article" tag, the
  title as a link to the Article, the rendered excerpt, "Read more" when
  `excerpt_truncated`, the reading time, the tags, and the controls of a post
  card. "Read more" opens the Article in the same tab. An image in an excerpt is
  at most 480 pixels high. On the author's own Article the reply box shows "Add
  to your Article" (PST-UI-027). An embed shows the same
  without the controls.
- **ART-UI-002** The editor has the title, the text with a Markdown toolbar
  (heading, bold, italic, link, list, quote, code, table, formula, image), and
  a Write and Preview switch that shows both side by side from `lg`. The side
  panel has the state, the autosave status, Save version, Publish or Unpublish,
  the slug, the tags, Versions, and Delete.
- **ART-UI-003** Autosave runs 3 seconds after the last change, and at least
  every 30 seconds while the author types. It sends one request at a time. The
  status says "Saving", "Saved" with the time, or "Not saved" with Retry. The
  page blocks leaving while a change is not saved.
- **ART-UI-004** A conflict stops autosave and shows a dialog: "This Article
  changed in another tab or device", with Load the newer text and Copy my text.
  It never overwrites the other text. When an earlier autosave got no answer,
  read `get-mine` before the dialog: if the stored title, text, and tags are
  the ones that were sent, take its `revision` and continue.
- **ART-UI-005** For a published Article, Save version reads "Save version and
  update". A notice says "Readers see the last saved version" while the working
  copy differs, with Discard changes.
- **ART-UI-006** The Publish dialog has the slug, with the full URL under it,
  and "Allow replies". It proposes a slug from the title until the author sets
  one.
- **ART-UI-007** Changing the slug of a published Article warns that old links
  stop working.
- **ART-UI-008** Unpublish says that replies return with the next publish.
  Delete says that it cannot be undone, and asks for confirmation.
- **ART-UI-009** An image enters the text by the toolbar, paste, or drop. A
  placeholder shows while it uploads. The author writes the alt text. The
  editor shows "n of 25 images" and the code points used when above 90% of a
  limit.
- **ART-UI-010** Versions lists number, time, and title of up to 10 versions.
  A version opens rendered, with Restore. Restore asks first when the working
  copy has changes that are in no version.
- **ART-UI-011** Below Silver, `/articles` shows the upgrade prompt and the
  existing Articles with View, Unpublish, and Delete. The editor opens
  read-only.
- **ART-UI-012** The Article page shows "Updated <date>" when the newest version
  is later than the first publish. It shows Edit to its author.
