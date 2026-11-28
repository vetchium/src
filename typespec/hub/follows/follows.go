package follows

import (
	"strings"
	"time"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/hub/profile"
)

const (
	DefaultLimit = 20
	MaxLimit     = 50
)

// FollowUserRequest names the other user for follow and unfollow.
type FollowUserRequest struct {
	User profile.ProfileAddress `json:"user"`
}

func (r *FollowUserRequest) Normalize() {
	r.User = profile.ProfileAddress(strings.TrimSpace(string(r.User)))
}

func (r FollowUserRequest) Validate() []string {
	if !profile.IsProfileAddress(r.User) {
		return []string{"user"}
	}
	return []string{}
}

// FollowState is pending until the followed user's tenant answers.
type FollowState string

const (
	Pending   FollowState = "pending"
	Following FollowState = "following"
)

func IsFollowState(value FollowState) bool {
	return value == Pending || value == Following
}

type FollowedUser struct {
	Handle     hub.HubHandle `json:"handle"`
	State      FollowState   `json:"state"`
	FollowedAt time.Time     `json:"followed_at"`
}

type ListFollowingRequest struct {
	PaginationKey *common.PaginationKey `json:"pagination_key,omitempty"`
	Limit         *int32                `json:"limit,omitempty"`
}

func (r *ListFollowingRequest) Normalize() {}

func (r ListFollowingRequest) EffectiveLimit() int32 {
	if r.Limit == nil {
		return DefaultLimit
	}
	return *r.Limit
}

func (r ListFollowingRequest) Validate() []string {
	fields := []string{}
	if r.PaginationKey != nil && !common.IsPaginationKey(*r.PaginationKey) {
		fields = append(fields, "pagination_key")
	}
	if r.Limit != nil && (*r.Limit < 1 || *r.Limit > MaxLimit) {
		fields = append(fields, "limit")
	}
	return fields
}

type ListFollowingResponse struct {
	Users             []FollowedUser        `json:"users"`
	FollowingCount    int32                 `json:"following_count"`
	NextPaginationKey *common.PaginationKey `json:"next_pagination_key,omitempty"`
}
