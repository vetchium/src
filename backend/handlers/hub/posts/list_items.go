package posts

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	hubspec "github.com/vetchium/src/typespec/hub"
	postsspec "github.com/vetchium/src/typespec/hub/posts"
	profilespec "github.com/vetchium/src/typespec/hub/profile"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	hubruntime "backend/internal/hub"
)

// repeatRefs names the originals of the `repeat` items as references to the
// home tenant of each original's owner, in item order. The tenant is a
// routing hint; get-many answers `not-homed` when it is stale.
func repeatRefs(items []postsspec.MeshPostListItem) []postsspec.MeshQuoteReference {
	refs := []postsspec.MeshQuoteReference{}
	for _, item := range items {
		if item.Repeat == nil {
			continue
		}
		refs = append(refs, postsspec.MeshQuoteReference{
			QuoterHubUserDID: item.Repeat.OriginalOwnerHubUserDID,
			QuoterHandle:     item.Repeat.OriginalOwnerHandle,
			QuoterTenantID:   item.Repeat.OriginalOwnerTenantID,
			QuotePostID:      item.Repeat.OriginalPostID,
			CreatedAt:        item.Repeat.CreatedAt,
		})
	}
	return refs
}

// repeatOwnerDIDs lists the distinct original owners the refs name.
func repeatOwnerDIDs(refs []postsspec.MeshQuoteReference) ([]pgtype.UUID, error) {
	seen := map[hubspec.HubUserDID]bool{}
	dids := []pgtype.UUID{}
	for _, ref := range refs {
		if seen[ref.QuoterHubUserDID] {
			continue
		}
		seen[ref.QuoterHubUserDID] = true
		did, err := dbvalue.ParseUUID(string(ref.QuoterHubUserDID))
		if err != nil {
			return nil, err
		}
		dids = append(dids, did)
	}
	return dids, nil
}

// hiddenOwners reads which of dids the viewer muted or blocked, with one read
// from the viewer's own tenant (PST-RPT-013).
func hiddenOwners(
	ctx context.Context, s *hubruntime.Server, viewer pgtype.UUID, dids []pgtype.UUID,
) (map[pgtype.UUID]bool, error) {
	hidden := map[pgtype.UUID]bool{}
	if len(dids) == 0 {
		return hidden, nil
	}
	found, err := s.Queries.ListHubMutedOrBlockedAmong(ctx,
		sqlc.ListHubMutedOrBlockedAmongParams{ReaderHubUserDid: viewer, Dids: dids})
	if err != nil {
		return nil, err
	}
	for _, did := range found {
		hidden[did] = true
	}
	return hidden, nil
}

// shapeListPosts turns list items into posts in item order. A repeat item
// becomes its original with RepeatedBy set to the profile owner; one whose
// original did not answer, or whose owner is hidden, is left out. known maps
// the owners of the posts to where they live.
func shapeListPosts(
	items []postsspec.MeshPostListItem, found map[postsspec.PostID]postsspec.Post,
	hidden map[pgtype.UUID]bool, repeater hubspec.HubHandle,
	profile userLocation,
) ([]postsspec.Post, map[string]userLocation) {
	posts := []postsspec.Post{}
	known := map[string]userLocation{}
	for _, item := range items {
		switch {
		case item.Post != nil:
			posts = append(posts, item.Post.Post)
			known[string(item.Post.Owner.Handle)] = profile
		case item.Repeat != nil:
			original, ok := found[item.Repeat.OriginalPostID]
			owner, err := dbvalue.ParseUUID(string(item.Repeat.OriginalOwnerHubUserDID))
			if !ok || err != nil || hidden[owner] {
				continue
			}
			original.RepeatedBy = &postsspec.RepeatedBy{
				Handle: repeater, RepeatedAt: item.Repeat.CreatedAt,
			}
			posts = append(posts, original)
			known[string(original.Owner.Handle)] = userLocation{
				did:    item.Repeat.OriginalOwnerHubUserDID,
				tenant: item.Repeat.OriginalOwnerTenantID,
			}
		}
	}
	return posts, known
}

// visibleRefs drops the refs whose owner is hidden.
func visibleRefs(
	refs []postsspec.MeshQuoteReference, hidden map[pgtype.UUID]bool,
) []postsspec.MeshQuoteReference {
	visible := make([]postsspec.MeshQuoteReference, 0, len(refs))
	for _, ref := range refs {
		did, err := dbvalue.ParseUUID(string(ref.QuoterHubUserDID))
		if err == nil && !hidden[did] {
			visible = append(visible, ref)
		}
	}
	return visible
}

// profileHandle finds the permanent handle of the profile owner, which a
// Repeat's repeated_by names. The address may be an alias.
func profileHandle(
	ctx context.Context, s *hubruntime.Server, viewer pgtype.UUID, target owner,
	address profilespec.ProfileAddress, items []postsspec.MeshPostListItem,
) (hubspec.HubHandle, problem.Body, error) {
	if target.handle != "" {
		return hubspec.HubHandle(target.handle), nil, nil
	}
	if target.local {
		handle, err := s.Queries.GetHubProfileViewer(ctx, target.did)
		return hubspec.HubHandle(handle), nil, err
	}
	for _, item := range items {
		if item.Post != nil {
			return item.Post.Owner.Handle, nil, nil
		}
	}
	viewerDID, viewerHandle, err := viewerFields(ctx, s, viewer)
	if err != nil {
		return "", nil, err
	}
	outcome, err := s.Profiles.RelayRead(ctx, profilespec.RelayReadProfileRequest{
		ViewerHubUserDID: viewerDID, ViewerHandle: viewerHandle, Address: address,
	})
	if err != nil || outcome.Profile == nil {
		return "", hubproblem.HubPostUnavailableError, nil
	}
	return outcome.Profile.Handle, nil, nil
}

// readListItems fills response.Posts from list items: each Repeat is read as
// its original from the original's tenant through the fan-out helper
// (PST-RPT-014). A page can be short; only the next key ends the list. It
// returns where the posts' owners live, for the embed reads.
func readListItems(
	ctx context.Context, s *hubruntime.Server, viewer pgtype.UUID, target owner,
	address profilespec.ProfileAddress, items []postsspec.MeshPostListItem,
	response *postsspec.ListPostsResponse,
) (map[string]userLocation, problem.Body, error) {
	profile := userLocation{
		did:    hubspec.HubUserDID(dbvalue.FormatUUID(target.did)),
		tenant: directoryspec.TenantID(target.tenantID),
	}
	refs := repeatRefs(items)
	found := map[postsspec.PostID]postsspec.Post{}
	hidden := map[pgtype.UUID]bool{}
	repeater := hubspec.HubHandle("")
	if len(refs) > 0 {
		dids, err := repeatOwnerDIDs(refs)
		if err != nil {
			return nil, nil, err
		}
		if hidden, err = hiddenOwners(ctx, s, viewer, dids); err != nil {
			return nil, nil, err
		}
		if visible := visibleRefs(refs, hidden); len(visible) > 0 {
			// A region that did not answer leaves its originals out.
			if found, _, err = readQuotePosts(ctx, s, viewer, visible); err != nil {
				return nil, nil, err
			}
			var details problem.Body
			if repeater, details, err = profileHandle(
				ctx, s, viewer, target, address, items); err != nil || details != nil {
				return nil, details, err
			}
		}
	}
	var known map[string]userLocation
	response.Posts, known = shapeListPosts(items, found, hidden, repeater, profile)
	return known, nil, nil
}
