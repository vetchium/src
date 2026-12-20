import { randomUUID } from "node:crypto";
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import type { Post } from "typespec/hub/posts/posts";
import type { Reply } from "typespec/hub/posts/replies";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import { followSettled, HubFollowsAPI } from "../lib/hub-follows.ts";
import { newTabLink, openPostFromCard } from "../lib/hub-post-link.ts";
import {
  expectPost,
  expectReplies,
  expectReply,
  expectTimeline,
  HubPostsAPI,
  HubRepliesAPI,
  routeTestKeys,
} from "../lib/hub-posts.ts";
import { login } from "../lib/hub-signup.ts";
import { HUB_PORTAL } from "../lib/portals.ts";
import {
  chooseRegion,
  expect,
  type HubTestUser,
  test,
} from "../lib/region-ui.ts";

// Journey tests (ux.md, "Reachability"): each test starts on Home after
// sign-in and reaches Timeline through the sidebar. They cover replying to any
// reply from a post card and from the post page (PST-UI-024 to PST-UI-029).

async function signIn(page: Page, user: HubTestUser): Promise<void> {
  await routeTestKeys(page, user, /\/api\/hub\/posts\/reply$/);
  await page.goto(`${HUB_PORTAL}/login`);
  await chooseRegion(page, user.tenant);
  await page.getByLabel("Email address").fill(user.email);
  await page.getByLabel("Password", { exact: true }).fill(user.password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/`);
}

interface Session {
  user: HubTestUser;
  hub: HubAPI;
  token: string;
  keys: string[];
  posts: HubPostsAPI;
  replies: HubRepliesAPI;
  follows: HubFollowsAPI;
}

async function session(
  request: APIRequestContext,
  user: HubTestUser,
): Promise<Session> {
  const hub = new HubAPI(request, user.tenant);
  const token = await login(request, user.tenant, user.email, user.password);
  return {
    user,
    hub,
    token,
    keys: user.keys,
    posts: new HubPostsAPI(hub),
    replies: new HubRepliesAPI(hub),
    follows: new HubFollowsAPI(hub),
  };
}

async function upgrade(s: Session): Promise<void> {
  const key = hubIdempotencyKey();
  s.user.keys.push(key);
  const response = await s.hub.setSubscriptionPlan(
    { plan_oid: "hub-silver-tier", billing_interval: "month" },
    { token: s.token, idempotencyKey: key },
  );
  expect(response.status(), await response.text()).toBe(200);
}

async function createPost(s: Session, body: string): Promise<Post> {
  return expectPost(await s.posts.create({ body }, s), 201);
}

async function follow(reader: Session, author: Session): Promise<void> {
  const key = hubIdempotencyKey();
  reader.user.keys.push(key);
  await followSettled(reader.follows, reader.token, author.user.handle, key);
}

/** One reply written through the API; `answers` names the sub-reply it
 * answers. */
async function say(
  s: Session,
  post: Post,
  body: string,
  parent?: Reply,
  answers?: Reply,
): Promise<Reply> {
  const key = hubIdempotencyKey();
  s.user.keys.push(key);
  return expectReply(
    await s.replies.reply(
      {
        owner: post.owner.handle,
        post_id: post.post_id,
        body,
        ...(parent && { parent_reply_id: parent.reply_id }),
        ...(answers && { reply_to_reply_id: answers.reply_id }),
      },
      s.token,
      key,
    ),
    200,
  );
}

/** Waits until the viewer's Timeline API lists the post. */
async function awaitOnTimeline(reader: Session, post: Post): Promise<void> {
  await expect
    .poll(
      async () =>
        (
          await expectTimeline(
            await reader.posts.timeline({ limit: 50 }, reader.token),
          )
        ).posts.some((candidate) => candidate.post_id === post.post_id),
      { timeout: 30_000, intervals: [500] },
    )
    .toBe(true);
}

/** Waits until the post's reply count is this many, replies and sub-replies
 * together. The count worker applies it after the replies commit
 * (PST-RPL-014). */
async function awaitReplyCount(
  s: Session,
  post: Post,
  total: number,
): Promise<void> {
  await expect
    .poll(
      async () =>
        (
          await expectPost(
            await s.posts.get(
              { owner: post.owner.handle, post_id: post.post_id },
              s.token,
            ),
            200,
          )
        ).reply_count,
      { timeout: 30_000, intervals: [500] },
    )
    .toBe(total);
}

/** Waits until the post owner's tenant lists this many top-level replies and,
 * with `total`, counts that many replies in all. */
async function awaitTopReplies(
  s: Session,
  post: Post,
  count: number,
  total?: number,
): Promise<void> {
  await expect
    .poll(
      async () =>
        (
          await expectReplies(
            await s.replies.list(
              { owner: post.owner.handle, post_id: post.post_id },
              s.token,
            ),
          )
        ).replies.length,
      { timeout: 30_000, intervals: [500] },
    )
    .toBe(count);
  if (total !== undefined) await awaitReplyCount(s, post, total);
}

/** Waits until the post owner's tenant lists the sub-reply with these words. */
async function awaitSubReply(
  s: Session,
  post: Post,
  parent: Reply,
  body: string,
): Promise<Reply> {
  let found: Reply | undefined;
  await expect
    .poll(
      async () => {
        found = (
          await expectReplies(
            await s.replies.list(
              {
                owner: post.owner.handle,
                post_id: post.post_id,
                parent_reply_id: parent.reply_id,
              },
              s.token,
            ),
          )
        ).replies.find((reply) => reply.body === body);
        return found !== undefined;
      },
      { timeout: 30_000, intervals: [500] },
    )
    .toBe(true);
  return found!;
}

function navigation(page: Page, name: string): Locator {
  return page.getByRole("menuitem", { name: new RegExp(`(^| )${name}$`) });
}

async function openTimeline(page: Page): Promise<void> {
  await navigation(page, "Timeline").click();
  await expect(page).toHaveURL(`${HUB_PORTAL}/timeline`);
}

function postCard(page: Page, post: Post): Locator {
  return page.locator(".ant-card").filter({ hasText: post.body }).first();
}

function replyCard(page: Page, reply: Reply): Locator {
  return page.locator(`#reply-${reply.reply_id}`);
}

/** The Reply button of one reply, which sits before its sub-replies. */
function replyButton(reply: Locator): Locator {
  return reply.getByRole("button", { name: /^Reply to / }).first();
}

/** Writes in the reply form that is open under an item. */
async function answerInline(
  scope: Locator,
  context: string,
  words: string,
): Promise<void> {
  await expect(scope.getByText(context, { exact: true })).toBeVisible();
  await scope.getByRole("textbox", { name: context }).fill(words);
  await scope.getByRole("button", { name: "Reply", exact: true }).click();
}

test.describe.configure({ timeout: 120_000 });

test("from the Timeline a viewer replies inline to a reply and to a sub-reply, and to their own reply (PST-UI-024, PST-UI-025, PST-THR-012, PST-UI-026)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const a = await session(request, await hubUser("sgp"));
  const b = await session(request, await hubUser("sgp"));
  const viewer = await session(request, await hubUser("sgp"));
  await follow(viewer, owner);
  const post = await createPost(owner, `Thread post ${randomUUID()}`);
  const topA = await say(a, post, `Top A ${randomUUID()}`);
  const subB = await say(b, post, `Sub B ${randomUUID()}`, topA);
  await say(a, post, `Sub A ${randomUUID()}`, topA, subB);
  const ownerWords = `Owner words ${randomUUID()}`;
  const ownerReply = await say(owner, post, ownerWords);
  await awaitTopReplies(viewer, post, 2, 4);
  await awaitOnTimeline(viewer, post);
  await signIn(page, viewer.user);
  await openTimeline(page);

  // The card shows the newest replies with their 2 newest sub-replies, newest
  // first (PST-THR-012).
  const card = postCard(page, post);
  await expect(card.getByText(ownerWords)).toBeVisible();
  await expect(card.getByText(subB.body ?? "")).toBeVisible();
  await expect(card.getByText(/^Sub [AB] /)).toHaveText([/^Sub A /, /^Sub B /]);
  await expect(
    replyCard(page, ownerReply).getByText("Author", { exact: true }),
  ).toBeVisible();
  await expect(
    replyCard(page, topA).getByText("Author", { exact: true }),
  ).toHaveCount(0);
  // A sub-reply of the top-level reply itself names no one.
  await expect(replyCard(page, subB)).not.toContainText("Replying to");

  // Reply to a sub-reply, inline; the new reply names who it answers.
  const second = `Viewer to B ${randomUUID()}`;
  await replyButton(replyCard(page, subB)).click();
  await answerInline(
    replyCard(page, subB),
    `Replying to ${b.user.displayName}`,
    second,
  );
  const answered = card.getByText(second);
  await expect(answered).toBeVisible();
  await expect(
    card
      .locator(".ant-card")
      .filter({ hasText: second })
      .last()
      .getByText(`Replying to ${b.user.displayName}`, { exact: true }),
  ).toBeVisible();
  // The form closes once the reply is posted.
  await expect(replyCard(page, subB).getByRole("textbox")).toHaveCount(0);
  const stored = await awaitSubReply(viewer, post, topA, second);
  expect(stored.reply_to_handle).toBe(b.user.handle);

  // Reply to another user's top-level reply, inline.
  const first = `Viewer to A ${randomUUID()}`;
  await replyButton(replyCard(page, topA)).click();
  await answerInline(
    replyCard(page, topA),
    `Replying to ${a.user.displayName}`,
    first,
  );
  await expect(card.getByText(first)).toBeVisible();
  const mine = await awaitSubReply(viewer, post, topA, first);
  expect(mine.reply_to_handle).toBeUndefined();

  // Reply to the viewer's own reply: "Adding to your reply". The answer
  // names no one, because its author is its target's author (PST-UI-025).
  const third = `Viewer to self ${randomUUID()}`;
  const own = card.locator(".ant-card").filter({ hasText: second }).last();
  await own.getByRole("button", { name: /^Reply to / }).click();
  await answerInline(own, "Adding to your reply", third);
  const answer = card.locator(".ant-card").filter({ hasText: third }).last();
  await expect(answer).toBeVisible();
  await expect(answer.getByText(/^Replying to/)).toHaveCount(0);
});

