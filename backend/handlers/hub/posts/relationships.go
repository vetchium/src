package posts

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	hubspec "github.com/vetchium/src/typespec/hub"
	postsspec "github.com/vetchium/src/typespec/hub/posts"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	hubruntime "backend/internal/hub"
)

// ownerHandles lists, once each in page order, the owners of posts and of the
// posts they embed.
func ownerHandles(posts []postsspec.Post) []string {
	seen := map[string]struct{}{}
	handles := []string{}
	add := func(handle hubspec.HubHandle) {
		if _, ok := seen[string(handle)]; !ok {
			seen[string(handle)] = struct{}{}
			handles = append(handles, string(handle))
		}
	}
	for _, post := range posts {
		add(post.Owner.Handle)
		if post.Embed != nil && post.Embed.Post != nil {
			add(post.Embed.Post.Owner.Handle)
		}
	}
	return handles
}

// setBlockedOwners sets blocked_by_owner on posts and on the posts they embed
// from the set of owners who blocked the viewer.
func setBlockedOwners(posts []postsspec.Post, blocked map[string]bool) {
	for index := range posts {
		posts[index].BlockedByOwner = blocked[string(posts[index].Owner.Handle)]
		if embed := posts[index].Embed; embed != nil && embed.Post != nil {
			embed.Post.BlockedByOwner = blocked[string(embed.Post.Owner.Handle)]
		}
	}
}

// markBlockedOwners sets blocked_by_owner on posts and on the posts they
// embed, from the viewer's relationship copies, with one read for the page
// (PST-REL-008, PST-RD-002).
func markBlockedOwners(
	ctx context.Context, s *hubruntime.Server, viewer pgtype.UUID,
	posts []postsspec.Post,
) error {
	handles := ownerHandles(posts)
	if len(handles) == 0 {
		return nil
	}
	found, err := s.Queries.HubBlockedByHandles(ctx, sqlc.HubBlockedByHandlesParams{
		LocalHubUserDid: viewer, Handles: handles,
	})
	if err != nil {
		return fmt.Errorf("read blocked by owners: %w", err)
	}
	blocked := map[string]bool{}
	for _, handle := range found {
		blocked[handle] = true
	}
	setBlockedOwners(posts, blocked)
	return nil
}

// blockedAuthors reads which authors of a thread page blocked the viewer,
// from the viewer's relationship copies, with one read (PST-THR-010).
func blockedAuthors(
	ctx context.Context, s *hubruntime.Server, viewer pgtype.UUID,
	replies []postsspec.MeshReply,
) (map[hubspec.HubUserDID]bool, error) {
	seen := map[hubspec.HubUserDID]bool{}
	candidates := []pgtype.UUID{}
	for _, reply := range replies {
		if seen[reply.AuthorHubUserDID] {
			continue
		}
		seen[reply.AuthorHubUserDID] = true
		did, err := dbvalue.ParseUUID(string(reply.AuthorHubUserDID))
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, did)
	}
	blocked := map[hubspec.HubUserDID]bool{}
	if len(candidates) == 0 {
		return blocked, nil
	}
	found, err := s.Queries.HubBlockedByAny(ctx, sqlc.HubBlockedByAnyParams{
		LocalHubUserDid: viewer, CandidateDids: candidates,
	})
	if err != nil {
		return nil, fmt.Errorf("read blocked by authors: %w", err)
	}
	for _, did := range found {
		blocked[hubspec.HubUserDID(dbvalue.FormatUUID(did))] = true
	}
	return blocked, nil
}
