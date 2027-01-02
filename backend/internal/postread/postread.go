// Package postread reads timeline posts and owner cards from this tenant's
// database for the tenant's own Hub API and for the mesh handlers that serve
// other tenants (agent-guides/posts.md, "Reads").
package postread

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	hubspec "github.com/vetchium/src/typespec/hub"
	openingsspec "github.com/vetchium/src/typespec/hub/openings"
	postsspec "github.com/vetchium/src/typespec/hub/posts"
	profilespec "github.com/vetchium/src/typespec/hub/profile"
	"github.com/vetchium/src/typespec/orgs"

	"backend/internal/articles"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
)

// ErrInvalidKey reports a pagination key this package did not issue.
var ErrInvalidKey = errors.New("invalid pagination key")

// PictureSigner signs a short-lived read URL for a profile picture.
type PictureSigner interface {
	SignGet(context.Context, pgtype.UUID) (string, error)
}

type Reader struct {
	Queries  sqlc.Querier
	Pictures PictureSigner
	// Images signs the images of Article cards and texts. Only a reader of
	// posts needs it.
	Images articles.ImageSigner
}

type cardRow struct {
	handle          string
	alias           pgtype.Text
	displayName     string
	pictureObjectID pgtype.UUID
}

func (r Reader) card(ctx context.Context, row cardRow) (profilespec.ProfileCard, error) {
	card := profilespec.ProfileCard{
		Handle:      hubspec.HubHandle(row.handle),
		DisplayName: common.DisplayName(row.displayName),
	}
	if row.alias.Valid {
		alias := directoryspec.HubAlias(row.alias.String)
		card.Alias = &alias
	}
	if row.pictureObjectID.Valid {
		if r.Pictures == nil {
			return card, errors.New("profile picture URL signer unavailable")
		}
		url, err := r.Pictures.SignGet(ctx, row.pictureObjectID)
		if err != nil {
			return card, fmt.Errorf("sign profile picture: %w", err)
		}
		card.PictureURL = &url
	}
	return card, nil
}

// Card reads the card of one active user this tenant homes. It returns
// pgx.ErrNoRows for any other user.
func (r Reader) Card(
	ctx context.Context, did pgtype.UUID,
) (profilespec.ProfileCard, error) {
	row, err := r.Queries.GetHubCardByDID(ctx, did)
	if err != nil {
		return profilespec.ProfileCard{}, err
	}
	return r.card(ctx, cardRow{
		row.Handle, row.ProfileAlias, row.DisplayName, row.PictureObjectID,
	})
}

// CardsByHandles reads the cards of the listed permanent handles this tenant
// homes. A handle it does not home is missing from the result.
func (r Reader) CardsByHandles(
	ctx context.Context, handles []hubspec.HubHandle,
) ([]profilespec.ProfileCard, error) {
	names := make([]string, len(handles))
	for index, handle := range handles {
		names[index] = string(handle)
	}
	rows, err := r.Queries.GetHubCardsByHandles(ctx, names)
	if err != nil {
		return nil, err
	}
	cards := make([]profilespec.ProfileCard, 0, len(rows))
	for _, row := range rows {
		card, err := r.card(ctx, cardRow{
			row.Handle, row.ProfileAlias, row.DisplayName, row.PictureObjectID,
		})
		if err != nil {
			return nil, err
		}
		cards = append(cards, card)
	}
	return cards, nil
}

// tagsOf returns the stored tags, nil when none (PST-TAG-001).
func tagsOf(oids []string) []common.OpeningTagOID {
	if len(oids) == 0 {
		return nil
	}
	tags := make([]common.OpeningTagOID, len(oids))
	for index, oid := range oids {
		tags[index] = common.OpeningTagOID(oid)
	}
	return tags
}

func owner(card profilespec.ProfileCard) postsspec.PostOwner {
	return postsspec.PostOwner{
		Handle: card.Handle, Alias: card.Alias,
		DisplayName: card.DisplayName, PictureURL: card.PictureURL,
	}
}

func post(
	card profilespec.ProfileCard, row sqlc.GetHubPostsByIDsRow,
) postsspec.Post {
	result := postsspec.Post{
		PostID:       postsspec.PostID(row.PostID),
		Owner:        owner(card),
		Kind:         postsspec.PostKind(row.Kind),
		Body:         row.Body.String,
		AllowReplies: row.AllowReplies,
		Tags:         tagsOf(row.TagOids),
		ReplyCount:   row.ReplyCount,
		QuoteCount:   row.QuoteCount,
		RepeatCount:  row.RepeatCount,
		Revision:     row.Revision,
		Edited:       row.Revision > 1,
		CreatedAt:    row.CreatedAt.Time.UTC(),
	}
	if row.EditedAt.Valid {
		editedAt := row.EditedAt.Time.UTC()
		result.EditedAt = &editedAt
	}
	result.QuoteTarget = quoteTarget(row)
	return result
}

