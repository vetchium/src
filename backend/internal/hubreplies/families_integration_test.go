package hubreplies

import (
	"testing"
	"time"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	hubspec "github.com/vetchium/src/typespec/hub"
	hubposts "github.com/vetchium/src/typespec/hub/posts"

	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
	"backend/internal/federation/commands/commandtest"
	"backend/internal/postid"
)

func TestReplyBetweenTwoNumbersIntegration(t *testing.T) {
	owner, app := commandtest.Pools(t)
	posting := commandtest.OwnerIn(t, commandtest.Authority)
	registry := commands.NewRegistry()
	Register(registry)
	seed := func(t *testing.T, closed bool) commandtest.Case {
		replier, replierHandle := commandtest.SeedHubUser(t, owner, commandtest.Initiator)
		author, authorHandle := commandtest.SeedHubUser(t, owner, commandtest.Authority)
		post, err := postid.New()
		if err != nil {
			t.Fatal(err)
		}
		reply, err := postid.New()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := posting.Exec(t.Context(), `INSERT INTO vetchium.hub_posts
                (post_id, author_hub_user_did, kind, body, allow_replies)
            VALUES ($1, $2, 'post', 'a post', $3)`, post, author, !closed); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = owner.Exec(t.Context(), `DELETE FROM vetchium.hub_post_count_deltas
                WHERE post_id = $1`, post)
		})
		now := time.Now().UTC()
		payload := federationspec.HubPostReplyRegisterPayload{
			PostID: hubposts.PostID(post), ReplyID: hubposts.PostID(reply),
			ReplierHubUserDID: hubspec.HubUserDID(dbvalue.FormatUUID(replier)),
			ReplierHandle:     hubspec.HubHandle(replierHandle),
			Body:              "a reply", CreatedAt: now,
		}
		key, digest := commandtest.Key(t)
		return commandtest.Case{
			Request: commands.Request{
				Kind: federationspec.HubPostReplyRegisterKind,
				Authority: commands.Principal{
					Type: directoryspec.PrincipalHubUser, DID: author,
				},
				AggregateID: post,
				Owner: commands.Owner{
					Type: commands.OwnerHubUser, ID: dbvalue.FormatUUID(replier),
					CountryShardID: commandtest.Initiator,
				},
				IdempotencyKey: key, RequestDigest: digest, Payload: payload,
				Prepare: Prepare("sgp", now, NewReply{
					ReplierDID: replier, ReplyID: reply, Body: payload.Body,
					Post: PostRef{
						OwnerDID: author, OwnerHandle: authorHandle,
						OwnerCountryShardID: commandtest.Authority, PostID: post,
					},
				}),
			},
			HandlerRow: `SELECT xmin::text FROM vetchium.hub_post_replies
                WHERE reply_id = $1`,
			HandlerArgs:   []any{reply},
			HandlerTables: []string{"hub_post_replies"},
		}
	}
	commandtest.Run(t, commandtest.Family{
		Owner: owner, App: app, Registry: registry,
		Success: func(t *testing.T) commandtest.Case { return seed(t, false) },
		Refusal: func(t *testing.T) commandtest.Case { return seed(t, true) },
	})
}