test("the card previews 10 replies with 2 newest sub-replies and Load more replies opens the post page in a new tab (PST-THR-012)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const a = await session(request, await hubUser("sgp"));
  const viewer = await session(request, await hubUser("sgp"));
  await follow(viewer, owner);
  const post = await createPost(owner, `Many replies ${randomUUID()}`);
  const tops: Reply[] = [];
  for (let n = 1; n <= 12; n++) {
    tops.push(await say(a, post, `Reply ${n} ${randomUUID()}`));
  }
  const parent = tops[11]!;
  for (let n = 1; n <= 3; n++) {
    await say(a, post, `Under ${n} ${randomUUID()}`, parent);
  }
  await awaitTopReplies(viewer, post, 12, 15);
  await awaitOnTimeline(viewer, post);
  await signIn(page, viewer.user);
  await openTimeline(page);

  const card = postCard(page, post);
  const more = card.getByRole("link", {
    name: "Load more replies (opens in a new tab)",
  });
  await expect(async () => {
    await page.reload();
    await expect(more).toBeVisible({ timeout: 2_000 });
  }).toPass({ timeout: 30_000 });
  // The 10 newest replies show, newest first; the 2 oldest do not.
  await expect(card.getByText(/^Reply \d+ /)).toHaveText(
    Array.from(
      { length: 10 },
      (_, index) => new RegExp(`^Reply ${12 - index} `),
    ),
  );
  // The 2 newest sub-replies show, newest first.
  await expect(card.getByText(/^Under \d /)).toHaveText([
    /^Under 3 /,
    /^Under 2 /,
  ]);
  await expect(more).toHaveAttribute("target", "_blank");
  await expect(more).toHaveAttribute("rel", "opener");
  await expect(more).toHaveAttribute(
    "href",
    `/u/${owner.user.handle}/posts/${post.post_id}`,
  );
  const popup = page.context().waitForEvent("page");
  await more.click();
  const opened = await popup;
  await expect(opened).toHaveURL(
    `${HUB_PORTAL}/u/${owner.user.handle}/posts/${post.post_id}`,
  );
  // The new tab keeps the sign-in without "Remember me" and lists the
  // replies the card left out.
  await expect(opened.getByText(/^Reply 1 /)).toBeVisible();
  await opened.close();
});