// quoteTarget shapes the stored target of a quote post. The address of a
// timeline target is the permanent handle (PST-OWN-004).
func quoteTarget(row sqlc.GetHubPostsByIDsRow) *postsspec.QuoteTarget {
	if !row.QuoteTargetType.Valid {
		return nil
	}
	switch row.QuoteTargetType.VetchiumHubQuoteTargetType {
	case sqlc.VetchiumHubQuoteTargetTypeTimelinePost:
		return &postsspec.QuoteTarget{
			Type:   postsspec.QuoteTargetTimelinePost,
			Owner:  profilespec.ProfileAddress(row.QuoteOwnerAddress.String),
			PostID: postsspec.PostID(row.QuoteTargetID.String),
		}
	case sqlc.VetchiumHubQuoteTargetTypeOpening:
		number, err := strconv.Atoi(row.QuoteTargetID.String)
		if err != nil {
			return nil
		}
		return &postsspec.QuoteTarget{
			Type:          postsspec.QuoteTargetOpening,
			OrgDomain:     orgs.OrgDomain(row.QuoteOwnerAddress.String),
			OpeningNumber: openingsspec.OpeningNumber(number),
		}
	}
	return nil
}

// labelPosts sets the label of each post of page that hidden names. Only the
// author's own read finds a hidden post.
func (r Reader) labelPosts(
	ctx context.Context, author pgtype.UUID, hidden []string, page []authored,
) error {
	labels, err := Labels(ctx, r.Queries, author, hidden,
		common.ModerationTargetPost, common.ModerationTargetArticle)
	if err != nil {
		return err
	}
	for _, item := range page {
		item.post.Moderation = labels[string(item.post.PostID)]
	}
	return nil
}

// Get reads the live posts of one author this tenant homes, and for the author
// as viewer also the hidden ones, with their label (MOD-PST-006). It returns
// pgx.ErrNoRows when the tenant does not home the author. Other posts are
// missing from the result.
func (r Reader) Get(
	ctx context.Context, viewer, did pgtype.UUID, ids []postsspec.PostID,
) ([]postsspec.Post, error) {
	card, err := r.Card(ctx, did)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(ids))
	for index, id := range ids {
		names[index] = string(id)
	}
	rows, err := r.Queries.GetHubPostsByIDs(ctx, sqlc.GetHubPostsByIDsParams{
		AuthorHubUserDid: did, PostIds: names, IncludeHidden: viewer == did,
	})
	if err != nil {
		return nil, err
	}
	posts := make([]postsspec.Post, len(rows))
	page := make([]authored, len(rows))
	hidden := []string{}
	for index, row := range rows {
		posts[index] = post(card, row)
		page[index] = authored{author: did, post: &posts[index]}
		if row.State == sqlc.VetchiumHubPostStateHidden {
			hidden = append(hidden, row.PostID)
		}
	}
	if err := r.labelPosts(ctx, did, hidden, page); err != nil {
		return nil, err
	}
	missing, err := r.attachArticles(ctx, page)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(posts, func(p postsspec.Post) bool {
		return missing[p.PostID]
	}), nil
}

// PostRef names one post of one owner.
type PostRef struct {
	Owner  pgtype.UUID
	PostID postsspec.PostID
}

// Batch is what Posts read: the live posts found, and the owners this tenant
// homes, in any account state.
type Batch struct {
	Found map[PostRef]postsspec.Post
	Homed map[pgtype.UUID]bool
}

// Posts is PostsFor for a read that no author gets hidden words through.
func (r Reader) Posts(ctx context.Context, refs []PostRef) (Batch, error) {
	return r.PostsFor(ctx, pgtype.UUID{}, refs)
}

