import type { MeshPost } from "../posts/mesh.ts";
import {
  type HubHandle,
  type HubUserDID,
  isHubHandle,
  isHubUserDID,
} from "../types.ts";
import { type ArticleImage, isSlug } from "./articles.ts";

export interface MeshGetArticleRequest {
  owner_hub_user_did: HubUserDID;
  viewer_hub_user_did: HubUserDID;
  viewer_handle: HubHandle;
  slug: string;
}

export function validateMeshGetArticleRequest(
  request: MeshGetArticleRequest,
): string[] {
  const fields: string[] = [];
  if (!isHubUserDID(request.owner_hub_user_did))
    fields.push("owner_hub_user_did");
  if (!isHubUserDID(request.viewer_hub_user_did))
    fields.push("viewer_hub_user_did");
  if (!isHubHandle(request.viewer_handle)) fields.push("viewer_handle");
  if (!isSlug(request.slug)) fields.push("slug");
  return fields;
}

/** An Article as the author's tenant serves it to another tenant. */
export interface MeshArticle {
  post: MeshPost;
  body: string;
  images: ArticleImage[];
}
