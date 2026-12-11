import { isProfileAddress, type ProfileAddress } from "../profile/public.ts";
import { isPostID, type PostID } from "./posts.ts";

export interface RepeatPostRequest {
  /** The owner may be an alias (PST-RPT-003). */
  owner: ProfileAddress;
  post_id: PostID;
}

export function normalizeRepeatPostRequest(
  request: RepeatPostRequest,
): RepeatPostRequest {
  return { ...request, owner: request.owner.trim() };
}

export function validateRepeatPostRequest(
  request: RepeatPostRequest,
): string[] {
  const fields: string[] = [];
  if (!isProfileAddress(request.owner)) fields.push("owner");
  if (!isPostID(request.post_id)) fields.push("post_id");
  return fields;
}

export interface RepeatPostResponse {
  /** The ID of the Repeat row in the repeater's tenant (PST-RPT-004). */
  repeat_post_id: PostID;
}

export interface UndoRepeatRequest {
  /** The ID of the original post (PST-RPT-005). */
  post_id: PostID;
}

export function validateUndoRepeatRequest(
  request: UndoRepeatRequest,
): string[] {
  return isPostID(request.post_id) ? [] : ["post_id"];
}
