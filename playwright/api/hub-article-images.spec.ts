import { randomUUID } from "node:crypto";
import type { APIRequestContext } from "@playwright/test";
import { MaxImageBytes } from "typespec/hub/articles/articles";
import { IdempotencyKeyConflictError } from "typespec/problem/common";
import { ValidationFailedError } from "typespec/problem/details";
import {
  HubArticleImageInvalidError,
  HubArticleImageLimitReachedError,
  HubArticleImageTooLargeError,
} from "typespec/problem/hub/articles";
import {
  ageUnusedHubArticleImage,
  hubArticleImageRows,
  insertUnusedHubArticleImages,
} from "../lib/admin-db.ts";
import { expect, test } from "../lib/admin-fixtures.ts";
import { HubAPI } from "../lib/hub-api.ts";
import {
  expectArticle,
  expectImage,
  expectMyArticle,
  expectStatus,
  expectVersion,
  HubArticlesAPI,
} from "../lib/hub-articles.ts";
import { Cast, expectProblem } from "../lib/hub-posts.ts";
import { makePNG } from "../lib/profile-picture-fixture.ts";

function articles(request: APIRequestContext, tenant: "sgp" | "usa1") {
  return new HubArticlesAPI(new HubAPI(request, tenant));
}

test("an image is read through its signed URL in both regions and deleted once no text names it", async ({
  request,
}) => {
  // The job runs every 10 s in CI and deletes a minute after it queues.
  test.setTimeout(150_000);
  const cast = new Cast(request);
  const sgp = articles(request, "sgp");
  const usa = articles(request, "usa1");
  try {
    const author = await cast.silver("sgp");
    const reader = await cast.user("usa1");
    const key = cast.key(author);
    const picture = makePNG(32, 24);
    const options = { token: author.token, idempotencyKey: key };
    const image = await expectImage(
      await sgp.upload("image/png", picture, options),
    );
    expect(image).toMatchObject({ width: 32, height: 24 });
    expect(new URL(image.url).host).toBe("media.sgp.localhost");
    expect(
      (await expectImage(await sgp.upload("image/png", picture, options)))
        .image_id,
    ).toBe(image.image_id);
    await expectProblem(
      await sgp.upload("image/png", makePNG(40, 24), options),
      409,
      IdempotencyKeyConflictError.type,
    );
    const direct = await request.get(image.url);
    expect(direct.status()).toBe(200);
    expect(direct.headers()["content-type"]).toBe("image/png");

    const text = `Look:\n\n![a picture](article-image:${image.image_id})`;
    const draft = await expectMyArticle(await sgp.create({}, author), 201);
    const id = draft.article_id;
    const autosaved = await expectStatus(
      await sgp.autosave(
        { article_id: id, revision: 1, title: "Pictured", body: text },
        author.token,
      ),
    );
    const mine = await expectMyArticle(
      await sgp.getMine({ article_id: id }, author.token),
    );
    expect(mine.images.map((i) => i.image_id)).toEqual([image.image_id]);
    // A named image does not age.
    expect(ageUnusedHubArticleImage(image.image_id, "sgp")).toBe(false);

    const slug = `slug-${randomUUID()}`;
    await expectStatus(
      await sgp.setSlug({ article_id: id, slug }, author.token),
    );
    const published = await expectStatus(
      await sgp.publish(
        { article_id: id, revision: autosaved.revision },
        author.token,
      ),
    );
    const read = await expectArticle(
      await usa.get({ owner: author.handle, slug }, reader.token),
    );
    expect(read.images.map((i) => i.image_id)).toEqual([image.image_id]);
    expect(read.post.article?.images.map((i) => i.image_id)).toEqual([
      image.image_id,
    ]);
    expect((await request.get(read.images[0]?.url ?? "")).status()).toBe(200);

    // The image leaves the working copy and then the newest version.
    const without = await expectStatus(
      await sgp.autosave(
        {
          article_id: id,
          revision: published.revision,
          title: "Pictured",
          body: "No picture.",
        },
        author.token,
      ),
    );
    expect(ageUnusedHubArticleImage(image.image_id, "sgp")).toBe(false);
    await expectStatus(
      await sgp.saveVersion(
        { article_id: id, revision: without.revision },
        author,
      ),
    );
    expect(ageUnusedHubArticleImage(image.image_id, "sgp")).toBe(true);
    await expect
      .poll(() => hubArticleImageRows(image.image_id, "sgp"), {
        timeout: 100_000,
        intervals: [500],
      })
      .toBe(0);
    await expect
      .poll(async () => (await request.get(image.url)).status(), {
        timeout: 30_000,
        intervals: [500],
      })
      .toBe(404);
    // An old version can still name a deleted image (ART-IMG-005).
    const old = await expectVersion(
      await sgp.getVersion({ article_id: id, version: 1 }, author.token),
    );
    expect(old.body).toBe(text);
    expect(old.images).toEqual([]);
  } finally {
    cast.cleanup();
  }
});

test("upload refuses a large, unreadable, small, or wrongly typed image and a missing key", async ({
  request,
}) => {
  const cast = new Cast(request);
  const api = articles(request, "sgp");
  try {
    const author = await cast.silver("sgp");
    const options = () => ({
      token: author.token,
      idempotencyKey: cast.key(author),
    });
    await expectProblem(
      await api.upload("image/png", Buffer.alloc(MaxImageBytes + 1), options()),
      413,
      HubArticleImageTooLargeError.type,
    );
    for (const body of [Buffer.from("not an image"), makePNG(8, 8)]) {
      await expectProblem(
        await api.upload("image/png", body, options()),
        422,
        HubArticleImageInvalidError.type,
      );
    }
    await expectProblem(
      await api.upload("image/gif", makePNG(32, 32), options()),
      422,
      HubArticleImageInvalidError.type,
    );
    await expectProblem(
      await api.upload("image/png", makePNG(32, 32), { token: author.token }),
      400,
      ValidationFailedError.type,
    );
    insertUnusedHubArticleImages(author.did, "sgp", 50);
    await expectProblem(
      await api.upload("image/png", makePNG(32, 32), options()),
      429,
      HubArticleImageLimitReachedError.type,
    );
  } finally {
    cast.cleanup();
  }
});