// PostsFor reads the live posts of many owners in one pass, and the hidden ones
// of viewer with their label (MOD-PST-006): one read for the posts and one for
// the owner cards (PST-QTE-009). A post of another owner with the same ID is
// not a match.
func (r Reader) PostsFor(
	ctx context.Context, viewer pgtype.UUID, refs []PostRef,
) (Batch, error) {
	batch := Batch{
		Found: map[PostRef]postsspec.Post{}, Homed: map[pgtype.UUID]bool{},
	}
	if len(refs) == 0 {
		return batch, nil
	}
	owners := []pgtype.UUID{}
	seen := map[pgtype.UUID]bool{}
	ids := make([]string, len(refs))
	wanted := map[PostRef]bool{}
	for index, ref := range refs {
		ids[index] = string(ref.PostID)
		wanted[ref] = true
		if !seen[ref.Owner] {
			seen[ref.Owner] = true
			owners = append(owners, ref.Owner)
		}
	}
	cardRows, err := r.Queries.GetHubCardsByDIDs(ctx, owners)
	if err != nil {
		return Batch{}, err
	}
	cards := map[pgtype.UUID]profilespec.ProfileCard{}
	for _, row := range cardRows {
		card, err := r.card(ctx, cardRow{
			row.Handle, row.ProfileAlias, row.DisplayName, row.PictureObjectID,
		})
		if err != nil {
			return Batch{}, err
		}
		cards[row.HubUserDid] = card
		batch.Homed[row.HubUserDid] = true
	}
	// An owner without a card can still be homed here, with an account that
	// no read shows.
	if len(cards) < len(owners) {
		homed, err := r.Queries.GetHomedHubUserDIDs(ctx, owners)
		if err != nil {
			return Batch{}, err
		}
		for _, did := range homed {
			batch.Homed[did] = true
		}
	}
	rows, err := r.Queries.GetHubLivePostsByIDs(ctx,
		sqlc.GetHubLivePostsByIDsParams{PostIds: ids, ViewerHubUserDid: viewer})
	if err != nil {
		return Batch{}, err
	}
	hidden := []string{}
	for _, row := range rows {
		ref := PostRef{Owner: row.AuthorHubUserDid, PostID: postsspec.PostID(row.PostID)}
		card, homed := cards[row.AuthorHubUserDid]
		if !wanted[ref] || !homed {
			continue
		}
		if row.State == sqlc.VetchiumHubPostStateHidden {
			hidden = append(hidden, row.PostID)
		}
		batch.Found[ref] = post(card, sqlc.GetHubPostsByIDsRow{
			PostID: row.PostID, Kind: row.Kind, Body: row.Body,
			AllowReplies: row.AllowReplies, TagOids: row.TagOids,
			ReplyCount: row.ReplyCount,
			QuoteCount: row.QuoteCount, RepeatCount: row.RepeatCount,
			Revision: row.Revision,
			Version:  row.Version, CreatedAt: row.CreatedAt,
			EditedAt: row.EditedAt, QuoteTargetType: row.QuoteTargetType,
			QuoteOwnerPrincipalType:  row.QuoteOwnerPrincipalType,
			QuoteOwnerDid:            row.QuoteOwnerDid,
			QuoteOwnerAddress:        row.QuoteOwnerAddress,
			QuoteOwnerCountryShardID: row.QuoteOwnerCountryShardID,
			QuoteTargetID:            row.QuoteTargetID,
		})
	}
	keys := make([]PostRef, 0, len(batch.Found))
	values := make([]postsspec.Post, 0, len(batch.Found))
	for ref, value := range batch.Found {
		keys = append(keys, ref)
		values = append(values, value)
	}
	page := make([]authored, len(keys))
	for index, ref := range keys {
		page[index] = authored{author: ref.Owner, post: &values[index]}
	}
	// Only viewer's own posts can be hidden here.
	if err := r.labelPosts(ctx, viewer, hidden, page); err != nil {
		return Batch{}, err
	}
	missing, err := r.attachArticles(ctx, page)
	if err != nil {
		return Batch{}, err
	}
	for index, ref := range keys {
		if missing[ref.PostID] {
			delete(batch.Found, ref)
			continue
		}
		batch.Found[ref] = values[index]
	}
	return batch, nil
}

// cursor is the position after the last post of a page. It holds no secret:
// a forged one only moves the position in the owner's public list.
type cursor struct {
	At     time.Time `json:"at"`
	PostID string    `json:"post_id"`
}

func encodeKey(c cursor) (common.PaginationKey, error) {
	payload, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return common.PaginationKey(
		base64.RawURLEncoding.EncodeToString(payload)), nil
}

func decodeKey(key common.PaginationKey) (cursor, error) {
	payload, err := base64.RawURLEncoding.DecodeString(string(key))
	var c cursor
	if err != nil || json.Unmarshal(payload, &c) != nil ||
		c.At.IsZero() || !postsspec.IsPostID(postsspec.PostID(c.PostID)) {
		return cursor{}, ErrInvalidKey
	}
	return c, nil
}

