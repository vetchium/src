package articles

import (
	"github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/hub/posts"
)

// MeshGetArticleRequest carries the viewer fields from the local Hub API
// session. The serving tenant verifies that the caller homes the viewer.
type MeshGetArticleRequest struct {
	OwnerHubUserDID  hub.HubUserDID `json:"owner_hub_user_did"`
	ViewerHubUserDID hub.HubUserDID `json:"viewer_hub_user_did"`
	ViewerHandle     hub.HubHandle  `json:"viewer_handle"`
	Slug             string         `json:"slug"`
}

func (r *MeshGetArticleRequest) Normalize() {}

func (r MeshGetArticleRequest) Validate() []string {
	fields := []string{}
	if !hub.IsHubUserDID(r.OwnerHubUserDID) {
		fields = append(fields, "owner_hub_user_did")
	}
	if !hub.IsHubUserDID(r.ViewerHubUserDID) {
		fields = append(fields, "viewer_hub_user_did")
	}
	if !hub.IsHubHandle(r.ViewerHandle) {
		fields = append(fields, "viewer_handle")
	}
	if !IsSlug(r.Slug) {
		fields = append(fields, "slug")
	}
	return fields
}

// MeshArticle is an Article as the author's tenant serves it to another
// tenant.
type MeshArticle struct {
	Post   posts.MeshPost `json:"post"`
	Body   string         `json:"body"`
	Images []ArticleImage `json:"images"`
}
