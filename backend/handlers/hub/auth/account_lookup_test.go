package auth

import (
	"bytes"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"backend/internal/apiserver"
	"backend/internal/countrytable"
	"backend/internal/directoryclient"
	hubruntime "backend/internal/hub"
	"backend/internal/identitydigest"
)

func TestFindHubAccount(t *testing.T) {
	const address = "person@example.com"
	digest := identitydigest.NewKey("test secret")
	tenants := []countrytable.Tenant{
		{TenantID: "sgp"}, {TenantID: "usa1"}, {TenantID: "deu"},
	}
	madeUp := tenants[digest.MadeUpHubTenant(
		digest.HubAccountEmail(address), len(tenants))].TenantID
	// The account is in a tenant that the made-up answer is not.
	home := tenants[0].TenantID
	if home == madeUp {
		home = tenants[1].TenantID
	}
	shard := `{"country_shard_id":101,"data_country":"IN","tenant_id":"` +
		home + `","version":1}`
	answer := func(w http.ResponseWriter, status int, body string) {
		if status == http.StatusOK {
			w.Header().Set("Content-Type", "application/json")
		} else {
			w.Header().Set("Content-Type", "application/problem+json")
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}

	for _, test := range []struct {
		name       string
		status     int
		body       string
		wantStatus int
		wantTenant string
	}{
		{
			name: "known address", status: http.StatusOK,
			body:       `{"country_shard_id":101,"country_shard_version":1}`,
			wantStatus: http.StatusOK, wantTenant: home,
		},
		{
			name: "unknown address", status: http.StatusNotFound,
			body: `{"type":"vetchium-problem-details/directory-entry-not-found",` +
				`"title":"t","status":404,"detail":"d"}`,
			wantStatus: http.StatusOK, wantTenant: madeUp,
		},
		{
			name: "digest key mismatch", status: http.StatusConflict,
			body: `{"type":"vetchium-problem-details/directory-digest-key-mismatch",` +
				`"title":"t","status":409,"detail":"d"}`,
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name: "directory failure", status: http.StatusBadGateway, body: `x`,
			wantStatus: http.StatusServiceUnavailable,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			relay := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					if strings.HasSuffix(r.URL.Path, "/list-country-shards") {
						answer(w, http.StatusOK, `{"country_shards":[`+shard+`]}`)
						return
					}
					answer(w, test.status, test.body)
				}))
			defer relay.Close()
			var logs bytes.Buffer
			s := &hubruntime.Server{
				Runtime: apiserver.New(nil, slog.New(slog.NewTextHandler(&logs, nil))),
				Countries: &countrytable.Table{
					DefaultTenant: "sgp", Tenants: tenants,
				},
				Directory: directoryclient.New(
					relay.URL, "", "credential", time.Second),
				DigestKey: digest,
			}
			request := httptest.NewRequest(http.MethodPost, "/api/hub/find-hub-account",
				strings.NewReader(`{"email_address":" Person@Example.com "}`))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			FindHubAccount(s)(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("status = %d: %s", response.Code, response.Body)
			}
			body := strings.TrimSpace(response.Body.String())
			if test.wantTenant != "" {
				want := `{"tenant_id":"` + test.wantTenant + `"}`
				if body != want || response.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("response = %s %v", body, response.Header())
				}
			} else if !strings.Contains(body, "account-lookup-unavailable") {
				t.Fatalf("response = %s", body)
			}
			hidden := []string{
				address, "Person@Example.com",
				hex.EncodeToString(digest.HubAccountEmail(address)),
			}
			if slices.ContainsFunc(hidden, func(value string) bool {
				return strings.Contains(logs.String(), value)
			}) {
				t.Fatalf("the log names the address: %s", logs.String())
			}
		})
	}
}
