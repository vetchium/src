package posts

import (
	"github.com/vetchium/src/typespec/hub/profile"
)

// RepeatPostRequest repeats a live post or quote post. The Owner may be an
// alias (PST-RPT-003).
type RepeatPostRequest struct {
	Owner  profile.ProfileAddress `json:"owner"`
	PostID PostID                 `json:"post_id"`
}

func (r *RepeatPostRequest) Normalize() {
	r.Owner = normalizeAddress(r.Owner)
}

func (r RepeatPostRequest) Validate() []string {
	fields := []string{}
	if !profile.IsProfileAddress(r.Owner) {
		fields = append(fields, "owner")
	}
	if !IsPostID(r.PostID) {
		fields = append(fields, "post_id")
	}
	return fields
}

type RepeatPostResponse struct {
	// RepeatPostID is the ID of the Repeat row in the repeater's tenant
	// (PST-RPT-004).
	RepeatPostID PostID `json:"repeat_post_id"`
}

// UndoRepeatRequest names the original post (PST-RPT-005).
type UndoRepeatRequest struct {
	PostID PostID `json:"post_id"`
}

func (r *UndoRepeatRequest) Normalize() {}

func (r UndoRepeatRequest) Validate() []string {
	if !IsPostID(r.PostID) {
		return []string{"post_id"}
	}
	return []string{}
}
