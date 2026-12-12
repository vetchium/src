package profileclient

import (
	"testing"

	followsspec "github.com/vetchium/src/typespec/hub/follows"
)

func TestValidSearchBoundsTheAnswer(t *testing.T) {
	t.Parallel()
	user := func() followsspec.PeerSearchedUser {
		return followsspec.PeerSearchedUser{
			HubUserDID:  "01987aef-1234-7abc-8abc-123456789abc",
			Handle:      "abcde000-123456789ab",
			DisplayName: "Ann",
			Position: followsspec.UserSearchPosition{
				SortName: "ann", Handle: "abcde000-123456789ab",
			},
		}
	}
	good := user()
	wrongDID := good
	wrongDID.HubUserDID = "x"
	wrongPosition := good
	wrongPosition.Position.Handle = "abcde001-123456789ab"
	wrongRank := good
	wrongRank.Position.PrefixRank = 2
	noSortName := good
	noSortName.Position.SortName = ""
	nulSortName := good
	nulSortName.Position.SortName = "a\x00b"
	noName := good
	noName.DisplayName = ""
	for name, tc := range map[string]struct {
		result followsspec.PeerSearchUsersResponse
		limit  int32
		valid  bool
	}{
		"one user":        {followsspec.PeerSearchUsersResponse{Users: []followsspec.PeerSearchedUser{good}}, 1, true},
		"none":            {followsspec.PeerSearchUsersResponse{Users: []followsspec.PeerSearchedUser{}}, 1, true},
		"null users":      {followsspec.PeerSearchUsersResponse{}, 1, false},
		"over limit":      {followsspec.PeerSearchUsersResponse{Users: []followsspec.PeerSearchedUser{good, good}}, 1, false},
		"bad DID":         {followsspec.PeerSearchUsersResponse{Users: []followsspec.PeerSearchedUser{wrongDID}}, 1, false},
		"bad position":    {followsspec.PeerSearchUsersResponse{Users: []followsspec.PeerSearchedUser{wrongPosition}}, 1, false},
		"bad rank":        {followsspec.PeerSearchUsersResponse{Users: []followsspec.PeerSearchedUser{wrongRank}}, 1, false},
		"empty sort name": {followsspec.PeerSearchUsersResponse{Users: []followsspec.PeerSearchedUser{noSortName}}, 1, false},
		"NUL sort name":   {followsspec.PeerSearchUsersResponse{Users: []followsspec.PeerSearchedUser{nulSortName}}, 1, false},
		"no name":         {followsspec.PeerSearchUsersResponse{Users: []followsspec.PeerSearchedUser{noName}}, 1, false},
	} {
		if got := validSearch(tc.result, tc.limit); got != tc.valid {
			t.Errorf("%s: %v", name, got)
		}
	}
}
