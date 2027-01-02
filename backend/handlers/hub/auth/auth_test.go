package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	hubauth "github.com/vetchium/src/typespec/hub/auth"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	hubruntime "backend/internal/hub"
	hubauthn "backend/internal/hub/auth"
)

type hubDBStub struct {
	sqlc.Querier
	signupDetails func(context.Context, []byte) (string, error)
	getUser       func(context.Context, string) (sqlc.GetHubUserForLoginRow, error)
	createSession func(context.Context, sqlc.CreateHubSessionParams) (
		sqlc.CreateHubSessionRow, error,
	)
	getSuspension func(context.Context, string) (
		sqlc.GetHubUserSuspensionRow, error,
	)
}

func (s *hubDBStub) GetHubUserSuspension(
	ctx context.Context, key string,
) (sqlc.GetHubUserSuspensionRow, error) {
	return s.getSuspension(ctx, key)
}

func (s *hubDBStub) GetHubUserForLogin(
	ctx context.Context, email string,
) (sqlc.GetHubUserForLoginRow, error) {
	return s.getUser(ctx, email)
}

func (s *hubDBStub) CreateHubSession(
	ctx context.Context, arg sqlc.CreateHubSessionParams,
) (sqlc.CreateHubSessionRow, error) {
	return s.createSession(ctx, arg)
}

func (s *hubDBStub) GetHubSignupDetails(
	ctx context.Context, tokenHash []byte,
) (string, error) {
	return s.signupDetails(ctx, tokenHash)
}

func TestLoginSessionDurations(t *testing.T) {
	now := time.Date(2026, 8, 25, 10, 0, 0, 0, time.UTC)
	passwordHash, err := credentials.HashPassword("long and unique password")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name       string
		remembered bool
		duration   time.Duration
	}{
		{name: "browser session", duration: 24 * time.Hour},
		{name: "remembered session", remembered: true, duration: 265 * 24 * time.Hour},
	} {
		t.Run(test.name, func(t *testing.T) {
			did := hubTestUUID(1)
			db := &hubDBStub{}
			db.getUser = func(
				_ context.Context, email string,
			) (sqlc.GetHubUserForLoginRow, error) {
				if email != "person@example.com" {
					t.Fatalf("normalized email = %q", email)
				}
				return sqlc.GetHubUserForLoginRow{
					HubUserDid: did, Handle: "perso-00000000000000000000000000000001",
					PasswordHash:      passwordHash,
					HubUserState:      sqlc.VetchiumHubUserStateActive,
					PreferredLanguage: "de-DE", ResidentCountry: "DE",
				}, nil
			}
			db.createSession = func(
				_ context.Context, arg sqlc.CreateHubSessionParams,
			) (sqlc.CreateHubSessionRow, error) {
				if arg.Remembered != test.remembered ||
					arg.ExpiresAt.Time != now.Add(test.duration) ||
					len(arg.SessionTokenHash) != 32 {
					t.Fatalf("session params = %+v", arg)
				}
				return sqlc.CreateHubSessionRow{ExpiresAt: arg.ExpiresAt}, nil
			}
			body := `{"email_address":" PERSON@example.com ",` +
				`"password":"long and unique password","remember_me":` +
				map[bool]string{false: "false", true: "true"}[test.remembered] + `}`
			response := hubJSONRequest(t, Login(hubTestServer(db, now)), body)
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
			}
			var payload hubauth.LoginAuthenticatedResponse
			if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			if payload.SessionExpiresAt != now.Add(test.duration) ||
				payload.PreferredLanguage != "de-DE" ||
				payload.ResidentCountry != "DE" || len(payload.SessionToken) < 32 {
				t.Fatalf("response = %+v", payload)
			}
		})
	}
}

