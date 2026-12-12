// Package usersearch searches the Hub users one tenant homes (PST-SRC-003,
// PST-SRC-004) and signs the pagination keys of that search.
package usersearch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	hubspec "github.com/vetchium/src/typespec/hub"
	followsspec "github.com/vetchium/src/typespec/hub/follows"

	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/postread"
)

const keyPurpose = "hub:users:search"

// Searcher reads this tenant's own database.
type Searcher struct {
	Queries  sqlc.Querier
	Pictures postread.PictureSigner
}

// escapeLike makes `%`, `_`, and `\` match only themselves.
func escapeLike(text string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(text)
}

// Patterns returns the substring and prefix LIKE patterns of a query.
func Patterns(query string) (contains, prefix string) {
	escaped := escapeLike(query)
	return "%" + escaped + "%", escaped + "%"
}

// Search returns one page for the viewer: at most request.Limit users after
// request.After, and whether more follow. It runs one statement.
func (s Searcher) Search(
	ctx context.Context, request followsspec.PeerSearchUsersRequest,
) (followsspec.PeerSearchUsersResponse, error) {
	viewer, err := dbvalue.ParseUUID(string(request.ViewerHubUserDID))
	if err != nil {
		return followsspec.PeerSearchUsersResponse{}, err
	}
	contains, prefix := Patterns(request.Query)
	params := sqlc.SearchHubUsersParams{
		ContainsPattern: contains, PrefixPattern: prefix,
		ViewerHubUserDid: viewer, PageLimit: request.Limit + 1,
	}
	if request.After != nil {
		params.AfterPrefixRank = pgtype.Int4{
			Int32: request.After.PrefixRank, Valid: true,
		}
		params.AfterSortName = pgtype.Text{
			String: request.After.SortName, Valid: true,
		}
		params.AfterHandle = pgtype.Text{
			String: string(request.After.Handle), Valid: true,
		}
	}
	rows, err := s.Queries.SearchHubUsers(ctx, params)
	if err != nil {
		return followsspec.PeerSearchUsersResponse{}, err
	}
	response := followsspec.PeerSearchUsersResponse{
		Users: make([]followsspec.PeerSearchedUser, 0, len(rows)),
	}
	for index, row := range rows {
		if index == int(request.Limit) {
			response.HasMore = true
			break
		}
		user := followsspec.PeerSearchedUser{
			HubUserDID:  hubspec.HubUserDID(dbvalue.FormatUUID(row.HubUserDid)),
			Handle:      hubspec.HubHandle(row.Handle),
			DisplayName: common.DisplayName(row.DisplayName),
			Position: followsspec.UserSearchPosition{
				PrefixRank: row.PrefixRank, SortName: row.SortName,
				Handle: hubspec.HubHandle(row.Handle),
			},
		}
		if row.ProfileAlias.Valid {
			alias := directoryspec.HubAlias(row.ProfileAlias.String)
			user.Alias = &alias
		}
		if row.PictureObjectID.Valid {
			if s.Pictures == nil {
				return response, fmt.Errorf("profile picture URL signer unavailable")
			}
			url, err := s.Pictures.SignGet(ctx, row.PictureObjectID)
			if err != nil {
				return response, fmt.Errorf("sign profile picture: %w", err)
			}
			user.PictureURL = &url
		}
		response.Users = append(response.Users, user)
	}
	return response, nil
}

// cursor binds a position to the user, region, and query that got it, so a
// key cannot move to another search. The position holds no DID.
type cursor struct {
	HubUser  string                         `json:"u"`
	Region   directoryspec.TenantID         `json:"r"`
	Query    string                         `json:"q"`
	Position followsspec.UserSearchPosition `json:"p"`
}

func queryDigest(query string) string {
	sum := sha256.Sum256([]byte(query))
	return hex.EncodeToString(sum[:8])
}

// SignKey returns the opaque pagination key that resumes after position.
func SignKey(
	secret [32]byte, hubUser string, region directoryspec.TenantID,
	query string, position followsspec.UserSearchPosition,
) (common.PaginationKey, error) {
	payload, err := json.Marshal(cursor{
		HubUser: hubUser, Region: region, Query: queryDigest(query),
		Position: position,
	})
	if err != nil {
		return "", err
	}
	return common.PaginationKey(credentials.SignValue(secret, keyPurpose, payload)), nil
}

// VerifyKey returns the position a key from SignKey names. It reports false
// for a key that was altered or that came from another user, region, or query.
func VerifyKey(
	secret [32]byte, hubUser string, region directoryspec.TenantID,
	query string, key common.PaginationKey,
) (followsspec.UserSearchPosition, bool) {
	payload, ok := credentials.VerifySignedValue(secret, keyPurpose, string(key))
	var c cursor
	if !ok || json.Unmarshal(payload, &c) != nil ||
		c.HubUser != hubUser || c.Region != region ||
		c.Query != queryDigest(query) || len(c.Position.Validate()) != 0 {
		return followsspec.UserSearchPosition{}, false
	}
	return c.Position, true
}
