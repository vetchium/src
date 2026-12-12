package follows

import (
	"reflect"
	"strings"
	"testing"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/hub"
)

const (
	searchDID    = hub.HubUserDID("01987aef-1234-7abc-8abc-123456789abc")
	searchHandle = hub.HubHandle("abcde000-123456789ab")
)

func TestSearchUsersRequestNormalizesOnACopy(t *testing.T) {
	t.Parallel()
	request := SearchUsersRequest{Region: "sgp", Query: "  ann  "}
	original := request
	copyRequest := request
	copyRequest.Normalize()
	if request != original {
		t.Fatal("normalizing a copy changed the original")
	}
	if copyRequest.Query != "ann" || len(copyRequest.Validate()) != 0 {
		t.Fatalf("valid request rejected: %#v", copyRequest)
	}
}

func TestSearchUsersRequestQuery(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		"a":                     false,
		"ab":                    true,
		"éé":                    true,
		"é":                     false,
		"日本":                    true,
		strings.Repeat("é", 64): true,
		strings.Repeat("é", 65): false,
		strings.Repeat("a", 64): true,
		strings.Repeat("a", 65): false,
		"   ":                   false,
		"  a  ":                 false,
		"a\x00b":                false,
		"":                      false,
	}
	for query, ok := range cases {
		request := SearchUsersRequest{Region: "sgp", Query: query}
		request.Normalize()
		want := []string{"query"}
		if ok {
			want = []string{}
		}
		if got := request.Validate(); !reflect.DeepEqual(got, want) {
			t.Errorf("query %q: %v", query, got)
		}
	}
}

func TestSearchUsersRequestRegionLimitKey(t *testing.T) {
	t.Parallel()
	for _, region := range []string{"", "SGP", "bad region", "IN"} {
		got := SearchUsersRequest{Region: directory.TenantID(region), Query: "ab"}.Validate()
		if !reflect.DeepEqual(got, []string{"region"}) {
			t.Errorf("region %q: %v", region, got)
		}
	}
	for limit, ok := range map[int32]bool{0: false, 1: true, 50: true, 51: false} {
		limit := limit
		got := SearchUsersRequest{Region: "sgp", Query: "ab", Limit: &limit}.Validate()
		want := []string{"limit"}
		if ok {
			want = []string{}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("limit %d: %v", limit, got)
		}
	}
	empty := common.PaginationKey("")
	got := SearchUsersRequest{Region: "sgp", Query: "ab", PaginationKey: &empty}.Validate()
	if !reflect.DeepEqual(got, []string{"pagination_key"}) {
		t.Errorf("empty key: %v", got)
	}
	zero := int32(0)
	got = SearchUsersRequest{Query: "a", Limit: &zero, PaginationKey: &empty}.Validate()
	want := []string{"region", "query", "limit", "pagination_key"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("combined: %v", got)
	}
	if (SearchUsersRequest{}).EffectiveLimit() != DefaultLimit {
		t.Error("default limit")
	}
}

func TestPeerSearchUsersRequest(t *testing.T) {
	t.Parallel()
	valid := PeerSearchUsersRequest{
		ViewerHubUserDID: searchDID, ViewerHandle: searchHandle,
		Query: " ab ", Limit: 20,
		After: &UserSearchPosition{PrefixRank: 1, SortName: "ann", Handle: searchHandle},
	}
	original := valid
	copyRequest := valid
	copyRequest.Normalize()
	if !reflect.DeepEqual(valid, original) {
		t.Fatal("normalizing a copy changed the original")
	}
	if got := copyRequest.Validate(); len(got) != 0 {
		t.Fatalf("valid request rejected: %v", got)
	}
	bad := PeerSearchUsersRequest{
		ViewerHubUserDID: "x", ViewerHandle: "y", Query: "a", Limit: 51,
		After: &UserSearchPosition{PrefixRank: 2, SortName: "", Handle: "z"},
	}
	want := []string{
		"viewer_hub_user_did", "viewer_handle", "query", "limit",
		"after.prefix_rank", "after.sort_name", "after.handle",
	}
	if got := bad.Validate(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	for _, limit := range []int32{0, 51} {
		request := valid
		request.Normalize()
		request.Limit = limit
		if got := request.Validate(); !reflect.DeepEqual(got, []string{"limit"}) {
			t.Errorf("limit %d: %v", limit, got)
		}
	}
	nul := valid
	nul.Normalize()
	nul.Query = "a\x00b"
	if got := nul.Validate(); !reflect.DeepEqual(got, []string{"query"}) {
		t.Errorf("nul: %v", got)
	}
}

func TestRelaySearchUsersRequest(t *testing.T) {
	t.Parallel()
	request := RelaySearchUsersRequest{
		Tenant: "usa1",
		Search: PeerSearchUsersRequest{
			ViewerHubUserDID: searchDID, ViewerHandle: searchHandle,
			Query: "  ab", Limit: 20,
		},
	}
	original := request
	copyRequest := request
	copyRequest.Normalize()
	if !reflect.DeepEqual(request, original) || copyRequest.Search.Query != "ab" {
		t.Fatal("normalize")
	}
	if got := copyRequest.Validate(); len(got) != 0 {
		t.Fatalf("valid rejected: %v", got)
	}
	copyRequest.Tenant = "BAD"
	copyRequest.Search.Limit = 0
	want := []string{"tenant", "search.limit"}
	if got := copyRequest.Validate(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}
