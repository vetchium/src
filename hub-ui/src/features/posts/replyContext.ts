import type { Post } from "typespec/hub/posts/posts";

/** What a reply item and its form need to know about the post and the viewer. */
export interface ReplyContext {
  /** The post owner's permanent handle; the Author tag takes it (PST-UI-026). */
  owner: string;
  postID: string;
  /** The handle of the signed-in user. */
  viewer: string | undefined;
  isPostOwner: boolean;
  /** The post is an Article, which the reply box names. */
  onArticle: boolean;
  /** False for everyone but the post owner when replies are off (PST-UI-009),
   * and for everyone while Vetchium hides the post. */
  canReply: boolean;
  /** Vetchium hides the post, which only its author sees (MOD-PST-006). */
  postHidden: boolean;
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
    viewer,
    isPostOwner,
    onArticle: post.kind === "article",
    canReply:
      post.moderation === undefined && (post.allow_replies || isPostOwner),
    postHidden: post.moderation !== undefined,
    blockedByOwner: post.blocked_by_owner,
  };
}

export function replyLinkPath(ctx: ReplyContext, replyID: string): string {
  return `/u/${ctx.owner}/posts/${ctx.postID}/replies/${replyID}`;
}
