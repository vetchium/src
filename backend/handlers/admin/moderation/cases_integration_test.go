package moderation_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	moderationspec "github.com/vetchium/src/typespec/admin/moderation"
	"github.com/vetchium/src/typespec/common"
	hubspec "github.com/vetchium/src/typespec/hub"

	adminruntime "backend/internal/admin"
	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/commands/commandtest"
	"backend/internal/moderation"
	"backend/internal/moderation/moderationtest"
	"backend/internal/objectstorage"
	"backend/internal/postid"
	"backend/internal/routes"
	"backend/internal/shardtx"
)

const (
	hubHost   = "hub.example.test"
	mediaBase = "http://media.example.test"
)

type object = map[string]any

type harness struct {
	t       *testing.T
	owner   *pgxpool.Pool
	app     *pgxpool.Pool
	seeded  *moderationtest.Seeder
	handler http.Handler
}

// newHarness uses the database of TENANT_DATABASE_URL. Naming it here also
// makes make test-go run this package alone, so that no other package's
// deliverer takes the outbox rows that these tests read.
func newHarness(t *testing.T) *harness {
	t.Helper()
	owner, app := commandtest.Pools(t)
	media, err := objectstorage.New("http://private.example.test:8333", mediaBase,
		strings.Repeat("a", 16), strings.Repeat("s", 32))
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	mux := http.NewServeMux()
	routes.RegisterAdminRoutes(mux, &adminruntime.Server{
		Runtime: apiserver.New(app, log), Queries: sqlc.New(app),
		TenantID: "sgp", Media: media, HubHost: hubHost,
		CredentialKey: sha256.Sum256([]byte("test")),
	})
	return &harness{
		t: t, owner: owner, app: app, handler: mux,
		seeded: moderationtest.New(t, owner, commandtest.Initiator),
	}
}

// admin seeds an administrator with permissions and gives its session token.
func (h *harness) admin(permissions ...string) string {
	h.t.Helper()
	ctx := context.Background()
	id := commandtest.NewID(h.t)
	token := "moderation-" + dbvalue.FormatUUID(id)
	hash := sha256.Sum256([]byte(token))
	exec := func(sql string, args ...any) {
		if _, err := h.owner.Exec(ctx, sql, args...); err != nil {
			h.t.Fatal(err)
		}
	}
	h.t.Cleanup(func() {
		_, _ = h.owner.Exec(context.Background(),
			`DELETE FROM vetchium.audit_events WHERE actor_id = $1`,
			dbvalue.FormatUUID(id))
		_, _ = h.owner.Exec(context.Background(),
			`DELETE FROM vetchium.admin_users WHERE admin_user_id = $1`, id)
	})
	exec(`INSERT INTO vetchium.admin_users
        (admin_user_id, email_address, display_name, password_hash)
        VALUES ($1, $2, 'Moderator', 'test-hash')`,
		id, dbvalue.FormatUUID(id)+"@example.com")
	for _, permission := range permissions {
		exec(`INSERT INTO vetchium.admin_permissions (admin_user_id, permission)
            VALUES ($1, $2)`, id, permission)
	}
	exec(`INSERT INTO vetchium.admin_sessions
        (admin_user_id, session_token_hash, expires_at)
        VALUES ($1, $2, now() + interval '1 hour')`, id, hash[:])
	return token
}

func (h *harness) post(token, operation string, body any) (int, []byte) {
	h.t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		h.t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/admin/"+operation,
		bytes.NewReader(payload))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)
	return response.Code, response.Body.Bytes()
}

// call expects 200 and decodes the response.
func call[T any](h *harness, token, operation string, body any) T {
	h.t.Helper()
	status, data := h.post(token, operation, body)
	if status != http.StatusOK {
		h.t.Fatalf("%s %v = %d %s", operation, body, status, data)
	}
	var result T
	if err := json.Unmarshal(data, &result); err != nil {
		h.t.Fatal(err)
	}
	return result
}