test("a card whose 10 top-level replies have no sub-replies shows them all and no Load more replies (PST-THR-012)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const a = await session(request, await hubUser("sgp"));
  const viewer = await session(request, await hubUser("sgp"));
  await follow(viewer, owner);
  const post = await createPost(owner, `Ten replies ${randomUUID()}`);
  for (let n = 1; n <= 10; n++) {
    await say(a, post, `Reply ${n} ${randomUUID()}`);
  }
  await awaitTopReplies(viewer, post, 10, 10);
  await awaitOnTimeline(viewer, post);
  await signIn(page, viewer.user);
  await openTimeline(page);

  const card = postCard(page, post);
  await expect(card.getByText(/^Reply \d+ /)).toHaveCount(10);
  await expect(
    card.getByRole("link", { name: "Load more replies (opens in a new tab)" }),
  ).toHaveCount(0);
});

test("reply and sub-reply author names use a smaller font than the post author, on a card and on the post page (PST-UI-032)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const a = await session(request, await hubUser("sgp"));
  const viewer = await session(request, await hubUser("sgp"));
  await follow(viewer, owner);
  const post = await createPost(owner, `Font post ${randomUUID()}`);
  const top = await say(a, post, `Font top ${randomUUID()}`);
  const sub = await say(a, post, `Font sub ${randomUUID()}`, top);
  await awaitTopReplies(viewer, post, 1, 2);
  await awaitOnTimeline(viewer, post);
  await signIn(page, viewer.user);
  await openTimeline(page);

  const size = async (link: Locator): Promise<number> =>
    link
      .locator(".ant-typography")
      .first()
      .evaluate((node) => Number.parseFloat(getComputedStyle(node).fontSize));
  const nameIn = (scope: Locator, who: Session): Locator =>
    scope
      .getByRole("link", { name: who.user.displayName, exact: true })
      .first();
  const card = postCard(page, post);
  await expect(replyCard(page, sub)).toBeVisible();
  const postSize = await size(nameIn(card, owner));
  expect(await size(nameIn(replyCard(page, top), a))).toBeLessThan(postSize);
  expect(await size(nameIn(replyCard(page, sub), a))).toBeLessThan(postSize);

  await openPostFromCard(page, newTabLink(card));
  await expect(replyCard(page, sub)).toBeVisible();
  const pagePostSize = await size(
    nameIn(page.locator(".ant-card").first(), owner),
  );
  expect(await size(nameIn(replyCard(page, top), a))).toBeLessThan(
    pagePostSize,
  );
  expect(await size(nameIn(replyCard(page, sub), a))).toBeLessThan(
    pagePostSize,
  );
});