// A suspension and its reason show only after the correct password
// (MOD-USR-002).
func TestLoginOfSuspendedUser(t *testing.T) {
	passwordHash, err := credentials.HashPassword("long and unique password")
	if err != nil {
		t.Fatal(err)
	}
	did := hubTestUUID(1)
	var reads int
	db := &hubDBStub{
		getUser: func(context.Context, string) (sqlc.GetHubUserForLoginRow, error) {
			return sqlc.GetHubUserForLoginRow{
				HubUserDid: did, PasswordHash: passwordHash,
				HubUserState: sqlc.VetchiumHubUserStateDisabled,
			}, nil
		},
		getSuspension: func(
			_ context.Context, key string,
		) (sqlc.GetHubUserSuspensionRow, error) {
			reads++
			if key != dbvalue.FormatUUID(did) {
				t.Fatalf("target key = %q", key)
			}
			return sqlc.GetHubUserSuspensionRow{
				ReasonCode: dbvalue.Text("V101"),
				AuthorText: dbvalue.Text("Why"),
			}, nil
		},
	}
	login := func(password string) *httptest.ResponseRecorder {
		return hubJSONRequest(t, Login(hubTestServer(db, time.Now())),
			`{"email_address":"person@example.com","password":"`+password+`"}`)
	}
	wrong := login("another long password")
	if wrong.Code != http.StatusUnauthorized || reads != 0 ||
		strings.Contains(wrong.Body.String(), "disabled") ||
		strings.Contains(wrong.Body.String(), "V101") {
		t.Fatalf("wrong password: %d %s, %d reads",
			wrong.Code, wrong.Body.String(), reads)
	}
	right := login("long and unique password")
	var details hubproblem.HubUserDisabledDetails
	if err := json.NewDecoder(right.Body).Decode(&details); err != nil {
		t.Fatal(err)
	}
	if details.Type != hubproblem.HubUserDisabledError.Type ||
		details.ReasonCode == nil || *details.ReasonCode != "V101" ||
		details.AuthorText == nil || *details.AuthorText != "Why" {
		t.Fatalf("right password: %d %+v", right.Code, details)
	}
}

func TestLoginValidatesRequest(t *testing.T) {
	response := hubJSONRequest(
		t, Login(hubTestServer(&hubDBStub{}, time.Now())),
		`{"email_address":"invalid","password":""}`,
	)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Content-Type") != problem.MediaType {
		t.Fatalf("content type = %q", response.Header().Get("Content-Type"))
	}
	var details problem.Details
	if err := json.NewDecoder(response.Body).Decode(&details); err != nil {
		t.Fatal(err)
	}
	if details.Type != "vetchium-problem-details/validation-failed" ||
		len(details.Fields) != 2 {
		t.Fatalf("problem = %+v", details)
	}
}

func hubJSONRequest(
	t *testing.T, handler http.Handler, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(
		http.MethodPost, "/api/hub/login", bytes.NewBufferString(body),
	)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func hubTestServer(db sqlc.Querier, now time.Time) *hubruntime.Server {
	return &hubruntime.Server{
		Runtime: apiserver.New(
			nil, slog.New(slog.NewTextHandler(io.Discard, nil)),
		),
		Queries: db, TenantID: "test",
		SessionDurations: apiserver.SessionDurations{
			Default: 24 * time.Hour, Remembered: 265 * 24 * time.Hour,
		},
		CredentialKey: hubauthn.DeriveCredentialKey("test", "secret"),
		Now:           func() time.Time { return now },
	}
}

func hubTestUUID(last byte) pgtype.UUID {
	value := [16]byte{6: 0x70, 8: 0x80, 15: last}
	return pgtype.UUID{Bytes: value, Valid: true}
}

func TestGetSignupDetails(t *testing.T) {
	token := strings.Repeat("t", 64)
	body := `{"signup_token":"` + token + `"}`
	for _, test := range []struct {
		name   string
		body   string
		err    error
		status int
	}{
		{name: "usable link", body: body, status: http.StatusOK},
		{
			name: "spent link", body: body,
			err: pgx.ErrNoRows, status: http.StatusUnauthorized,
		},
		{
			name: "database failure", body: body,
			err: errors.New("unavailable"), status: http.StatusInternalServerError,
		},
		{
			name: "invalid token", body: `{"signup_token":"short"}`,
			status: http.StatusBadRequest,
		},
		{name: "invalid JSON", body: `{`, status: http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := &hubDBStub{signupDetails: func(
				_ context.Context, hash []byte,
			) (string, error) {
				if !bytes.Equal(hash, credentials.TokenHash(token)) {
					t.Fatalf("token hash = %x", hash)
				}
				return "person@example.com", test.err
			}}
			response := hubJSONRequest(
				t, GetSignupDetails(hubTestServer(db, time.Now())), test.body,
			)
			if response.Code != test.status {
				t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
			}
			if test.status != http.StatusOK {
				if strings.Contains(response.Body.String(), "person@example.com") {
					t.Fatal("refusal disclosed the address")
				}
				if test.status == http.StatusUnauthorized &&
					response.Header().Get("WWW-Authenticate") != hubauthn.SignupChallenge {
					t.Fatalf("challenge = %q", response.Header().Get("WWW-Authenticate"))
				}
				return
			}
			var payload hubauth.SignupDetailsResponse
			if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			if payload.EmailAddress != "person@example.com" ||
				response.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("response = %+v, headers = %v", payload, response.Header())
			}
		})
	}
}