// listRows reads one page of rows. With a kind, only Article, it lists the
// author's published Articles and no Repeats (ART-RD-006).
func (r Reader) listRows(
	ctx context.Context, kind *postsspec.PostKind,
	params sqlc.ListHubPostsByAuthorParams,
) ([]sqlc.ListHubPostsByAuthorRow, error) {
	if kind == nil {
		return r.Queries.ListHubPostsByAuthor(ctx, params)
	}
	found, err := r.Queries.ListHubArticlePostsByAuthor(
		ctx, sqlc.ListHubArticlePostsByAuthorParams(params))
	if err != nil {
		return nil, err
	}
	rows := make([]sqlc.ListHubPostsByAuthorRow, len(found))
	for index, row := range found {
		rows[index] = sqlc.ListHubPostsByAuthorRow(row)
	}
	return rows, nil
}

// List reads one page of the live posts, quotes, and Repeats of an author
// this tenant homes, newest first (PST-POS-011, PST-RPT-014), or only the
// Articles when kind is set. The author as viewer also gets the hidden ones
// (MOD-PST-006). A Repeat is a `repeat` item that names its original, which
// the viewer's hub-api reads from the original's tenant. It returns
// pgx.ErrNoRows when the tenant does not home the author and ErrInvalidKey for
// a key it did not issue.
func (r Reader) List(
	ctx context.Context, viewer, did pgtype.UUID, kind *postsspec.PostKind,
	key *common.PaginationKey, limit int32,
) ([]postsspec.MeshPostListItem, *common.PaginationKey, error) {
	params := sqlc.ListHubPostsByAuthorParams{
		AuthorHubUserDid: did, PageLimit: limit + 1,
		IncludeHidden: viewer == did,
	}
	if key != nil {
		c, err := decodeKey(*key)
		if err != nil {
			return nil, nil, err
		}
		params.BeforeCreatedAt = pgtype.Timestamptz{Time: c.At, Valid: true}
		params.BeforePostID = pgtype.Text{String: c.PostID, Valid: true}
	}
	card, err := r.Card(ctx, did)
	if err != nil {
		return nil, nil, err
	}
	rows, err := r.listRows(ctx, kind, params)
	if err != nil {
		return nil, nil, err
	}
	ownerDID := hubspec.HubUserDID(dbvalue.FormatUUID(did))
	items := []postsspec.MeshPostListItem{}
	var next *common.PaginationKey
	hidden := []string{}
	for index, row := range rows {
		if index == int(limit) {
			last := rows[index-1]
			encoded, err := encodeKey(cursor{
				At: last.CreatedAt.Time.UTC(), PostID: last.PostID,
			})
			if err != nil {
				return nil, nil, err
			}
			next = &encoded
			break
		}
		if row.Kind == sqlc.VetchiumHubPostKindRepeat {
			items = append(items, repeatItem(row))
			continue
		}
		if row.State == sqlc.VetchiumHubPostStateHidden {
			hidden = append(hidden, row.PostID)
		}
		items = append(items, postsspec.MeshPostListItem{
			Type: postsspec.MeshPostListItemPost,
			Post: &postsspec.MeshPost{
				Post:            post(card, sqlc.GetHubPostsByIDsRow(row)),
				OwnerHubUserDID: ownerDID,
			},
		})
	}
	page := []authored{}
	for _, item := range items {
		if item.Post != nil {
			page = append(page, authored{author: did, post: &item.Post.Post})
		}
	}
	if err := r.labelPosts(ctx, did, hidden, page); err != nil {
		return nil, nil, err
	}
	missing, err := r.attachArticles(ctx, page)
	if err != nil {
		return nil, nil, err
	}
	items = slices.DeleteFunc(items, func(i postsspec.MeshPostListItem) bool {
		return i.Post != nil && missing[i.Post.PostID]
	})
	return items, next, nil
}

// repeatItem shapes a Repeat row from its stored target reference.
func repeatItem(row sqlc.ListHubPostsByAuthorRow) postsspec.MeshPostListItem {
	return postsspec.MeshPostListItem{
		Type: postsspec.MeshPostListItemRepeat,
		Repeat: &postsspec.MeshRepeatItem{
			RepeatPostID: postsspec.PostID(row.PostID),
			CreatedAt:    row.CreatedAt.Time.UTC(),
			OriginalOwnerHubUserDID: hubspec.HubUserDID(
				dbvalue.FormatUUID(row.QuoteOwnerDid)),
			OriginalOwnerHandle: hubspec.HubHandle(row.QuoteOwnerAddress.String),
			OriginalOwnerCountryShardID: directoryspec.CountryShardID(
				row.QuoteOwnerCountryShardID.Int32),
			OriginalPostID: postsspec.PostID(row.QuoteTargetID.String),
		},
	}
}