test("a card whose replies all fit shows no Load more replies (PST-THR-012)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const a = await session(request, await hubUser("sgp"));
  const viewer = await session(request, await hubUser("sgp"));
  await follow(viewer, owner);
  const post = await createPost(owner, `Few replies ${randomUUID()}`);
  const top = await say(a, post, `Reply 1 ${randomUUID()}`);
  await say(a, post, `Under 1 ${randomUUID()}`, top);
  await awaitTopReplies(viewer, post, 1, 2);
  await awaitOnTimeline(viewer, post);
  await signIn(page, viewer.user);
  await openTimeline(page);

  const card = postCard(page, post);
  await expect(card.getByText(/^Under 1 /)).toBeVisible();
  await expect(
    card.getByRole("link", { name: "Load more replies (opens in a new tab)" }),
  ).toHaveCount(0);
});

test("the owner replies from the card of a post with replies off, and another user sees the reason (PST-UI-009, PST-UI-027)", async ({
  page,
  browser,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const viewer = await session(request, await hubUser("sgp"));
  await follow(viewer, owner);
  const post = await createPost(owner, `Quiet post ${randomUUID()}`);
  expect(
    (
      await owner.posts.setReplies(
        { post_id: post.post_id, allow_replies: false },
        owner.token,
      )
    ).status(),
  ).toBe(200);
  await awaitOnTimeline(owner, post);
  await awaitOnTimeline(viewer, post);

  await signIn(page, owner.user);
  await openTimeline(page);
  const card = postCard(page, post);
  await expect(
    card.getByText("You turned off replies. Only you can reply."),
  ).toBeVisible();
  await expect(card.getByText("The author turned off replies")).toHaveCount(0);
  const icon = card.getByRole("button", { name: "Reply to this post" });
  await expect(icon).toBeEnabled();

  // The reply icon focuses the box, which grows into the form.
  await icon.click();
  const field = card.getByRole("textbox", { name: "Add to your post" });
  await expect(field).toBeFocused();
  const words = `Owner from card ${randomUUID()}`;
  await field.fill(words);
  await card.getByRole("button", { name: "Reply", exact: true }).click();
  await expect(card.getByText(words, { exact: true })).toBeVisible();
  // The box is one line again.
  await expect(
    card.getByRole("textbox", { name: "Add to your post" }),
  ).toHaveJSProperty("tagName", "INPUT");

  const other = await (await browser.newContext()).newPage();
  try {
    await signIn(other, viewer.user);
    await openTimeline(other);
    const seen = postCard(other, post);
    await expect(seen.getByText("The author turned off replies")).toBeVisible();
    await expect(
      seen.getByRole("button", { name: "Reply to this post" }),
    ).toBeDisabled();
    await expect(seen.getByRole("textbox")).toHaveCount(0);
  } finally {
    await other.context().close();
  }
});

test("the post page has the composer above the tabs, counts in the tabs, and the first 3 sub-replies (PST-UI-028, PST-UI-029)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const a = await session(request, await hubUser("sgp"));
  const viewer = await session(request, await hubUser("sgp"));
  await follow(viewer, owner);
  const post = await createPost(owner, `Page post ${randomUUID()}`);
  const top = await say(a, post, `Top ${randomUUID()}`);
  const subs: Reply[] = [];
  for (let n = 1; n <= 5; n++) {
    subs.push(await say(a, post, `Sub ${n}`, top));
  }
  await awaitTopReplies(viewer, post, 1, 6);
  await awaitOnTimeline(viewer, post);
  await signIn(page, viewer.user);
  await openTimeline(page);
  await openPostFromCard(page, newTabLink(postCard(page, post)));
  await expect(page).toHaveURL(
    `${HUB_PORTAL}/u/${owner.user.handle}/posts/${post.post_id}`,
  );

  const repliesTab = page.getByRole("tab", { name: /^Replies \(\d+\)$/ });
  await expect(repliesTab).toHaveText("Replies (6)");
  await expect(page.getByRole("tab", { name: "Quotes (0)" })).toBeVisible();
  const field = await page.locator("#reply-body-post").boundingBox();
  const tabs = await repliesTab.boundingBox();
  expect(field!.y).toBeLessThan(tabs!.y);

  const shown = page.getByText(/^Sub \d$/);
  await expect(shown).toHaveCount(3);
  await page.getByRole("button", { name: "Show 2 more replies" }).click();
  await expect(shown).toHaveCount(5);

  // A reply's time opens its reply link.
  await replyCard(page, top)
    .getByRole("link", { name: /ago|now|second|minute/ })
    .first()
    .click();
  await expect(page).toHaveURL(
    `${HUB_PORTAL}/u/${owner.user.handle}/posts/${post.post_id}/replies/${top.reply_id}`,
  );
});

