package posts

import "github.com/vetchium/src/typespec/common"

type ListTimelineRequest struct {
	PaginationKey *common.PaginationKey `json:"pagination_key,omitempty"`
	Limit         *int32                `json:"limit,omitempty"`
}

func (r *ListTimelineRequest) Normalize() {}

func (r ListTimelineRequest) EffectiveLimit() int32 {
	return effectiveLimit(r.Limit)
}

func (r ListTimelineRequest) Validate() []string {
	return ValidPage(r.PaginationKey, r.Limit)
}

// ListTimelineResponse is a page that can be short: removed posts and posts
// from regions that did not answer are left out, so the list ends only when
// NextPaginationKey is absent (PST-TL-006).
type ListTimelineResponse struct {
	Posts             []Post                `json:"posts"`
	FollowingCount    int32                 `json:"following_count"`
	NextPaginationKey *common.PaginationKey `json:"next_pagination_key,omitempty"`
}
