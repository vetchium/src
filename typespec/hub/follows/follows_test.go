package follows

import (
	"reflect"
	"testing"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/hub/profile"
)

func TestFollowUserRequest(t *testing.T) {
	t.Parallel()
	request := FollowUserRequest{User: "  abcde000-123456789ab  "}
	original := request
	copyRequest := request
	copyRequest.Normalize()
	if request != original {
		t.Fatal("normalizing a copy changed the original")
	}
	if copyRequest.User != "abcde000-123456789ab" || len(copyRequest.Validate()) != 0 {
		t.Fatalf("valid request rejected: %#v", copyRequest)
	}
	for _, user := range []string{"", "BAD address", "api"} {
		if got := (FollowUserRequest{User: profile.ProfileAddress(user)}).Validate(); !reflect.DeepEqual(got, []string{"user"}) {
			t.Fatalf("user %q: %v", user, got)
		}
	}
}

func TestListFollowingRequest(t *testing.T) {
	t.Parallel()
	for limit, ok := range map[int32]bool{0: false, 51: false, 1: true, 50: true} {
		limit := limit
		got := ListFollowingRequest{Limit: &limit}.Validate()
		want := []string{"limit"}
		if ok {
			want = []string{}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("limit %d: %v", limit, got)
		}
	}
	key := common.PaginationKey("")
	if got := (ListFollowingRequest{PaginationKey: &key}).Validate(); !reflect.DeepEqual(got, []string{"pagination_key"}) {
		t.Fatalf("empty key: %v", got)
	}
	if got := (ListFollowingRequest{}).EffectiveLimit(); got != DefaultLimit {
		t.Fatalf("default limit %d", got)
	}
}

func TestFollowStates(t *testing.T) {
	t.Parallel()
	if !IsFollowState(Pending) || !IsFollowState(Following) || IsFollowState("none") {
		t.Fatal("follow states wrong")
	}
}

func TestFollowerRanges(t *testing.T) {
	t.Parallel()
	for _, value := range []profile.FollowerRange{
		profile.FollowerRangeNone, profile.FollowerRange1, profile.FollowerRange10,
		profile.FollowerRange100, profile.FollowerRange1000,
		profile.FollowerRange10000, profile.FollowerRange100000,
	} {
		if !profile.IsFollowerRange(value) {
			t.Fatalf("%q rejected", value)
		}
	}
	for _, value := range []profile.FollowerRange{"", "0", "1", "10-100", "1,000+"} {
		if profile.IsFollowerRange(value) {
			t.Fatalf("%q accepted", value)
		}
	}
	if profile.FollowerRange1000 != "1000-9999" || profile.FollowerRange100000 != "100000+" {
		t.Fatal("range spellings changed")
	}
}
