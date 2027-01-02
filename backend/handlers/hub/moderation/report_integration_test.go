package moderation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	hubspec "github.com/vetchium/src/typespec/hub"
	federationproblem "github.com/vetchium/src/typespec/problem/federation"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/directoryclient"
	"backend/internal/directoryclient/directorytest"
	"backend/internal/federation/commands"
	"backend/internal/federation/commands/commandtest"
	hubruntime "backend/internal/hub"
	"backend/internal/hubreports"
	"backend/internal/middleware"
	"backend/internal/moderation/moderationtest"
	"backend/internal/shardkeys"
	"backend/internal/shardtest"
)

// logs collects the log records of the handler under test.
type logs struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buffer.Write(p)
}

func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buffer.String()
}

// relay stands for the tenant of an authority that this one does not home.
type relay struct {
	response commands.Response
	err      error
}

func (r *relay) Execute(
	context.Context, federationspec.RelayCommandRequest,
) (commands.Response, error) {
	return r.response, r.err
}

type harness struct {
	t        *testing.T
	owner    *pgxpool.Pool
	seeded   *moderationtest.Seeder
	handler  http.Handler
	logs     *logs
	relay    *relay
	handles  map[string]pgtype.UUID
	down     bool
	reporter pgtype.UUID
	token    string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	owner, app := commandtest.Pools(t)
	h := &harness{
		t: t, owner: owner, logs: &logs{}, relay: &relay{},
		handles: map[string]pgtype.UUID{},
		seeded:  moderationtest.New(t, owner, commandtest.Authority),
	}
	directory := httptest.NewServer(directorytest.Handler(h.directory))
	t.Cleanup(directory.Close)
	registry := commands.NewRegistry()
	hubreports.Register(registry)
	s := &hubruntime.Server{
		Runtime: apiserver.New(app, slog.New(slog.NewJSONHandler(
			h.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))),
		Queries: sqlc.New(app), TenantID: "sgp",
		Directory: directoryclient.New(
			directory.URL, "/directory", "", time.Second),
		Commands: commands.NewSender(commands.SenderConfig{
			Pool: app, TenantID: "sgp", Source: "hub-api",
			Executor: commands.NewExecutor(commands.ExecutorConfig{
				Pool: app, TenantID: "sgp", Registry: registry,
				Shards: shardtest.All("sgp"),
			}),
			Relay: h.relay,
			ResultKeys: map[commands.OwnerType]shardkeys.Source{
				commands.OwnerHubUser: shardtest.Keys{},
			},
		}),
	}
	h.handler = middleware.HubAuth(s)(Report(s))
	h.reporter, _ = commandtest.SeedHubUser(t, owner, commandtest.Initiator)
	reporterID := dbvalue.FormatUUID(h.reporter)
	h.token = "session-" + reporterID
	hash := sha256.Sum256([]byte(h.token))
	h.seeded.Exec(`INSERT INTO vetchium.hub_sessions (hub_user_did,
            session_token_hash, expires_at, country_shard_id)
        VALUES ($1, $2, now() + interval '1 hour', $3)`,
		h.reporter, hash[:], commandtest.Initiator)
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM vetchium.federation_command_ledger
             WHERE aggregate_id = $1`,
			`DELETE FROM vetchium.federation_operations
             WHERE owner_principal_id = $1`,
		} {
			_, _ = owner.Exec(context.Background(), sql, reporterID)
		}
	})
	return h
}

// directory homes the seeded handles in this tenant and holds no domain.
func (h *harness) directory(w http.ResponseWriter, r *http.Request) {
	if h.down {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	var request directoryspec.ResolveProfileSlugRequest
	_ = json.NewDecoder(r.Body).Decode(&request)
	did, known := h.handles[request.Slug]
	if !known || !strings.HasSuffix(r.URL.Path, "/resolve-profile-slug") {
		details := coordinatorproblem.DirectoryEntryNotFoundError
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(details.Status)
		_ = json.NewEncoder(w).Encode(details)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(directoryspec.ResolveProfileSlugResponse{
		HubUserDID: hubspec.HubUserDID(dbvalue.FormatUUID(did)),
		Slug:       request.Slug, Kind: directoryspec.ProfileSlugKindHandle,
		CountryShardID: directorytest.ShardOf("sgp"), CountryShardVersion: 1,
	})
}

// address names did in the directory and returns the handle.
func (h *harness) address(did pgtype.UUID) string {
	id := dbvalue.FormatUUID(did)
	handle := id[len(id)-8:] + "-" + strings.ReplaceAll(id, "-", "")[:11]
	h.handles[handle] = did
	return handle
}

func (h *harness) report(key string, body any) (int, string) {
	h.t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		h.t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost,
		"/api/hub/moderation/report", bytes.NewReader(payload))
	request.Header.Set("Authorization", "Bearer "+h.token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", key)
	response := httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)
	return response.Code, response.Body.String()
}

func (h *harness) sent() int {
	h.t.Helper()
	var n int
	if err := h.owner.QueryRow(context.Background(), `SELECT count(*)
        FROM vetchium.hub_sent_reports WHERE hub_user_did = $1`,
		h.reporter).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h *harness) reports() int {
	h.t.Helper()
	var n int
	if err := h.owner.QueryRow(context.Background(), `SELECT count(*)
        FROM vetchium.moderation_reports WHERE reporter_hub_user_did = $1`,
		h.reporter).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func key(t *testing.T) string {
	value, _ := commandtest.Key(t)
	return string(value)
}

type object = map[string]any

func request(target object) object {
	return object{"target": target, "reason_code": "V101"}
}

const note = "a private reporter note"

func TestReportStoresEachTargetTypeIntegration(t *testing.T) {
	h := newHarness(t)
	s := h.seeded
	author := s.HubUser()
	handle := h.address(author)
	post := s.Post(author, "post", "live")
	article := s.Post(author, "article", "live")
	reply := s.Reply(author, post, "live")
	s.ThreadReply(author, post, reply)
	company := s.Org("active")
	s.Opening(company, 1, "published", false)

	targets := map[string]object{
		"post":    {"type": "post", "owner": handle, "post_id": post},
		"article": {"type": "article", "owner": handle, "post_id": article},
		"reply": {"type": "reply", "owner": handle, "post_id": post,
			"reply_id": reply},
		"opening": {"type": "opening", "domain": company.Domain,
			"opening_number": 1},
		"hub_user": {"type": "hub_user", "address": handle},
		"org":      {"type": "org", "domain": company.Domain},
	}
	stored := 0
	for name, target := range targets {
		t.Run(name, func(t *testing.T) {
			body := request(target)
			body["note"] = note
			requestKey := key(t)
			for range 2 {
				if status, response := h.report(requestKey, body); status != 202 {
					t.Fatalf("report = %d %s", status, response)
				}
			}
			// A second report while the first is open adds nothing.
			if status, response := h.report(key(t), body); status != 202 {
				t.Fatalf("second report = %d %s", status, response)
			}
			stored++
			if h.reports() != stored || h.sent() != 2*stored {
				t.Fatalf("reports = %d, sent = %d, want %d and %d",
					h.reports(), h.sent(), stored, 2*stored)
			}
			body["reason_code"] = "V102"
			status, response := h.report(requestKey, body)
			if status != 409 ||
				!strings.Contains(response, "idempotency-key-conflict") {
				t.Fatalf("changed replay = %d %s", status, response)
			}
		})
	}
	if strings.Contains(h.logs.String(), note) {
		t.Fatal("a log holds the note")
	}
}

func TestReportRefusalsIntegration(t *testing.T) {
	h := newHarness(t)
	s := h.seeded
	author := s.HubUser()
	handle := h.address(author)
	post := s.Post(author, "post", "live")
	removed := s.Post(author, "post", "removed")
	hidden := s.Reply(author, post, "hidden")
	s.ThreadReply(author, post, hidden)
	s.Exec(`UPDATE vetchium.hub_post_replies SET state = 'hidden_by_owner'
        WHERE reply_id = $1`, hidden)

	own := h.address(h.reporter)
	mine := moderationtest.New(t, h.owner, commandtest.Initiator)
	ownPost := mine.Post(h.reporter, "post", "live")
	ownReply := mine.Reply(h.reporter, post, "live")
	s.ThreadReply(h.reporter, post, ownReply)

	for name, c := range map[string]struct {
		target object
		status int
		kind   string
	}{
		"own profile": {object{"type": "hub_user", "address": own},
			422, hubproblem.ReportOwnTargetError.Type},
		"own post": {object{"type": "post", "owner": own, "post_id": ownPost},
			422, hubproblem.ReportOwnTargetError.Type},
		"own reply": {object{"type": "reply", "owner": handle,
			"post_id": post, "reply_id": ownReply},
			422, hubproblem.ReportOwnTargetError.Type},
		"unknown address": {object{"type": "hub_user",
			"address": "nobody00-0123456789a"},
			404, hubproblem.ReportTargetNotFoundError.Type},
		"removed post": {object{"type": "post", "owner": handle,
			"post_id": removed},
			404, hubproblem.ReportTargetNotFoundError.Type},
		"reply hidden by the post owner": {object{"type": "reply",
			"owner": handle, "post_id": post, "reply_id": hidden},
			404, hubproblem.ReportTargetNotFoundError.Type},
		"unknown domain": {object{"type": "org", "domain": "nobody.example"},
			404, hubproblem.ReportTargetNotFoundError.Type},
	} {
		t.Run(name, func(t *testing.T) {
			status, response := h.report(key(t), request(c.target))
			if status != c.status || !strings.Contains(response, c.kind) {
				t.Fatalf("report = %d %s", status, response)
			}
			if h.sent() != 0 || h.reports() != 0 {
				t.Fatalf("sent = %d, reports = %d", h.sent(), h.reports())
			}
		})
	}

	h.down = true
	status, response := h.report(key(t),
		request(object{"type": "hub_user", "address": handle}))
	if status != 503 ||
		!strings.Contains(response, hubproblem.ReportUnavailableError.Type) {
		t.Fatalf("directory down = %d %s", status, response)
	}
}

func TestReportDailyLimitIntegration(t *testing.T) {
	h := newHarness(t)
	author := h.seeded.HubUser()
	target := request(object{"type": "hub_user", "address": h.address(author)})
	for range hubreports.DailyLimit - 1 {
		h.seeded.Exec(`INSERT INTO vetchium.hub_sent_reports
                (sent_report_id, hub_user_did, country_shard_id)
            VALUES (gen_random_uuid(), $1, $2)`,
			h.reporter, commandtest.Initiator)
	}
	if status, response := h.report(key(t), target); status != 202 {
		t.Fatalf("20th report = %d %s", status, response)
	}
	status, response := h.report(key(t), target)
	if status != 429 ||
		!strings.Contains(response, hubproblem.ReportLimitReachedError.Type) {
		t.Fatalf("21st report = %d %s", status, response)
	}
	if h.sent() != hubreports.DailyLimit {
		t.Fatalf("sent = %d", h.sent())
	}
}

// The directory knows an account that this tenant does not home, so the
// command goes to the relay.
func TestReportToAnotherTenantIntegration(t *testing.T) {
	h := newHarness(t)
	target := request(object{"type": "hub_user",
		"address": h.address(commandtest.NewID(t))})
	rejected := func(kind string) commands.Response {
		return commands.Response{
			Status: 404,
			Body:   json.RawMessage(`{"type":"` + kind + `","status":404}`),
		}
	}
	for name, c := range map[string]struct {
		relay  relay
		status int
		sent   int
	}{
		"taken": {relay{response: commands.Response{
			Status: 200, Body: json.RawMessage(`{}`)}}, 202, 1},
		"not there": {relay{response: rejected(
			hubproblem.ReportTargetNotFoundError.Type)}, 404, 0},
		"unknown account": {relay{response: rejected(
			federationproblem.AuthorityNotFoundError.Type)}, 404, 0},
		"not reached":     {relay{err: commands.ErrNotSent}, 503, 0},
		"outcome unknown": {relay{err: commands.ErrOutcomeUnknown}, 202, 1},
	} {
		t.Run(name, func(t *testing.T) {
			*h.relay = c.relay
			before := h.sent()
			status, response := h.report(key(t), target)
			if status != c.status {
				t.Fatalf("report = %d %s", status, response)
			}
			if h.sent()-before != c.sent {
				t.Fatalf("sent = %d, want %d", h.sent()-before, c.sent)
			}
		})
	}
}
