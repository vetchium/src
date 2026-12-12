import type { Post } from "typespec/hub/posts/posts";

/** What a reply item and its form need to know about the post and the viewer. */
export interface ReplyContext {
  owner: string;
  postID: string;
  /** The post owner's permanent handle, for the Author tag (PST-UI-026). */
  postOwnerHandle: string;
  /** The handle of the signed-in user. */
  viewer: string | undefined;
  isPostOwner: boolean;
  /** False for everyone but the post owner when replies are off (PST-UI-009). */
  canReply: boolean;
  /** The post owner blocked the viewer: no replying, no editing (PST-UI-012). */
  blockedByOwner: boolean;
  /** The reply a link names; the thread scrolls to it and highlights it. */
  focusID?: string;
  /** The parent of the focused reply, or `null` when it is top-level. */
  focusParent?: string | null;
}

export function replyContextOf(
  post: Post,
  viewer: string | undefined,
): ReplyContext {
  const isPostOwner = viewer !== undefined && viewer === post.owner.handle;
  return {
    owner: post.owner.handle,
    postID: post.post_id,
    postOwnerHandle: post.owner.handle,
    viewer,
    isPostOwner,
    canReply: post.allow_replies || isPostOwner,
    blockedByOwner: post.blocked_by_owner,
  };
}

export function replyLinkPath(ctx: ReplyContext, replyID: string): string {
  return `/u/${ctx.owner}/posts/${ctx.postID}/replies/${replyID}`;
}
