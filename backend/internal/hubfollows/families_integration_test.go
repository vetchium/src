package hubfollows

import (
	"testing"
	"time"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"

	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
	"backend/internal/federation/commands/commandtest"
)

func TestFollowBetweenTwoNumbersIntegration(t *testing.T) {
	owner, app := commandtest.Pools(t)
	registry := commands.NewRegistry()
	Register(registry)
	seed := func(t *testing.T, blocked bool) commandtest.Case {
		followerDID, followerHandle := commandtest.SeedHubUser(t, owner, commandtest.Initiator)
		followeeDID, followeeHandle := commandtest.SeedHubUser(t, owner, commandtest.Authority)
		follower := User{DID: followerDID, Handle: followerHandle, CountryShardID: commandtest.Initiator}
		followee := User{DID: followeeDID, Handle: followeeHandle, CountryShardID: commandtest.Authority}
		if blocked {
			if _, err := owner.Exec(t.Context(), `INSERT INTO vetchium.hub_relationships (
                    local_hub_user_did, remote_hub_user_did, remote_handle,
                    is_blocked, blocked_at, country_shard_id)
                VALUES ($1, $2, $3, true, now(), $4)`, followeeDID, followerDID,
				followerHandle, commandtest.Authority); err != nil {
				t.Fatal(err)
			}
		}
		key, digest := commandtest.Key(t)
		aggregate := dbvalue.FormatUUID(followerDID)
		return commandtest.Case{
			Request: commands.Request{
				Kind: federationspec.HubFollowSetKind,
				Authority: commands.Principal{
					Type: directoryspec.PrincipalHubUser, DID: followeeDID,
				},
				AggregateID: aggregate,
				Owner: commands.Owner{
					Type: commands.OwnerHubUser, ID: aggregate,
					CountryShardID: commandtest.Initiator,
				},
				IdempotencyKey: key, RequestDigest: digest,
				Payload: Payload(follower, followee, 1),
				Prepare: Prepare("sgp", time.Now(), follower, followee, 1),
			},
			HandlerRow: `SELECT xmin::text FROM vetchium.hub_relationships
                WHERE local_hub_user_did = $1`,
			HandlerArgs: []any{followeeDID},
			HandlerTables: []string{
				"hub_relationships", "hub_user_count_deltas", "audit_events",
			},
		}
	}
	commandtest.Run(t, commandtest.Family{
		Owner: owner, App: app, Registry: registry,
		Success: func(t *testing.T) commandtest.Case { return seed(t, false) },
		Refusal: func(t *testing.T) commandtest.Case { return seed(t, true) },
	})
}
