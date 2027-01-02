import type { ReportTarget } from "typespec/hub/moderation/moderation";
import type { Post } from "typespec/hub/posts/posts";
import type { AuthorReply, Reply } from "typespec/hub/posts/replies";

// What the signed-in user can report (MOD-UI-001). Each answers undefined for
// the viewer's own item and until the viewer is known.

export function postReportTarget(
  post: Pick<Post, "post_id" | "kind" | "owner">,
  viewer: string | undefined,
): ReportTarget | undefined {
  if (viewer === undefined || viewer === post.owner.handle) return undefined;
  return {
    type: post.kind === "article" ? "article" : "post",
    owner: post.owner.handle,
    post_id: post.post_id,
  };
}

export function replyReportTarget(
  reply: Pick<Reply, "reply_id" | "post_id" | "author_handle" | "state">,
  postOwner: string,
  viewer: string | undefined,
): ReportTarget | undefined {
  if (viewer === undefined || viewer === reply.author_handle) return undefined;
  if (reply.state !== "live") return undefined;
  return {
    type: "reply",
    owner: postOwner,
    post_id: reply.post_id,
    reply_id: reply.reply_id,
  };
}

/** A reply on the Replies tab of `author`'s profile. */
export function authorReplyReportTarget(
  reply: Pick<
    AuthorReply,
    "reply_id" | "post_id" | "post_owner_handle" | "state"
  >,
  author: string,
  viewer: string | undefined,
): ReportTarget | undefined {
  if (viewer === undefined || viewer === author) return undefined;
  if (reply.state !== "live") return undefined;
  return {
    type: "reply",
    owner: reply.post_owner_handle,
    post_id: reply.post_id,
    reply_id: reply.reply_id,
  };
}
