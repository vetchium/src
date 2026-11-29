package hubfollows

import (
	"testing"

	federationspec "github.com/vetchium/src/typespec/federation"

	"backend/internal/db/sqlc"
)

func TestRelationshipTransition(t *testing.T) {
	t.Parallel()
	const (
		none      = sqlc.VetchiumHubFollowStateNone
		pending   = sqlc.VetchiumHubFollowStatePending
		following = sqlc.VetchiumHubFollowStateFollowing
		rejected  = sqlc.VetchiumHubFollowStateRejected
	)
	tests := []struct {
		name         string
		state        sqlc.VetchiumHubFollowState
		seq          int64
		blocked      bool
		isFollower   bool
		followerSeq  int64
		wantState    sqlc.VetchiumHubFollowState
		wantSeq      int64
		wantEndsSent bool
	}{
		{"block ends a following copy", following, 1, true, false, 1, rejected, 1, false},
		{"block ends a pending copy and raises the sequence", pending, 1, true, false, 0, rejected, 2, true},
		{"block leaves a none copy", none, 3, true, false, 3, none, 3, false},
		{"unblock clears a rejected copy", rejected, 2, false, false, 1, none, 2, false},
		{"unblock converges a following copy the authority ended", following, 1, false, false, 1, none, 1, false},
		{"unblock converges a pending copy the authority ended", pending, 1, false, false, 2, none, 1, false},
		{"unblock keeps a follow newer than the authority's sequence", following, 2, false, false, 1, following, 2, false},
		{"unblock keeps a pending follow the authority never saw", pending, 1, false, false, 0, pending, 1, false},
		{"an authority that still has a follower keeps the copy", following, 1, false, true, 1, following, 1, false},
	}
	for _, test := range tests {
		payload := federationspec.HubRelationshipChangedPayload{
			Blocked: test.blocked, IsFollower: test.isFollower,
			FollowerSeq: test.followerSeq,
		}
		state, seq, ends := relationshipTransition(test.state, test.seq, payload)
		if state != test.wantState || seq != test.wantSeq || ends != test.wantEndsSent {
			t.Errorf("%s: got %s %d %v, want %s %d %v", test.name, state, seq,
				ends, test.wantState, test.wantSeq, test.wantEndsSent)
		}
	}
}
