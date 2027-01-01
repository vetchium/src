// Package postwrite holds what every write that makes a timeline post shares:
// posts, quotes, and Articles (agent-guides/posts.md, "Posts").
package postwrite

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/hubfollows"
)

const (
	// dailyLimit is the most posts of any state and kind one user creates in
	// a rolling 24 hours (PST-POS-003).
	dailyLimit = 100
	window     = 24 * time.Hour
)

// Cap is the 24-hour cap (PST-POS-003) as the insert statements take it: the
// start of the rolling window and the limit. The statement counts and inserts
// with no lock, so parallel requests of one author can overshoot the cap by
// the number in flight.
func Cap(now time.Time) (pgtype.Timestamptz, int64) {
	return dbvalue.Timestamp(now.Add(-window)), dailyLimit
}

// TagOIDs is the stored tag array; NULL when there are none (PST-TAG-004).
func TagOIDs(tags []common.OpeningTagOID) []string {
	if len(tags) == 0 {
		return nil
	}
	oids := make([]string, len(tags))
	for index, tag := range tags {
		oids[index] = string(tag)
	}
	return oids
}

// tagRefusal turns the catalog misses of a write into the refusal, or nil
// when every tag is in the catalog (PST-TAG-003).
func tagRefusal(unknown []string) problem.Body {
	if len(unknown) == 0 {
		return nil
	}
	oids := make([]common.OpeningTagOID, len(unknown))
	for index, oid := range unknown {
		oids[index] = common.OpeningTagOID(oid)
	}
	return hubproblem.HubPostTagUnknownError(oids)
}

// UnknownTags reads the tags the Opening catalog lacks and answers the
// refusal for them. A write without tags reads nothing.
func UnknownTags(
	ctx context.Context, q sqlc.Querier, tags []common.OpeningTagOID,
) (problem.Body, error) {
	if len(tags) == 0 {
		return nil, nil
	}
	unknown, err := q.UnknownOpeningTags(ctx, TagOIDs(tags))
	if err != nil {
		return nil, fmt.Errorf("read unknown post tags: %w", err)
	}
	return tagRefusal(unknown), nil
}

// AddOwnEntry puts a new post on its author's own Timeline in the post's
// transaction (PST-TL-002).
func AddOwnEntry(
	ctx context.Context, q *sqlc.Queries, author hubfollows.User,
	postID string, createdAt time.Time,
) error {
	return hubfollows.AddTimelinePost(
		ctx, q, author.DID, author, postID, createdAt)
}
