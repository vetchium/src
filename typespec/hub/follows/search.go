package follows

import (
	"strings"
	"unicode/utf8"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/hub/blocks"
)

const (
	MinSearchQueryCodePoints = 2
	MaxSearchQueryCodePoints = 64
	maxSearchSortName        = 400
)

func validSearchQuery(query string) bool {
	size := utf8.RuneCountInString(query)
	return size >= MinSearchQueryCodePoints &&
		size <= MaxSearchQueryCodePoints &&
		!strings.ContainsRune(query, 0)
}

// SearchUsersRequest finds Hub users in one region (PST-SRC-001).
type SearchUsersRequest struct {
	Region directory.TenantID `json:"region"`
	// Query holds 2 to 64 code points after trimming.
	Query string `json:"query"`
	Limit *int32 `json:"limit,omitempty"`
	// PaginationKey is opaque. It encodes a UserSearchPosition, so no
	// other user's DID reaches the browser.
	PaginationKey *common.PaginationKey `json:"pagination_key,omitempty"`
}

func (r *SearchUsersRequest) Normalize() {
	r.Query = strings.TrimSpace(r.Query)
}

func (r SearchUsersRequest) EffectiveLimit() int32 {
	if r.Limit == nil {
		return DefaultLimit
	}
	return *r.Limit
}

func (r SearchUsersRequest) Validate() []string {
	fields := []string{}
	if !directory.IsTenantID(r.Region) {
		fields = append(fields, "region")
	}
	if !validSearchQuery(r.Query) {
		fields = append(fields, "query")
	}
	if r.Limit != nil && (*r.Limit < 1 || *r.Limit > MaxLimit) {
		fields = append(fields, "limit")
	}
	if r.PaginationKey != nil && !common.IsPaginationKey(*r.PaginationKey) {
		fields = append(fields, "pagination_key")
	}
	return fields
}

// SearchedUser is one match. It carries no DID.
type SearchedUser struct {
	Handle       hub.HubHandle            `json:"handle"`
	Alias        *directory.HubAlias      `json:"alias,omitempty"`
	DisplayName  common.DisplayName       `json:"display_name"`
	PictureURL   *string                  `json:"picture_url,omitempty"`
	Relationship blocks.RelationshipState `json:"relationship"`
}

type SearchUsersResponse struct {
	Users             []SearchedUser        `json:"users"`
	NextPaginationKey *common.PaginationKey `json:"next_pagination_key,omitempty"`
}

// UserSearchPosition is where the next page resumes: after this prefix rank
// (0 when a display name, handle, or active alias starts with the query, else
// 1), lowercased display name, then handle.
type UserSearchPosition struct {
	PrefixRank int32         `json:"prefix_rank"`
	SortName   string        `json:"sort_name"`
	Handle     hub.HubHandle `json:"handle"`
}

// Validate names the fields of a position the database cannot compare.
func (p UserSearchPosition) Validate() []string { return p.validate("") }

func (p UserSearchPosition) validate(prefix string) []string {
	fields := []string{}
	if p.PrefixRank < 0 || p.PrefixRank > 1 {
		fields = append(fields, prefix+"prefix_rank")
	}
	size := utf8.RuneCountInString(p.SortName)
	if size < 1 || size > maxSearchSortName ||
		strings.ContainsRune(p.SortName, 0) {
		fields = append(fields, prefix+"sort_name")
	}
	if !hub.IsHubHandle(p.Handle) {
		fields = append(fields, prefix+"handle")
	}
	return fields
}

// PeerSearchUsersRequest is sent over authenticated tenant-to-tenant HTTPS.
// The receiver verifies the viewer as for profile reads (PST-RD-003).
type PeerSearchUsersRequest struct {
	ViewerHubUserDID hub.HubUserDID      `json:"viewer_hub_user_did"`
	ViewerHandle     hub.HubHandle       `json:"viewer_handle"`
	Query            string              `json:"query"`
	Limit            int32               `json:"limit"`
	After            *UserSearchPosition `json:"after,omitempty"`
}

func (r *PeerSearchUsersRequest) Normalize() {
	r.Query = strings.TrimSpace(r.Query)
}

func (r PeerSearchUsersRequest) Validate() []string {
	fields := []string{}
	if !hub.IsHubUserDID(r.ViewerHubUserDID) {
		fields = append(fields, "viewer_hub_user_did")
	}
	if !hub.IsHubHandle(r.ViewerHandle) {
		fields = append(fields, "viewer_handle")
	}
	if !validSearchQuery(r.Query) {
		fields = append(fields, "query")
	}
	if r.Limit < 1 || r.Limit > MaxLimit {
		fields = append(fields, "limit")
	}
	if r.After != nil {
		fields = append(fields, r.After.validate("after.")...)
	}
	return fields
}

// PeerSearchedUser carries the DID so hub-api can join the viewer's
// relationship rows. The DID never reaches the browser.
type PeerSearchedUser struct {
	HubUserDID  hub.HubUserDID      `json:"hub_user_did"`
	Handle      hub.HubHandle       `json:"handle"`
	Alias       *directory.HubAlias `json:"alias,omitempty"`
	DisplayName common.DisplayName  `json:"display_name"`
	PictureURL  *string             `json:"picture_url,omitempty"`
	Position    UserSearchPosition  `json:"position"`
}

type PeerSearchUsersResponse struct {
	Users []PeerSearchedUser `json:"users"`
	// HasMore reports more matches after the last one returned.
	HasMore bool `json:"has_more"`
}

// RelaySearchUsersRequest is accepted only from the tenant-local Hub API. The
// viewer fields must come from its authenticated session.
type RelaySearchUsersRequest struct {
	Tenant directory.TenantID     `json:"tenant"`
	Search PeerSearchUsersRequest `json:"search"`
}

func (r *RelaySearchUsersRequest) Normalize() { r.Search.Normalize() }

func (r RelaySearchUsersRequest) Validate() []string {
	fields := []string{}
	if !directory.IsTenantID(r.Tenant) {
		fields = append(fields, "tenant")
	}
	for _, field := range r.Search.Validate() {
		fields = append(fields, "search."+field)
	}
	return fields
}
