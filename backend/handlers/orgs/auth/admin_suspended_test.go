package auth

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	orgsproblem "github.com/vetchium/src/typespec/problem/orgs"

	"backend/internal/apiserver"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	orgsruntime "backend/internal/orgs"
)

// suspendedOrgLogin answers the reads of a sign-in to an Org that Vetchium
// suspended, and counts the reads of why.
type suspendedOrgLogin struct {
	sqlc.Querier
	passwordHash string
	reads        *int
}

func (s suspendedOrgLogin) GetOrgUserForLogin(
	context.Context, sqlc.GetOrgUserForLoginParams,
) (sqlc.GetOrgUserForLoginRow, error) {
	return sqlc.GetOrgUserForLoginRow{
		OrgState:     sqlc.VetchiumOrgStateAdminSuspended,
		OrgUserState: sqlc.VetchiumOrgUserStateActive,
		PasswordHash: s.passwordHash, TotpEnabled: true,
	}, nil
}

func (s suspendedOrgLogin) GetOrgSuspension(
	context.Context, string,
) (sqlc.GetOrgSuspensionRow, error) {
	*s.reads++
	return sqlc.GetOrgSuspensionRow{
		ReasonCode: dbvalue.Text("V101"), AuthorText: dbvalue.Text("Why"),
	}, nil
}

// Only the correct password learns of the suspension, before any second factor
// (MOD-ORG-002).
func TestLoginOfAdminSuspendedOrg(t *testing.T) {
	t.Parallel()
	passwordHash, err := credentials.HashPassword("long and unique password")
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	server := &orgsruntime.Server{
		Runtime: apiserver.New(nil, slog.Default()),
		Queries: suspendedOrgLogin{passwordHash: passwordHash, reads: &reads},
	}
	login := func(password string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "/api/orgs/login",
			strings.NewReader(`{"domain":"acme.example",`+
				`"email_address":"owner@acme.example","password":"`+
				password+`"}`))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		Login(server)(response, request)
		return response
	}
	wrong := login("another long password")
	if wrong.Code != http.StatusUnauthorized || reads != 0 ||
		strings.Contains(wrong.Body.String(), "suspend") {
		t.Fatalf("wrong password: %d %s, %d reads",
			wrong.Code, wrong.Body, reads)
	}
	right := login("long and unique password")
	var details orgsproblem.AdminSuspendedDetails
	if err := json.NewDecoder(right.Body).Decode(&details); err != nil {
		t.Fatal(err)
	}
	if right.Code != http.StatusForbidden ||
		details.Type != orgsproblem.AdminSuspendedError.Type ||
		details.ReasonCode == nil || *details.ReasonCode != "V101" ||
		details.AuthorText == nil || *details.AuthorText != "Why" {
		t.Fatalf("right password: %d %+v", right.Code, details)
	}
}
