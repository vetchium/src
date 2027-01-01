import "@typespec/http";

import "../../common/authentication.tsp";
import "../../problem/common.tsp";
import "../../problem/details.tsp";
import "../../problem/global-coordinator/authentication.tsp";
import "../../problem/hub/posts.tsp";
import "../../problem/hub/profile.tsp";
import "../posts/article_card.tsp";
import "../posts/mesh.tsp";
import "../types.tsp";
import "./articles.tsp";

using TypeSpec.Http;

namespace Vetchium.Hub.Articles;

/** The viewer fields come from the local Hub API session. The serving tenant
 * verifies that the calling tenant homes the viewer (PST-RD-003). */
model MeshGetArticleRequest {
  owner_hub_user_did: Vetchium.Hub.HubUserDID;
  viewer_hub_user_did: Vetchium.Hub.HubUserDID;
  viewer_handle: Vetchium.Hub.HubHandle;
  slug: ArticleSlug;
}

/** An Article as the author's tenant serves it to another tenant. */
model MeshArticle {
  post: Vetchium.Hub.Posts.MeshPost;
  body: ArticleBody;

  @maxItems(25)
  images: ArticleImage[];
}

alias MeshGetArticleResult =
  | {
      @statusCode status_code: 200;
      @header("Cache-Control") cache_control: "no-store";
      @body body: MeshArticle;
    }
  | Vetchium.Problem.InvalidJSONErrorResponse
  | Vetchium.Problem.ValidationFailedErrorResponse
  | Vetchium.Problem.HubProfileNotFoundErrorResponse
  | Vetchium.Problem.HubProfileUnavailableErrorResponse
  | Vetchium.Problem.HubPostNotFoundErrorResponse
  | Vetchium.Problem.InternalServerErrorResponse;

@route("/mesh/articles")
@tag("Tenant-local article relay")
@useAuth(BearerAuth)
interface ArticleRelayOperations {
  @route("/get")
  @post
  get(@body request: MeshGetArticleRequest):
    | MeshGetArticleResult
    | Vetchium.Problem.MeshRelayAuthenticationRequiredErrorResponse;
}

@route("/api/mesh/articles")
@tag("Authenticated peer article read")
@useAuth(Vetchium.Authentication.MutualTLSAuth)
interface ArticlePeerOperations {
  @route("/get")
  @post
  get(@body request: MeshGetArticleRequest): MeshGetArticleResult;
}