test("on the post page a viewer replies to a sub-reply inline (PST-UI-024, PST-UI-025)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const a = await session(request, await hubUser("sgp"));
  const viewer = await session(request, await hubUser("sgp"));
  await follow(viewer, owner);
  const post = await createPost(owner, `Page reply ${randomUUID()}`);
  const top = await say(a, post, `Top ${randomUUID()}`);
  const sub = await say(a, post, `Sub ${randomUUID()}`, top);
  await awaitTopReplies(viewer, post, 1, 2);
  await awaitOnTimeline(viewer, post);
  await signIn(page, viewer.user);
  await openTimeline(page);
  await openPostFromCard(page, newTabLink(postCard(page, post)));

  const words = `On the page ${randomUUID()}`;
  await replyButton(replyCard(page, sub)).click();
  await answerInline(
    replyCard(page, sub),
    `Replying to ${a.user.displayName}`,
    words,
  );
  const added = page.locator(".ant-card").filter({ hasText: words }).last();
  await expect(added).toBeVisible();
  await expect(
    added.getByText(`Replying to ${a.user.displayName}`, { exact: true }),
  ).toBeVisible();
});

test("a reply to a sub-reply shows at once on the card and on the post page (PST-UI-030)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const a = await session(request, await hubUser("sgp"));
  const viewer = await session(request, await hubUser("sgp"));
  await follow(viewer, owner);
  const post = await createPost(owner, `Show at once ${randomUUID()}`);
  const top = await say(a, post, `Top ${randomUUID()}`);
  const subs: Reply[] = [];
  for (let n = 1; n <= 4; n++) {
    subs.push(await say(a, post, `Sub ${n} ${randomUUID()}`, top));
  }
  await awaitTopReplies(viewer, post, 1, 5);
  await awaitOnTimeline(viewer, post);
  await signIn(page, viewer.user);
  await openTimeline(page);

  // The card lists the 2 newest sub-replies only and stays that way.
  const card = postCard(page, post);
  await expect(card.getByText(subs[3]!.body ?? "")).toBeVisible();
  await expect(card.getByText(subs[2]!.body ?? "")).toBeVisible();
  await expect(card.getByText(subs[1]!.body ?? "")).toHaveCount(0);
  const onCard = `Viewer on card ${randomUUID()}`;
  await replyButton(replyCard(page, subs[3]!)).click();
  await answerInline(
    replyCard(page, subs[3]!),
    `Replying to ${a.user.displayName}`,
    onCard,
  );
  const shownOnCard = card.locator(".ant-card").filter({ hasText: onCard });
  await expect(shownOnCard.last()).toBeVisible();
  await expect(
    shownOnCard
      .last()
      .getByText(`Replying to ${a.user.displayName}`, { exact: true }),
  ).toBeVisible();
  await expect(card.getByText(subs[1]!.body ?? "")).toHaveCount(0);
  // The card holds the reply once the lists reload, too.
  await expect(card.getByText(onCard, { exact: true })).toHaveCount(1);
  await openPostFromCard(page, newTabLink(card));

  // The post page lists 3 sub-replies; the reply to the second shows after
  // them without opening the list of all.
  await expect(page.getByText(/^Sub \d /)).toHaveCount(3);
  const onPage = `Viewer on page ${randomUUID()}`;
  await replyButton(replyCard(page, subs[1]!)).click();
  await answerInline(
    replyCard(page, subs[1]!),
    `Replying to ${a.user.displayName}`,
    onPage,
  );
  const shownOnPage = page.locator(".ant-card").filter({ hasText: onPage });
  await expect(shownOnPage.last()).toBeVisible();
  await expect(
    shownOnPage
      .last()
      .getByText(`Replying to ${a.user.displayName}`, { exact: true }),
  ).toBeVisible();
  await expect(page.getByText(/^Sub \d /)).toHaveCount(3);
  // Opening the full list keeps the reply once.
  await page.getByRole("button", { name: /^Show \d+ more repl/ }).click();
  await expect(page.getByText(/^Sub \d /)).toHaveCount(4);
  await expect(page.getByText(onPage, { exact: true })).toHaveCount(1);
});

