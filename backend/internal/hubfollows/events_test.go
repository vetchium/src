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
		followerSeq  int64
		wantState    sqlc.VetchiumHubFollowState
		wantSeq      int64
		wantEndsSent bool
	}{
		{"block ends a following copy and raises the sequence", following, 1, true, 1, rejected, 2, true},
		{"block ends a pending copy the authority accepted", pending, 1, true, 1, rejected, 2, true},
		{"block ends a copy below the authority's sequence", following, 1, true, 3, rejected, 2, true},
		{"block keeps a following copy accepted after the unblock", following, 1, true, 0, following, 1, false},
		{"block keeps a pending copy the authority has not judged", pending, 2, true, 1, pending, 2, false},
		{"block leaves a none copy", none, 3, true, 3, none, 3, false},
		{"unblock clears a rejected copy", rejected, 2, false, 1, none, 2, false},
		{"unblock converges a following copy the authority ended", following, 1, false, 1, none, 1, false},
		{"unblock converges a pending copy the authority ended", pending, 1, false, 2, none, 1, false},
		{"unblock keeps a follow newer than the authority's sequence", following, 2, false, 1, following, 2, false},
		{"unblock keeps a pending follow the authority never saw", pending, 1, false, 0, pending, 1, false},
	}
	for _, test := range tests {
		payload := federationspec.HubRelationshipChangedPayload{
			Blocked: test.blocked, FollowerSeq: test.followerSeq,
		}
		state, seq, ends := relationshipTransition(test.state, test.seq, payload)
		if state != test.wantState || seq != test.wantSeq || ends != test.wantEndsSent {
			t.Errorf("%s: got %s %d %v, want %s %d %v", test.name, state, seq,
				ends, test.wantState, test.wantSeq, test.wantEndsSent)
		}
	}
}
