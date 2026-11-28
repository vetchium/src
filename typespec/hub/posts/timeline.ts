import type { PaginationKey } from "../../common/pagination.ts";
import { type Post, validatePage } from "./posts.ts";

export interface ListTimelineRequest {
  pagination_key?: PaginationKey;
  limit?: number;
}

export function normalizeListTimelineRequest(
  request: ListTimelineRequest,
): ListTimelineRequest {
  return { ...request };
}

export function validateListTimelineRequest(
  request: ListTimelineRequest,
): string[] {
  return validatePage(request.pagination_key, request.limit);
}

/**
 * A page can be short: removed posts and posts from regions that did not
 * answer are left out, so the list ends only when `next_pagination_key` is
 * absent (PST-TL-006).
 */
export interface ListTimelineResponse {
  posts: Post[];
  following_count: number;
  next_pagination_key?: PaginationKey;
}
