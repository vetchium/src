package posts

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	hubspec "github.com/vetchium/src/typespec/hub"
	postsspec "github.com/vetchium/src/typespec/hub/posts"
	"github.com/vetchium/src/typespec/problem"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	hubruntime "backend/internal/hub"
	"backend/internal/middleware"
)

const timelinePurpose = "hub:timeline:list"

// timelinePosition is the keyset position of the last entry a page read
// (PST-TL-006).
type timelinePosition struct {
	At     time.Time `json:"at"`
	PostID string    `json:"post_id"`
}

// decodeTimelineKey verifies a key the caller got from this list and returns
// its position. It is false for a key another user or list signed.
func decodeTimelineKey(
	s *hubruntime.Server, viewer pgtype.UUID, key common.PaginationKey,
) (timelinePosition, bool) {
	inner, ok := verifyKey(s, timelinePurpose, dbvalue.FormatUUID(viewer), key)
	if !ok {
		return timelinePosition{}, false
	}
	var position timelinePosition
	if json.Unmarshal([]byte(inner), &position) != nil || position.At.IsZero() ||
		!postsspec.IsPostID(postsspec.PostID(position.PostID)) {
		return timelinePosition{}, false
	}
	return position, true
}

func encodeTimelineKey(
	s *hubruntime.Server, viewer pgtype.UUID, last sqlc.ListHubTimelineEntriesRow,
) (common.PaginationKey, error) {
	payload, err := json.Marshal(timelinePosition{
		At: last.EntryAt.Time.UTC(), PostID: last.PostID,
	})
	if err != nil {
		return "", err
	}
	return signKey(s, timelinePurpose, dbvalue.FormatUUID(viewer),
		common.PaginationKey(payload))
}

// timelineRefs names the posts of one page of entries as references by each
// author's number. The read finds the tenant that holds the number now;
// get-many answers `not-homed` when the copy of the table is stale.
func timelineRefs(rows []sqlc.ListHubTimelineEntriesRow) []postsspec.MeshQuoteReference {
	refs := make([]postsspec.MeshQuoteReference, len(rows))
	for index, row := range rows {
		refs[index] = postsspec.MeshQuoteReference{
			QuoterHubUserDID: hubspec.HubUserDID(dbvalue.FormatUUID(row.AuthorHubUserDid)),
			QuoterHandle:     hubspec.HubHandle(row.AuthorHandle),
			QuoterCountryShardID: directoryspec.CountryShardID(
				row.AuthorCountryShardID),
			QuotePostID: postsspec.PostID(row.PostID),
			CreatedAt:   row.EntryAt.Time,
		}
	}
	return refs
}

// visibleTimelineRows drops the repeat entries whose original owner the
// reader muted or blocked, from the reader's own tenant (PST-RPT-013).
func visibleTimelineRows(
	rows []sqlc.ListHubTimelineEntriesRow, hidden map[pgtype.UUID]bool,
) []sqlc.ListHubTimelineEntriesRow {
	visible := make([]sqlc.ListHubTimelineEntriesRow, 0, len(rows))
	for _, row := range rows {
		if row.RepeaterHubUserDid.Valid && hidden[row.AuthorHubUserDid] {
			continue
		}
		visible = append(visible, row)
	}
	return visible
}

// timelineRepeatedBy names the repeater of a repeat entry and the Repeat's
// time, which is the entry's entry_at (PST-RPT-013). A direct entry has none.
func timelineRepeatedBy(row sqlc.ListHubTimelineEntriesRow) *postsspec.RepeatedBy {
	if !row.RepeaterHubUserDid.Valid {
		return nil
	}
	return &postsspec.RepeatedBy{
		Handle:     hubspec.HubHandle(row.RepeaterHandle.String),
		RepeatedAt: row.EntryAt.Time.UTC(),
	}
}

// readTimelinePosts reads the posts of rows from each author's tenant and
// returns those that answered, in entry order. A removed post, and a post in
// a region that did not answer, stay out with no notice (PST-TL-006).
func readTimelinePosts(
	ctx context.Context, s *hubruntime.Server, viewer pgtype.UUID,
	rows []sqlc.ListHubTimelineEntriesRow,
) ([]postsspec.Post, error) {
	posts := []postsspec.Post{}
	owners := []pgtype.UUID{}
	for _, row := range rows {
		if row.RepeaterHubUserDid.Valid {
			owners = append(owners, row.AuthorHubUserDid)
		}
	}
	hidden, err := hiddenOwners(ctx, s, viewer, owners)
	if err != nil {
		return nil, err
	}
	rows = visibleTimelineRows(rows, hidden)
	if len(rows) == 0 {
		return posts, nil
	}
	refs := timelineRefs(rows)
	// The same fan-out reads quote posts (PST-QTE-012); a Timeline entry is
	// a reference to a post of its author the same way.
	found, _, err := readQuotePosts(ctx, s, viewer, refs)
	if err != nil {
		return nil, err
	}
	known := map[string]userLocation{}
	for index, ref := range refs {
		post, ok := found[ref.QuotePostID]
		if !ok {
			continue
		}
		post.RepeatedBy = timelineRepeatedBy(rows[index])
		posts = append(posts, post)
		// A number the copy does not know leaves the handle to be resolved.
		if tenant, ok := s.Shards.Tenant(ref.QuoterCountryShardID); ok {
			known[string(ref.QuoterHandle)] = userLocation{
				did: ref.QuoterHubUserDID, tenant: tenant,
			}
		}
	}
	if len(posts) == 0 {
		return posts, nil
	}
	if err := attachEmbeds(ctx, s, viewer, posts, known); err != nil {
		return nil, err
	}
	return posts, nil
}

// ListTimeline lists the reader's own posts and quotes and those of the users
// the reader follows, newest first (PST-TL-001). The reader's tenant holds the
// entries; each author's tenant holds the words. A page can be short, so the
// next key comes from the last entry read, not the last post returned.
func ListTimeline(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request postsspec.ListTimelineRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		params := sqlc.ListHubTimelineEntriesParams{
			ReaderHubUserDid: identity.UserDID,
		}
		if request.PaginationKey != nil {
			position, valid := decodeTimelineKey(s, identity.UserDID, *request.PaginationKey)
			if !valid {
				s.Problem(ctx, w, problem.InvalidPaginationKeyError)
				return
			}
			params.BeforeCreatedAt = dbvalue.Timestamp(position.At)
			params.BeforePostID = dbvalue.Text(position.PostID)
		}
		limit := int(request.EffectiveLimit())
		params.PageLimit = int32(limit + 1)
		rows, err := s.Queries.ListHubTimelineEntries(ctx, params)
		if err != nil {
			s.InternalError(ctx, w, "list timeline entries", err)
			return
		}
		response := postsspec.ListTimelineResponse{}
		if len(rows) > limit {
			rows = rows[:limit]
			key, err := encodeTimelineKey(s, identity.UserDID, rows[limit-1])
			if err != nil {
				s.InternalError(ctx, w, "sign timeline key", err)
				return
			}
			response.NextPaginationKey = &key
		}
		response.Posts, err = readTimelinePosts(ctx, s, identity.UserDID, rows)
		if err != nil {
			s.InternalError(ctx, w, "read timeline posts", err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(ctx, w, http.StatusOK, response)
	}
}
