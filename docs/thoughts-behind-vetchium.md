# Thoughts behind Vetchium

## About this document

This document records the decisions behind Vetchium. Each entry gives a
decision and a summary of the reasons.

- **Readers:** users, Orgs, partners, and contributors.
- **Updates:** we add an entry when we make a decision. We will share the
  document before launch.
- **Location:** `docs/` in the source repository. Coding agents read it only
  when a task names it.

## Data sovereignty

Each Hub user and each Org selects one **primary country** at signup. This is
the **data country** of the account. Vetchium maps that country to a **tenant**.
A tenant is one separate installation of Vetchium in one place. Vetchium stores
the data of the account in that tenant. Other tenants read the data only to show
it to a signed-in viewer.

Reasons:

- Users and Orgs must know which laws apply to their data.
- One global database is one point of failure and one target for attacks.

Not built yet: signup, sign-in, and Opening search still ask for a tenant, and
the data of each country has no number of its own. The technical design is in
[`shard-design/README.md`](shard-design/README.md).

```mermaid
flowchart TB
  portals["Hub and Orgs portals: one global static website"]
  subgraph tenants["Tenants: one stack each"]
    sgp["Singapore (sgp)<br/>PostgreSQL database<br/>Private file storage<br/>APIs and workers<br/>Admin portal"]
    usa1["USA (usa1)<br/>PostgreSQL database<br/>Private file storage<br/>APIs and workers<br/>Admin portal"]
    deu["Germany (deu)<br/>PostgreSQL database<br/>Private file storage<br/>APIs and workers<br/>Admin portal"]
    ind1["India (ind1)<br/>PostgreSQL database<br/>Private file storage<br/>APIs and workers<br/>Admin portal"]
  end
  directory["Global directory<br/>Account ID, handle, alias, Org domains, email hash<br/>Which tenant holds the account<br/>No passwords, profiles, or hiring data"]
  portals -->|"After sign-in, the browser calls the user's tenant"| tenants
  tenants ---|"Encrypted mesh: each call proves its tenant"| directory
```

The portals keep no user data. Each tenant has its own stack. The directory
keeps only the data that routing needs.

### Rules

- Each tenant has its own database, file storage, APIs, workers, and Admin
  portal. Tenants do not share databases, buckets, or networks.
- Tenants share one key. It makes the hash of the account email, so that one
  email address gives the same hash in every tenant.
- A user selects only the primary country. If that country has several tenants,
  the user also selects the location, at signup only.
- Sign-in does not ask for a country or a tenant, except when the global
  directory does not answer. The browser sends the email
  address, or the domain of the Org, to one tenant. That tenant finds the home
  tenant in the global directory and does not keep the address. The browser then
  sends the password only to the home tenant. For an address without an account,
  it goes to a tenant that refuses it and does not keep it.
- One tenant can hold several countries. For example, data of France is stored
  in Germany today. The signup page shows where the data is stored.
- The data of each country in a tenant will have its own number, so that it can
  be found and moved separately.
- Vetchium can later decide to move a country to a different tenant. An example
  is a country that requires its data inside its borders. The admins of both
  tenants do this together. The procedure is not designed yet.
- The backups of a tenant stay in the country where the tenant is.
- The browser sends signup data only after the user submits the form. It sends
  the data only to the user's tenant.
- After sign-in, the browser connects only to the user's home tenant. Exception:
  pictures, logos, and offer letters come from the tenant of their owner, with a
  signed link.
- A search for Openings asks all tenants, because an Org in one country can
  offer work in another country. The search does not send the user's identity. A
  search for the best match with the user's ideal job sends the text of that
  ideal job. The Openings stay in the Org's tenant. Other tenants keep search
  results for a few minutes only.
- The global directory keeps the account ID, the handle, the alias, the Org
  domains, and the tenant that holds the account. It also keeps a keyed hash of
  the account email. The hash does not show the address.
- The global directory does not keep passwords, email addresses, profiles,
  subscriptions, or hiring data.
- Tenants connect over the internet with encrypted connections. Each side shows
  a certificate on each call.
- Before a tenant sends a profile or a post to another tenant, it makes sure
  that the other tenant is the viewer's home tenant. It sends only the fields
  that the viewer can see.
- The author's home tenant keeps posts, replies, and quotes. Exception: the
  tenant of the post owner keeps a copy of each reply, so that the conversation
  loads fast. An edit or a removal of the reply also changes the copy.
- No CDN keeps post text. A removed post has no text in any tenant.
- The home tenant keeps pictures and documents in private storage. A viewer
  gets a signed link for one file. The link expires after a short time.
- Each record has one owner tenant. That tenant applies the rules for the
  record.
- An application goes to the home tenant of the hiring Org, because the Org runs
  the hiring process. If that is a different tenant, the application leaves the
  applicant's home tenant. The Org's tenant also keeps the interviews and the
  offers.
- The admins of the author's tenant will do takedowns of content. This is not
  built yet.

### Where each type of data is

| Data | Stored in |
| --- | --- |
| Profile, settings, sign-in details | The user's home tenant |
| Posts and quotes | The author's home tenant |
| Replies | The author's home tenant, with a copy in the post owner's home tenant |
| The order of the replies on a post | The post owner's home tenant |
| Org account, Org users, Openings | The Org's home tenant |
| Applications, interviews, offers | The hiring Org's home tenant, which can be different from the applicant's home tenant |
| Pictures, logos, offer letters | Private storage in the owner's home tenant |
| Account ID, handle, alias, Org domains, tenant of the account, email hash | The global directory |

## Replies

Decision: a reply is part of the conversation of its post. A reply does not
give its author reach.

### Problems on other networks

Users of large social and professional networks report these problems:

- Bots and AI tools write many replies.
- Users write short, empty comments to get attention.
- Feeds show a reply without its post. This causes attacks on the author
  (pile-ons).
- The author has little control of the replies on a post.

Cause: on these networks, a reply gives its author reach. Thus users and tools
write replies to grow their audience.

### Decisions

Not built yet: the lock of a post, limits on quotes, the detach of a quoted
post, and mentions.

1. The post author controls the replies. The author sets who can reply. The
   author can hide a reply and can lock the post.
2. Feeds do not show replies. A feed does not show "X replied" or "X
   commented" items.
3. The number of replies does not change the rank of a post.
4. Replies show in time order. No paid plan changes the position of a reply.
5. To start a new conversation, a user quotes the post. The quote is a post of
   that user. The quoted author can limit quotes and can detach the post from
   a quote.
6. Each reply has its own link. The Replies tab on the author's profile shows
   the reply. The author's home tenant keeps the reply text.
7. Tools and integrations cannot reply to a post. Exception: the post author
   mentions the tool. Rate limits apply from launch.

### Alternative that we rejected

We examined replies as separate posts. That design has these problems:

- Feeds show replies. This causes the problems above.
- One conversation goes across many tenants.
- The post author cannot control replies below other replies.
