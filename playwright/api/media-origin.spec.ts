import type { Page } from "@playwright/test";
import { expect, test } from "../lib/admin-fixtures.ts";
import { deleteOrgVerificationRecord } from "../lib/dev-dns.ts";
import { HubAPI } from "../lib/hub-api.ts";
import { expectImage, HubArticlesAPI } from "../lib/hub-articles.ts";
import { Cast } from "../lib/hub-posts.ts";
import { makePNG } from "../lib/logo-fixtures.ts";
import {
  cleanupOrg,
  loginOrg,
  OrgsAPI,
  orgInfo,
  signupOrg,
} from "../lib/orgs-api.ts";

// A tenant's media origin serves only signed GET and HEAD reads of one opaque
// object; every other request stops at the edge or fails S3 authentication.
async function withSignedLogo(
  request: Page["request"],
  body: (url: URL) => Promise<void>,
): Promise<void> {
  const api = new OrgsAPI(request);
  const org = await signupOrg(api);
  try {
    const owner = await loginOrg(api, org);
    expect(
      (
        await api.setSubscriptionPlan(owner, {
          plan_oid: "org-silver-tier",
          billing_interval: "month",
        })
      ).status(),
    ).toBe(200);
    expect(
      (await api.uploadLogo(owner, "image/png", makePNG(200, 200))).status(),
    ).toBe(204);
    const logo = (await orgInfo(api, owner)).logo_url;
    expect(logo).toBeDefined();
    await body(new URL(logo ?? ""));
  } finally {
    await deleteOrgVerificationRecord(org.domain);
    cleanupOrg(org.domain);
  }
}

test("a signed media read carries the media origin's response headers", async ({
  request,
}) => {
  await withSignedLogo(request, async (url) => {
    const read = await fetch(url);
    expect(read.status).toBe(200);
    expect(read.headers.get("content-type")).toBe("image/png");
    expect(read.headers.get("x-content-type-options")).toBe("nosniff");
    expect(read.headers.get("referrer-policy")).toBe("no-referrer");
    expect(read.headers.get("cache-control")).toBe("private, no-store");
    expect(read.headers.get("server") ?? "").not.toMatch(/seaweed/i);
  });
});

test("the media origin ignores a request Authorization header", async ({
  request,
}) => {
  await withSignedLogo(request, async (url) => {
    const read = await fetch(url, {
      headers: {
        Authorization:
          "AWS4-HMAC-SHA256 Credential=unknown/20260101/us-east-1/s3/aws4_request, SignedHeaders=host, Signature=00",
      },
    });
    expect(read.status).toBe(200);
  });
});

test("the media origin refuses mutation, listing, and unsigned or tampered reads", async ({
  request,
}) => {
  await withSignedLogo(request, async (url) => {
    for (const method of ["PUT", "POST", "DELETE", "PATCH"]) {
      const response = await fetch(url, { method, body: "replacement" });
      expect(response.status, method).toBeGreaterThanOrEqual(400);
    }

    const bucket = url.pathname.split("/")[1] ?? "";
    for (const listing of [
      `/${bucket}/`,
      `/${bucket}?list-type=2`,
      "/",
      `/${bucket}${url.pathname.slice(bucket.length + 1)}/extra`,
    ]) {
      const response = await fetch(new URL(listing, url.origin));
      expect(response.status, listing).toBe(404);
    }

    const unsigned = await fetch(new URL(url.pathname, url.origin));
    expect(unsigned.status).toBe(403);

    const tampered = new URL(url);
    const signature = tampered.searchParams.get("X-Amz-Signature") ?? "";
    tampered.searchParams.set(
      "X-Amz-Signature",
      `${signature.slice(0, -1)}${signature.endsWith("0") ? "1" : "0"}`,
    );
    expect((await fetch(tampered)).status).toBe(403);

    // The refused requests changed nothing.
    const after = await fetch(url);
    expect(after.status).toBe(200);
    expect(Buffer.from(await after.arrayBuffer()).subarray(0, 4)).toEqual(
      Buffer.from([137, 80, 78, 71]),
    );
  });
});

test("the media origin serves an Article image only through its signed URL", async ({
  request,
}) => {
  const cast = new Cast(request);
  const articles = new HubArticlesAPI(new HubAPI(request, "sgp"));
  try {
    const author = await cast.silver("sgp");
    const image = await expectImage(
      await articles.upload("image/png", makePNG(32, 32), {
        token: author.token,
        idempotencyKey: cast.key(author),
      }),
    );
    const url = new URL(image.url);
    const bucket = url.pathname.split("/")[1] ?? "";
    expect(bucket).toBe("hub-article-images");
    const read = await fetch(url);
    expect(read.status).toBe(200);
    expect(read.headers.get("x-content-type-options")).toBe("nosniff");
    expect((await fetch(new URL(url.pathname, url.origin))).status).toBe(403);
    for (const listing of [`/${bucket}/`, `/${bucket}?list-type=2`]) {
      expect((await fetch(new URL(listing, url.origin))).status).toBe(404);
    }
    for (const method of ["PUT", "DELETE"]) {
      const response = await fetch(url, { method, body: "replacement" });
      expect(response.status, method).toBeGreaterThanOrEqual(400);
    }
    expect((await fetch(url)).status).toBe(200);
  } finally {
    cast.cleanup();
  }
});