func (h *harness) refused(token, operation string, body any, status int, problem string) {
	h.t.Helper()
	got, data := h.post(token, operation, body)
	if got != status || !strings.Contains(string(data), problem) {
		h.t.Errorf("%s %v = %d %s, want %d %s",
			operation, body, got, data, status, problem)
	}
}

func (h *harness) open(token, reference string) moderationspec.ModerationCase {
	h.t.Helper()
	return call[moderationspec.ModerationCase](h, token,
		"open-moderation-case", object{"reference": reference})
}

func (h *harness) get(
	token string, id moderationspec.ModerationCaseID,
) moderationspec.GetModerationCaseResponse {
	h.t.Helper()
	return call[moderationspec.GetModerationCaseResponse](h, token,
		"get-moderation-case", object{"case_id": id})
}

func (h *harness) text(sql string, args ...any) string {
	h.t.Helper()
	var value string
	if err := h.owner.QueryRow(context.Background(), sql, args...).Scan(&value); err != nil {
		h.t.Fatal(err)
	}
	return value
}

func (h *harness) handle(did pgtype.UUID) string {
	return h.text(`SELECT handle FROM vetchium.hub_users WHERE hub_user_did = $1`, did)
}

// report adds a report of a seeded target, as the command handler does.
func (h *harness) report(
	targetType common.ModerationTargetType, key string, owner pgtype.UUID,
	code common.ModerationReasonCode, note string,
) (reporterHandle string) {
	h.t.Helper()
	ctx := context.Background()
	reporter := h.seeded.HubUser()
	reporterHandle = h.handle(reporter)
	idempotencyKey, _ := commandtest.Key(h.t)
	reportNote := common.ModerationReportNote(note)
	err := shardtx.Run(ctx, h.app, commandtest.Initiator, func(tx pgx.Tx) error {
		return moderation.SubmitReport(ctx, sqlc.New(tx), moderation.Target{
			Type: targetType, Key: key, OwnerDID: owner,
			CountryShardID: commandtest.Initiator,
		}, moderation.Report{
			ReporterDID: reporter, ReporterHandle: reporterHandle,
			ReporterCountryShardID: commandtest.Initiator,
			ReasonCode:             code, Note: &reportNote, TenantID: "sgp",
			Source: "federation-command", IdempotencyKey: string(idempotencyKey),
		})
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return reporterHandle
}

// article seeds a published Article with one stored image and its post.
func (h *harness) article(author pgtype.UUID) (id, slug, imageID string) {
	h.t.Helper()
	id, err := postid.New()
	if err != nil {
		h.t.Fatal(err)
	}
	slug = "a-title-" + id[20:]
	image := commandtest.NewID(h.t)
	imageID = dbvalue.FormatUUID(image)
	h.seeded.Exec(`INSERT INTO vetchium.hub_article_image_objects
        (object_id, hub_user_did, format, byte_size, width, height,
         content_sha256, state)
        VALUES ($1, $2, 'png', 10, 640, 480, sha256('x'), 'active')`,
		image, author)
	h.seeded.Exec(`INSERT INTO vetchium.hub_articles (article_id,
            author_hub_user_did, state, slug, title, latest_version,
            first_published_at)
        VALUES ($1, $2, 'published', $3, 'A title', 1, now())`, id, author, slug)
	h.seeded.Exec(`INSERT INTO vetchium.hub_article_versions (article_id,
            version, title, body, excerpt, excerpt_truncated, reading_minutes)
        VALUES ($1, 1, 'A title', $2, 'Words', false, 1)`,
		id, "Words ![alt](article-image:"+imageID+")")
	h.seeded.Exec(`INSERT INTO vetchium.hub_posts (post_id, author_hub_user_did,
            kind, state) VALUES ($1, $2, 'article', 'live')`, id, author)
	return id, slug, imageID
}

// opening seeds a published Opening with the content that applicants see.
func (h *harness) opening(org moderationtest.Org, number int) {
	h.t.Helper()
	h.seeded.Opening(org, number, "published", false)
	h.seeded.Exec(`INSERT INTO vetchium.org_opening_contents (org_opening_id,
            slot, title, description, language, employing_country,
            work_arrangement, employment_type, positions, updated_by)
        SELECT org_opening_id, 'live', 'An Opening', 'The work', 'en', 'DE',
            'on_site', 'full_time', 1, created_by
        FROM vetchium.org_openings
        WHERE org_did = $1 AND opening_number = $2`, org.DID, number)
}

const (
	view     = "admin:view_moderation"
	moderate = "admin:moderate_content"
	remove   = "admin:delete_content"
	suspend  = "admin:suspend_accounts"
)

func hubURL(path ...string) string {
	return "https://" + hubHost + "/" + strings.Join(path, "/")
}

func TestOpenCaseByEveryReferenceIntegration(t *testing.T) {
	h := newHarness(t)
	s := h.seeded
	author := s.HubUser()
	handle := h.handle(author)
	alias := "alias-" + handle[9:]
	s.Exec(`UPDATE vetchium.hub_users SET profile_alias = $2
        WHERE hub_user_did = $1`, author, alias)
	post := s.Post(author, "post", "live")
	article, slug, _ := h.article(author)
	reply := s.Reply(author, post, "live")
	company := s.Org("active")
	h.opening(company, 1)
	s.Opening(company, 2, "draft", false)
	token := h.admin(moderate)

	references := []struct {
		targetType common.ModerationTargetType
		forms      []string
	}{
		{common.ModerationTargetHubUser,
			[]string{handle, alias, hubURL("u", handle), hubURL("u", alias)}},
		{common.ModerationTargetPost, []string{hubURL("u", handle, "posts", post)}},
		{common.ModerationTargetReply, []string{
			hubURL("u", handle, "posts", post, "replies", reply),
			hubURL("u", "someone", "articles", "any", "replies", reply),
		}},
		{common.ModerationTargetArticle, []string{
			hubURL("u", handle, "articles", slug),
			hubURL("u", alias, "posts", article),
		}},
		{common.ModerationTargetOrg,
			[]string{company.Domain, hubURL("org", company.Domain)}},
		{common.ModerationTargetOpening,
			[]string{hubURL("org", company.Domain, "openings", "1")}},
	}
	for _, test := range references {
		var first moderationspec.ModerationCaseID
		for _, form := range test.forms {
			opened := h.open(token, form)
			if first == "" {
				first = opened.CaseID
			}
			if opened.CaseID != first || opened.TargetType != test.targetType ||
				opened.State != moderationspec.CaseClosed ||
				opened.Status != moderationspec.StatusVisible ||
				opened.TotalReports != 0 || opened.Version != 1 ||
				opened.ReasonCodes == nil {
				t.Errorf("open %q = %+v", form, opened)
			}
		}
		payload := h.text(`SELECT string_agg(action || ' ' || payload::text, ';')
            FROM vetchium.audit_events WHERE entity_id = $1`, first)
		want := `admin.moderation-case.opened {"target_type": "` +
			string(test.targetType) + `"}`
		if payload != want {
			t.Errorf("audit events of %s = %s, want %s", test.targetType, payload, want)
		}
	}

	for _, reference := range []string{
		"00000000-0000000000z", "no-such-alias", "no-such.example",
		hubURL("u", handle, "posts", reply),
		hubURL("u", handle, "posts", post, "replies", post),
		hubURL("u", handle, "articles", "no-such-article"),
		hubURL("org", company.Domain, "openings", "2"),
		hubURL("org", company.Domain, "openings", "9"),
		"https://elsewhere.example/u/" + handle,
	} {
		h.refused(token, "open-moderation-case", object{"reference": reference},
			http.StatusNotFound, "moderation-target-not-found")
	}
	h.refused(token, "open-moderation-case", object{"reference": "  "},
		http.StatusBadRequest, "validation-failed")
}

func TestGetCaseShowsTheTargetAsItIsNowIntegration(t *testing.T) {
	h := newHarness(t)
	s := h.seeded
	author := s.HubUser()
	handle := h.handle(author)
	post := s.Post(author, "post", "live")
	article, slug, imageID := h.article(author)
	reply := s.Reply(author, post, "live")
	company := s.Org("active")
	h.opening(company, 1)
	token := h.admin(moderate, remove, suspend)

	postCase := h.open(token, hubURL("u", handle, "posts", post))
	s.Exec(`UPDATE vetchium.hub_posts SET body = 'Edited words' WHERE post_id = $1`, post)
	got := h.get(token, postCase.CaseID)
	if got.Content == nil || got.Account != nil || got.Content.WordsRemoved ||
		*got.Content.Body != "Edited words" || *got.Target.Excerpt != "Edited words" ||
		*got.Target.Handle != hubspec.HubHandle(handle) ||
		got.Content.Images == nil || got.Reports == nil || got.Decisions == nil ||
		!slices.Equal(got.AllowedActions,
			[]moderationspec.Action{moderationspec.ActionHide}) {
		t.Errorf("edited post = %+v %+v", got, got.Content)
	}
	s.Exec(`UPDATE vetchium.hub_posts SET state = 'removed', body = NULL,
        removed_at = now() WHERE post_id = $1`, post)
	got = h.get(token, postCase.CaseID)
	if !got.Content.WordsRemoved || got.Content.Body != nil || len(got.AllowedActions) != 0 {
		t.Errorf("removed post = %+v %+v", got, got.Content)
	}

	replyCase := h.open(token, hubURL("u", handle, "posts", post, "replies", reply))
	got = h.get(token, replyCase.CaseID)
	if *got.Content.Body != "A reply" {
		t.Errorf("reply = %+v", got.Content)
	}
	s.Exec(`UPDATE vetchium.hub_reply_texts SET state = 'removed', body = NULL,
        removed_at = now() WHERE reply_id = $1`, reply)
	got = h.get(token, replyCase.CaseID)
	if !got.Content.WordsRemoved || got.Content.Body != nil {
		t.Errorf("removed reply = %+v", got.Content)
	}

	articleCase := h.open(token, hubURL("u", handle, "articles", slug))
	got = h.get(token, articleCase.CaseID)
	if *got.Content.Title != "A title" || *got.Target.Title != "A title" ||
		len(got.Content.Images) != 1 || got.Content.Images[0].ImageID != imageID ||
		!strings.HasPrefix(got.Content.Images[0].URL,
			mediaBase+"/hub-article-images/"+imageID+"?") ||
		!strings.Contains(got.Content.Images[0].URL, "X-Amz-Expires=600&") {
		t.Errorf("article = %+v", got.Content)
	}
	s.Exec(`DELETE FROM vetchium.hub_articles WHERE article_id = $1`, article)
	s.Exec(`UPDATE vetchium.hub_posts SET state = 'removed', removed_at = now()
        WHERE post_id = $1`, article)
	got = h.get(token, articleCase.CaseID)
	if !got.Content.WordsRemoved || got.Content.Body != nil || got.Content.Title != nil {
		t.Errorf("removed article = %+v", got.Content)
	}

	openingCase := h.open(token, hubURL("org", company.Domain, "openings", "1"))
	got = h.get(token, openingCase.CaseID)
	if got.Content.Opening == nil || *got.Content.Opening.Title != "An Opening" ||
		*got.Target.Title != "An Opening" || string(*got.Target.Domain) != company.Domain {
		t.Errorf("opening = %+v %+v", got, got.Content)
	}

	s.Exec(`INSERT INTO vetchium.hub_profile_picture_objects (hub_user_did,
            format, byte_size, width, height, content_sha256, state)
        VALUES ($1, 'png', 10, 400, 400, sha256('x'), 'active')`, author)
	got = h.get(token, h.open(token, handle).CaseID)
	if got.Account == nil || got.Content != nil ||
		got.Account.State != moderationspec.CaseAccountState("active") ||
		got.Account.Plan != "hub-free-tier" || got.Account.PictureURL == nil ||
		!strings.Contains(*got.Account.PictureURL, "X-Amz-Expires=600&") ||
		!slices.Equal(got.AllowedActions,
			[]moderationspec.Action{moderationspec.ActionSuspend}) {
		t.Errorf("hub user = %+v %+v", got, got.Account)
	}
	s.Exec(`INSERT INTO vetchium.org_logo_objects (org_did, format, byte_size,
            width, height, content_sha256, state)
        VALUES ($1, 'png', 10, 128, 128, sha256('x'), 'active')`, company.DID)
	got = h.get(token, h.open(token, company.Domain).CaseID)
	if got.Account == nil || string(*got.Account.Domain) != company.Domain ||
		got.Account.Plan != "org-free-tier" || got.Account.PictureURL == nil ||
		!strings.Contains(*got.Account.PictureURL, "X-Amz-Expires=600&") {
		t.Errorf("org = %+v %+v", got, got.Account)
	}

	h.refused(token, "get-moderation-case",
		object{"case_id": dbvalue.FormatUUID(commandtest.NewID(t))},
		http.StatusNotFound, "moderation-case-not-found")
}

// listed pages through list-moderation-cases and gives those of want, in the
// order of the pages.
func (h *harness) listed(
	token string, filters object, want ...moderationspec.ModerationCaseID,
) []moderationspec.ModerationCaseID {
	h.t.Helper()
	found := []moderationspec.ModerationCaseID{}
	request := object{"limit": 2}
	for name, value := range filters {
		request[name] = value
	}
	for {
		page := call[moderationspec.ListModerationCasesResponse](
			h, token, "list-moderation-cases", request)
		for _, listed := range page.Cases {
			if slices.Contains(want, listed.CaseID) {
				found = append(found, listed.CaseID)
			}
		}
		if page.NextPaginationKey == nil {
			return found
		}
		request["pagination_key"] = *page.NextPaginationKey
	}
}

func TestListAndReadReportsIntegration(t *testing.T) {
	h := newHarness(t)
	s := h.seeded
	author := s.HubUser()
	post := s.Post(author, "post", "live")
	company := s.Org("active")
	h.opening(company, 1)
	token := h.admin(moderate)

	h.report(common.ModerationTargetPost, post, author, "V101", "first note")
	reporter := h.report(common.ModerationTargetPost, post, author, "V201", "second note")
	h.report(common.ModerationTargetOpening,
		moderation.OpeningKey(company.DID, 1), company.DID, "V302", "third note")
	postCase := h.open(token, hubURL("u", h.handle(author), "posts", post)).CaseID
	openingCase := h.open(token, hubURL("org", company.Domain, "openings", "1")).CaseID
	quietCase := h.open(token, h.handle(author)).CaseID
	all := []moderationspec.ModerationCaseID{postCase, openingCase, quietCase}

	// Newest activity first.
	if got := h.listed(token, nil, all...); !slices.Equal(got,
		[]moderationspec.ModerationCaseID{quietCase, openingCase, postCase}) {
		t.Errorf("order = %v, want %v", got, all)
	}
	decisionID := dbvalue.FormatUUID(commandtest.NewID(t))
	s.Exec(`INSERT INTO vetchium.moderation_decisions (decision_id, case_id,
            action, reason_code, internal_note, decided_by_admin_user_id,
            decided_by_email)
        VALUES ($1, $2, 'suspend', 'V402', 'why', $1, 'admin@example.com')`,
		decisionID, quietCase)
	s.Exec(`UPDATE vetchium.moderation_cases
        SET status = 'suspended', current_decision_id = $2 WHERE case_id = $1`,
		quietCase, decisionID)

	for _, test := range []struct {
		filters object
		want    []moderationspec.ModerationCaseID
	}{
		{object{"state": "open"}, []moderationspec.ModerationCaseID{openingCase, postCase}},
		{object{"state": "closed"}, []moderationspec.ModerationCaseID{quietCase}},
		{object{"target_type": "post"}, []moderationspec.ModerationCaseID{postCase}},
		{object{"reason_code": "V201"}, []moderationspec.ModerationCaseID{postCase}},
		{object{"reason_code": "V402"}, []moderationspec.ModerationCaseID{quietCase}},
		{object{"status": "suspended"}, []moderationspec.ModerationCaseID{quietCase}},
		{object{"status": "visible"},
			[]moderationspec.ModerationCaseID{openingCase, postCase}},
		{object{"state": "open", "target_type": "opening", "reason_code": "V302"},
			[]moderationspec.ModerationCaseID{openingCase}},
	} {
		if got := h.listed(token, test.filters, all...); !slices.Equal(got, test.want) {
			t.Errorf("list %v = %v, want %v", test.filters, got, test.want)
		}
	}

	first := call[moderationspec.ListModerationCasesResponse](h, token,
		"list-moderation-cases", object{"limit": 1})
	h.refused(token, "list-moderation-cases", object{
		"limit": 1, "state": "open", "pagination_key": *first.NextPaginationKey,
	}, http.StatusBadRequest, "invalid-pagination-key")

	counts := call[moderationspec.CountModerationCasesResponse](
		h, token, "count-moderation-cases", object{})
	if counts.Post < 1 || counts.Opening < 1 || counts.Total != counts.Post+
		counts.Reply+counts.Article+counts.Opening+counts.HubUser+counts.Org {
		t.Errorf("counts = %+v", counts)
	}

	page := call[moderationspec.GetModerationCaseResponse](h, token,
		"get-moderation-case", object{"case_id": postCase, "limit": 1})
	if page.OpenReports != 2 || page.TotalReports != 2 ||
		!slices.Equal(page.ReasonCodes, []common.ModerationReasonCode{"V101", "V201"}) ||
		len(page.Reports) != 1 || string(page.Reports[0].ReporterHandle) != reporter ||
		string(*page.Reports[0].Note) != "second note" || page.NextPaginationKey == nil {
		t.Fatalf("first page = %+v", page)
	}
	next := call[moderationspec.GetModerationCaseResponse](h, token,
		"get-moderation-case", object{
			"case_id": postCase, "limit": 1,
			"pagination_key": *page.NextPaginationKey,
		})
	if len(next.Reports) != 1 || string(*next.Reports[0].Note) != "first note" ||
		next.NextPaginationKey != nil {
		t.Errorf("second page = %+v", next)
	}
	h.refused(token, "get-moderation-case", object{
		"case_id": openingCase, "pagination_key": *page.NextPaginationKey,
	}, http.StatusBadRequest, "invalid-pagination-key")

	decided := h.get(token, quietCase)
	if len(decided.Decisions) != 1 || decided.Decisions[0].DecisionID != decisionID ||
		string(*decided.Decisions[0].InternalNote) != "why" ||
		decided.Decisions[0].AuthorText != nil {
		t.Errorf("decisions = %+v", decided.Decisions)
	}
}

func TestModerationPermissionsIntegration(t *testing.T) {
	h := newHarness(t)
	author := h.seeded.HubUser()
	handle := h.handle(author)
	opened := h.open(h.admin(suspend), handle)
	reads := map[string]object{
		"list-moderation-cases":  {},
		"count-moderation-cases": {},
		"get-moderation-case":    {"case_id": opened.CaseID},
	}
	for _, permission := range []string{"", "admin:view_users"} {
		token := h.admin()
		if permission != "" {
			token = h.admin(permission)
		}
		for operation, body := range reads {
			h.refused(token, operation, body,
				http.StatusForbidden, "admin-permission-required")
		}
		h.refused(token, "open-moderation-case", object{"reference": handle},
			http.StatusForbidden, "admin-permission-required")
	}
	for _, permission := range []string{view, moderate, remove, suspend} {
		token := h.admin(permission)
		for operation, body := range reads {
			if status, data := h.post(token, operation, body); status != http.StatusOK {
				t.Errorf("%s %s = %d %s", permission, operation, status, data)
			}
		}
		want := http.StatusForbidden
		if permission == moderate || permission == suspend {
			want = http.StatusOK
		}
		if status, data := h.post(token, "open-moderation-case",
			object{"reference": handle}); status != want {
			t.Errorf("%s open = %d %s, want %d", permission, status, data, want)
		}
	}
}