test("the post page composer tells of the reply and links to it (PST-UI-030)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const viewer = await session(request, await hubUser("sgp"));
  await follow(viewer, owner);
  const post = await createPost(owner, `Composer post ${randomUUID()}`);
  await awaitOnTimeline(viewer, post);
  await signIn(page, viewer.user);
  await openTimeline(page);
  await openPostFromCard(page, newTabLink(postCard(page, post)));
  // The card's reply box has the same name, and the Timeline stays on screen
  // while the post page loads; fill only once the post page's tabs show.
  await expect(page.getByRole("tab", { name: /^Replies/ })).toBeVisible();

  const field = page.getByRole("textbox", {
    name: `Reply to ${owner.user.displayName}`,
  });
  const words = `From the composer ${randomUUID()}`;
  const send = page
    .locator("form")
    .filter({ has: field })
    .getByRole("button", { name: "Reply" });
  await field.fill(words);
  await expect(send).toBeEnabled();
  await send.click();
  await expect(page.getByText("Reply posted")).toBeVisible();
  await expect(page.getByText(words, { exact: true })).toBeVisible();
  await page.getByRole("link", { name: "View it" }).click();
  await expect(page).toHaveURL(
    new RegExp(`/u/${owner.user.handle}/posts/${post.post_id}/replies/`),
  );
});

