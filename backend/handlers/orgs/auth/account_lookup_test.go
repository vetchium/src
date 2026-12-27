package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	directoryspec "github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/orgs"
	"github.com/vetchium/src/typespec/problem"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"

	"backend/internal/apiserver"
	"backend/internal/directoryclient"
	orgsruntime "backend/internal/orgs"
)

// signInLookup answers only the sign-in read: find-org must not use the read
// that reports a released domain as free.
type signInLookup struct {
	orgsruntime.Directory
	details *problem.Details
	err     error
}

func (s signInLookup) ResolveOrgSignInDomain(
	_ context.Context, request directoryspec.ResolveOrgDomainRequest,
) (directoryclient.OrgDomainRoute, *problem.Details, error) {
	if request.Domain != orgs.OrgDomain("example.com") {
		return directoryclient.OrgDomainRoute{}, nil, errors.New("not normalized")
	}
	return directoryclient.OrgDomainRoute{HomeTenantID: "usa1"}, s.details, s.err
}

func TestFindOrg(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		lookup signInLookup
		body   string
		status int
		want   string
	}{
		{name: "found", status: 200, want: `{"tenant_id":"usa1"}`},
		{
			name: "unknown domain", status: 404, want: "org-domain-unknown",
			lookup: signInLookup{details: &coordinatorproblem.DirectoryEntryNotFoundError},
		},
		{
			name: "directory problem", status: 503, want: "account-lookup-unavailable",
			lookup: signInLookup{details: &problem.InternalServerError},
		},
		{
			name: "directory failure", status: 503, want: "account-lookup-unavailable",
			lookup: signInLookup{err: errors.New("unreachable")},
		},
		{
			name: "invalid domain", body: `{"domain":"x"}`,
			status: 400, want: "domain",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			body := test.body
			if body == "" {
				body = `{"domain":" Example.COM "}`
			}
			request := httptest.NewRequest(
				http.MethodPost, "/api/orgs/find-org", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			FindOrg(&orgsruntime.Server{
				Runtime: apiserver.New(nil, slog.Default()), Directory: test.lookup,
			})(response, request)
			if response.Code != test.status ||
				!strings.Contains(response.Body.String(), test.want) {
				t.Fatalf("response = %d %s", response.Code, response.Body)
			}
		})
	}
}
