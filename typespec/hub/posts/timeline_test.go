package posts

import (
	"reflect"
	"testing"

	"github.com/vetchium/src/typespec/common"
)

func TestListTimelineRequest(t *testing.T) {
	t.Parallel()
	for limit, ok := range map[int32]bool{0: false, 51: false, 1: true, 50: true} {
		limit := limit
		got := ListTimelineRequest{Limit: &limit}.Validate()
		want := []string{"limit"}
		if ok {
			want = []string{}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("limit %d: %v", limit, got)
		}
	}
	if got := (ListTimelineRequest{}).Validate(); len(got) != 0 {
		t.Fatalf("empty request rejected: %v", got)
	}
	if got := (ListTimelineRequest{}).EffectiveLimit(); got != DefaultLimit {
		t.Fatalf("default limit %d", got)
	}
	key := common.PaginationKey("")
	if got := (ListTimelineRequest{PaginationKey: &key}).Validate(); !reflect.DeepEqual(got, []string{"pagination_key"}) {
		t.Fatalf("empty key: %v", got)
	}
}
