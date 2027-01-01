import assert from "node:assert/strict";
import test from "node:test";
import { articleEditPath, articlePath } from "./paths.ts";

test("an Article's address keeps the reply and the tab", () => {
  assert.equal(articlePath("ana", "first"), "/u/ana/articles/first");
  assert.equal(
    articlePath("ana", "first", "r1"),
    "/u/ana/articles/first/replies/r1",
  );
  assert.equal(
    articlePath("ana", "first", undefined, "quotes"),
    "/u/ana/articles/first?tab=quotes",
  );
  assert.equal(
    articlePath("ana", "கட்டுரை"),
    `/u/ana/articles/${encodeURIComponent("கட்டுரை")}`,
  );
  assert.equal(articleEditPath("abc"), "/articles/abc/edit");
});
