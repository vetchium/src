package openings_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	adminauthz "github.com/vetchium/src/typespec/admin/authorization"
	moderationspec "github.com/vetchium/src/typespec/admin/moderation"
	"github.com/vetchium/src/typespec/common"

	"backend/handlers/orgs/applications"
	"backend/handlers/orgs/engagements"
	"backend/handlers/orgs/openings"
	"backend/handlers/orgs/pipelines"
	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/commands/commandtest"
	"backend/internal/middleware"
	"backend/internal/moderation"
	"backend/internal/moderation/moderationtest"
	orgsruntime "backend/internal/orgs"
	"backend/internal/shardtest"
)

type object = map[string]any

// hide opens a case on the Org's Opening and hides it. The result deletes it.
func hide(
	t *testing.T, app, owner *pgxpool.Pool, org moderationtest.Org, number int32,
) func() {
	t.Helper()
	ctx := context.Background()
	t.Cleanup(func() {
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.federation_outbox
            WHERE aggregate_id LIKE $1`, dbvalue.FormatUUID(org.DID)+":%")
	})
	admin, caseID := commandtest.NewID(t), commandtest.NewID(t)
	if _, err := owner.Exec(ctx, `INSERT INTO vetchium.admin_users
        (admin_user_id, email_address, display_name, password_hash)
        VALUES ($1, $2, 'Moderator', 'test-hash')`,
		admin, dbvalue.FormatUUID(admin)+"@example.com"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.audit_events
            WHERE actor_id = $1`, dbvalue.FormatUUID(admin))
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.admin_users
            WHERE admin_user_id = $1`, admin)
	})
	key := moderation.OpeningKey(org.DID, number)
	if _, err := sqlc.New(commandtest.OwnerIn(t, commandtest.Initiator)).
		OpenModerationCase(ctx, sqlc.OpenModerationCaseParams{
			CaseID: caseID, TargetType: string(common.ModerationTargetOpening),
			TargetKey: key, OwnerDid: org.DID, TenantID: "sgp",
			ActorAdminUserID: admin,
		}); err != nil {
		t.Fatal(err)
	}
	decide := func(
		version int32, action moderationspec.Action,
		permission adminauthz.AdminPermission,
	) {
		t.Helper()
		reason := common.ModerationReasonCode("V101")
		if err := moderation.Decide(ctx, app, sqlc.New(app), moderation.Decision{
			CaseID: caseID, Version: version, Action: action,
			ReasonCode: &reason, AdminUserID: admin, TenantID: "sgp",
			Permissions: []string{string(permission)},
		}); err != nil {
			t.Fatal(err)
		}
	}
	decide(1, moderationspec.ActionHide, adminauthz.ModerateContent)
	return func() {
		decide(2, moderationspec.ActionDelete, adminauthz.DeleteContent)
	}
}

// Each Org write on a hidden Opening, one for every way a write locks or
// guards it, is refused and changes nothing (MOD-OPN-003).
func TestOrgWritesOnAHiddenOpeningIntegration(t *testing.T) {
	owner, app := commandtest.Pools(t)
	s := moderationtest.New(t, owner, commandtest.Initiator)
	org := s.Org("active")
	s.Exec(`INSERT INTO vetchium.org_user_permissions (org_user_id, permission)
        VALUES ($1, 'org:superadmin')`, org.UserID())
	seeded := s.HiringOpening(org, 1, "published")
	// A real decision, since the label the handlers read comes from the case.
	deleteIt := hide(t, app, owner, org, 1)

	server := &orgsruntime.Server{
		Runtime: apiserver.New(app,
			slog.New(slog.NewTextHandler(io.Discard, nil))),
		Queries: sqlc.New(app), TenantID: "sgp",
		CredentialKey: sha256.Sum256([]byte("test")), Keys: shardtest.Keys{},
	}
	identity := middleware.OrgIdentity{
		UserID: org.UserID(), OrgDID: org.DID,
		CountryShardID: commandtest.Initiator,
		// The session lists the implied permissions beside the granted one.
		Permissions: []string{
			"org:superadmin", "org:view_openings", "org:manage_openings",
			"org:approve_openings",
		},
	}
	// everything reads what a write could change.
	everything := func() string {
		var value string
		if err := owner.QueryRow(context.Background(), `SELECT concat_ws(' ',
                o.version, o.opening_state, o.hiring_manager_id,
                (SELECT string_agg(c.slot || '=' || c.title, ',' ORDER BY c.slot)
                    FROM vetchium.org_opening_contents AS c
                    WHERE c.org_opening_id = o.org_opening_id),
                (SELECT string_agg(s.name, ',' ORDER BY s.position)
                    FROM vetchium.org_opening_stages AS s
                    WHERE s.org_opening_id = o.org_opening_id),
                (SELECT string_agg(r.request_state::text, ',')
                    FROM vetchium.org_opening_requests AS r
                    WHERE r.org_opening_id = o.org_opening_id),
                (SELECT string_agg(a.application_state || ':' || a.version, ','
                        ORDER BY a.application_number)
                    FROM vetchium.org_applications AS a
                    WHERE a.org_opening_id = o.org_opening_id))
            FROM vetchium.org_openings AS o
            WHERE o.org_opening_id = $1`, seeded.ID).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	before := everything()

	with := func(extra object) object {
		body := object{"opening_number": 1, "version": 1}
		for key, value := range extra {
			body[key] = value
		}
		return body
	}
	application := func(number int, extra object) object {
		body := with(extra)
		body["application_number"] = number
		return body
	}
	provider := object{
		"opening_number": 1, "engagement_id": dbvalue.FormatUUID(org.DID),
	}
	send := func(
		handler http.HandlerFunc, body object,
	) *httptest.ResponseRecorder {
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(
			http.MethodPost, "/", bytes.NewReader(payload))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Idempotency-Key",
			dbvalue.FormatUUID(commandtest.NewID(t)))
		request = request.WithContext(
			middleware.ContextWithOrgIdentity(request.Context(), identity))
		response := httptest.NewRecorder()
		handler(response, request)
		return response
	}
	for _, write := range []struct {
		name    string
		handler http.HandlerFunc
		body    object
	}{
		{"save working copy", openings.SaveOpeningWorkingCopy(server),
			with(object{"content": object{"title": "Changed"}})},
		{"discard working copy", openings.DiscardOpeningWorkingCopy(server),
			with(nil)},
		{"discard", openings.DiscardOpening(server), with(nil)},
		{"set team", openings.SetOpeningTeam(server),
			with(object{"team_member_emails": []string{}})},
		{"request change", openings.RequestOpeningChange(server),
			with(object{"kind": "close"})},
		{"decide request", openings.DecideOpeningRequest(server),
			with(object{"decision": "approve"})},
		{"withdraw request", openings.WithdrawOpeningRequest(server), with(nil)},
		{"replace pipeline", pipelines.ReplaceOpeningPipeline(server),
			with(object{"stages": []object{{"name": "Call", "kind": "review"}}})},
		{"assign provider", engagements.AssignOpeningProvider(server), provider},
		{"unassign provider", engagements.UnassignOpeningProvider(server),
			provider},
		{"shortlist", applications.ShortlistApplication(server),
			application(moderationtest.ApplicationSubmitted,
				object{"stage_id": dbvalue.FormatUUID(seeded.StageID)})},
		{"not progressing", applications.MarkApplicationNotProgressing(server),
			application(moderationtest.ApplicationInPipeline, nil)},
		{"withdraw offer", applications.WithdrawApplicationOffer(server),
			application(moderationtest.ApplicationOffered, nil)},
	} {
		response := send(write.handler, write.body)
		if response.Code != http.StatusConflict ||
			!strings.Contains(response.Body.String(), "org-opening-hidden") {
			t.Errorf("%s = %d %s", write.name, response.Code, response.Body)
		}
	}
	if got := everything(); got != before {
		t.Fatalf("a refused write changed the Opening: %s, was %s", got, before)
	}

	// The Org may copy a hidden Opening, and not a deleted one.
	source := object{"opening_number": 1}
	if response := send(openings.DuplicateOpening(server), source); response.Code !=
		http.StatusCreated {
		t.Fatalf("duplicate of a hidden Opening = %d %s",
			response.Code, response.Body)
	}
	deleteIt()
	copies := func() int {
		var count int
		if err := owner.QueryRow(context.Background(), `SELECT count(*)
            FROM vetchium.org_openings WHERE org_did = $1`,
			org.DID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	want := copies()
	response := send(openings.DuplicateOpening(server), source)
	if response.Code != http.StatusConflict ||
		!strings.Contains(response.Body.String(), "org-opening-hidden") {
		t.Errorf("duplicate of a deleted Opening = %d %s",
			response.Code, response.Body)
	}
	if got := copies(); got != want {
		t.Errorf("Openings after the refused duplicate = %d, want %d", got, want)
	}
}
