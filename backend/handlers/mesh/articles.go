package mesh

import (
	"errors"
	"net/http"

	articlesspec "github.com/vetchium/src/typespec/hub/articles"
	postsspec "github.com/vetchium/src/typespec/hub/posts"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/dbvalue"
	"backend/internal/meshapi"
	"backend/internal/postread"
)

// serveArticle answers with an Article of a user this tenant homes, full text
// included (ART-RD-005).
func serveArticle(
	s *meshapi.Server, w http.ResponseWriter, r *http.Request,
	request articlesspec.MeshGetArticleRequest,
) {
	owner, err := dbvalue.ParseUUID(string(request.OwnerHubUserDID))
	if err != nil {
		s.ValidationFailed(r.Context(), w, []string{"owner_hub_user_did"})
		return
	}
	viewer, err := dbvalue.ParseUUID(string(request.ViewerHubUserDID))
	if err != nil {
		s.ValidationFailed(r.Context(), w, []string{"viewer_hub_user_did"})
		return
	}
	article, err := postReader(s).Article(
		r.Context(), viewer, owner, request.Slug)
	if errors.Is(err, postread.ErrPostNotFound) {
		s.Problem(r.Context(), w, hubproblem.HubPostNotFoundError)
		return
	}
	if err != nil {
		s.InternalError(r.Context(), w, "read article", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.JSON(r.Context(), w, http.StatusOK, articlesspec.MeshArticle{
		Post: postsspec.MeshPost{
			Post: article.Post, OwnerHubUserDID: request.OwnerHubUserDID,
		},
		Body: article.Body, Images: article.Images,
	})
}

// RelayGetArticle answers a local hub-api that reads an Article of a user this
// tenant may not home.
func RelayGetArticle(s *meshapi.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !authenticateRelay(s.Runtime, w, r, s.Credential) {
			return
		}
		var request articlesspec.MeshGetArticleRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		if !relayViewer(s, w, r, request.ViewerHubUserDID, request.ViewerHandle) {
			return
		}
		home, ok := ownerHome(s, w, r, request.OwnerHubUserDID)
		if !ok {
			return
		}
		if string(home) == s.TenantID {
			serveArticle(s, w, r, request)
			return
		}
		outcome, err := s.Posts.PeerGetArticle(r.Context(), home, request)
		if err != nil {
			s.Problem(r.Context(), w, hubproblem.ProfileUnavailableError)
			return
		}
		if outcome.Problem != nil {
			switch outcome.Problem.Type {
			case hubproblem.HubPostNotFoundError.Type:
				s.Problem(r.Context(), w, hubproblem.HubPostNotFoundError)
			case hubproblem.ProfileNotFoundError.Type:
				s.Problem(r.Context(), w, hubproblem.ProfileNotFoundError)
			default:
				s.Problem(r.Context(), w, hubproblem.ProfileUnavailableError)
			}
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(r.Context(), w, http.StatusOK, outcome.Value)
	}
}

// PeerGetArticle answers another tenant's read after verifying that the
// calling tenant homes the viewer.
func PeerGetArticle(s *meshapi.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request articlesspec.MeshGetArticleRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		if !peerViewer(s, w, r, request.ViewerHubUserDID) {
			return
		}
		serveArticle(s, w, r, request)
	}
}