test("a card's reply box grows on a key press, not on focus, and shrinks when empty focus leaves (PST-UI-027)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const viewer = await session(request, await hubUser("sgp"));
  await follow(viewer, owner);
  const post = await createPost(owner, `Keyboard post ${randomUUID()}`);
  await awaitOnTimeline(viewer, post);
  await signIn(page, viewer.user);
  await openTimeline(page);

  const card = postCard(page, post);
  const name = `Reply to ${owner.user.displayName}`;
  const box = card.getByRole("textbox", { name });
  await box.focus();
  await expect(box).toBeFocused();
  await expect(box).toHaveJSProperty("tagName", "INPUT");
  await page.keyboard.press("Tab");
  await expect(box).toHaveJSProperty("tagName", "INPUT");

  // A letter opens the form and is the first letter of the reply.
  await box.focus();
  await page.keyboard.type("Hi there");
  const open = card.getByRole("textbox", { name });
  await expect(open).toHaveJSProperty("tagName", "TEXTAREA");
  await expect(open).toHaveValue("Hi there");

  // Leaving a form with words keeps it; leaving an empty one shrinks it.
  await open.press("Tab");
  await open.press("Tab");
  await expect(open).toHaveJSProperty("tagName", "TEXTAREA");
  await open.fill("");
  await open.focus();
  await open.press("Tab");
  await page.keyboard.press("Tab");
  await expect(card.getByRole("textbox", { name })).toHaveJSProperty(
    "tagName",
    "INPUT",
  );
});

test("an answer to the viewer's sub-reply reads Replying to you (PST-UI-025)", async ({
  page,
  request,
  hubUser,
}) => {
  const owner = await session(request, await hubUser("sgp"));
  await upgrade(owner);
  const a = await session(request, await hubUser("sgp"));
  const viewer = await session(request, await hubUser("sgp"));
  await follow(viewer, owner);
  const post = await createPost(owner, `You post ${randomUUID()}`);
  const top = await say(a, post, `Top ${randomUUID()}`);
  const mine = await say(viewer, post, `Mine ${randomUUID()}`, top);
  const answer = await say(a, post, `Answer ${randomUUID()}`, top, mine);
  await awaitSubReply(viewer, post, top, answer.body ?? "");
  await awaitReplyCount(viewer, post, 3);
  await awaitOnTimeline(viewer, post);
  await signIn(page, viewer.user);
  await openTimeline(page);
  await openPostFromCard(page, newTabLink(postCard(page, post)));
  await expect(page).toHaveURL(
    `${HUB_PORTAL}/u/${owner.user.handle}/posts/${post.post_id}`,
  );

  const answered = replyCard(page, answer);
  await expect(answered.getByText(answer.body ?? "")).toBeVisible();
  await expect(
    answered.getByText("Replying to you", { exact: true }),
  ).toBeVisible();
  await expect(replyCard(page, mine).getByText(/^Replying to /)).toHaveCount(0);
});
