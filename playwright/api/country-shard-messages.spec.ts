import { accountCountryShardID } from "../lib/admin-db.ts";
import { expect, test } from "../lib/admin-fixtures.ts";
import { HubAPI } from "../lib/hub-api.ts";
import { followSettled, HubFollowsAPI } from "../lib/hub-follows.ts";
import {
  Cast,
  expectPost,
  expectReply,
  expectTimeline,
  HubPostsAPI,
  HubQuotesAPI,
  HubRepeatsAPI,
  HubRepliesAPI,
} from "../lib/hub-posts.ts";

// Messages between two countries of one tenant run the commands and events
// that two tenants use (CS-MSG-005). Two tenants are covered by the "cross
// region" scenarios of the follow, reply, quote, and repeat specs.
test("follow, reply, quote, and repeat between two countries of one tenant", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const author = await cast.silver("sgp", "Author");
    const reader = await cast.silver("sgp", "Reader");
    const number = (did: string) => accountCountryShardID("sgp", "hub", did);
    expect(number(author.did)).not.toBe(number(reader.did));
    const hub = new HubAPI(request, "sgp");
    const posts = new HubPostsAPI(hub);

    await followSettled(
      new HubFollowsAPI(hub),
      reader.token,
      author.handle,
      cast.key(reader),
    );
    const post = await expectPost(
      await posts.create({ body: "The post" }, author),
      201,
    );
    const timeline = async () =>
      (await expectTimeline(await posts.timeline({}, reader.token))).posts.map(
        (item) => item.post_id,
      );
    await expect.poll(timeline).toContain(post.post_id);

    await expectReply(
      await new HubRepliesAPI(hub).reply(
        { owner: author.handle, post_id: post.post_id, body: "A reply" },
        reader.token,
        cast.key(reader),
      ),
      200,
    );
    const quote = await new HubQuotesAPI(hub).create(
      {
        body: "A quote",
        target: {
          type: "timeline_post",
          owner: author.handle,
          post_id: post.post_id,
        },
      },
      reader,
    );
    expect(quote.status(), await quote.text()).toBe(201);
    const repeat = await new HubRepeatsAPI(hub).repeat(
      { owner: author.handle, post_id: post.post_id },
      reader,
    );
    expect(repeat.status(), await repeat.text()).toBe(201);

    const counts = async () => {
      const read = await expectPost(
        await posts.get(
          { owner: author.handle, post_id: post.post_id },
          author.token,
        ),
        200,
      );
      return [read.reply_count, read.quote_count, read.repeat_count];
    };
    await expect.poll(counts, { timeout: 30_000 }).toEqual([1, 1, 1]);
  } finally {
    cast.cleanup();
  }
});
