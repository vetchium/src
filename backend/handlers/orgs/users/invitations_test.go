package users

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/db/sqlc"
)

type recordingInvitations struct {
	steps    []string
	checkErr error
	lockErr  error
}

func (s *recordingInvitations) CheckOrgInvitationToken(
	context.Context, []byte,
) (pgtype.UUID, error) {
	s.steps = append(s.steps, "check")
	return pgtype.UUID{}, s.checkErr
}

func (s *recordingInvitations) LockOrgForInvitation(
	context.Context, []byte,
) (sqlc.LockOrgForInvitationRow, error) {
	s.steps = append(s.steps, "lock")
	return sqlc.LockOrgForInvitationRow{OrgPlanOid: "org-free-tier"}, s.lockErr
}

func (s *recordingInvitations) AcceptOrgInvitation(
	context.Context, sqlc.AcceptOrgInvitationParams,
) (sqlc.AcceptOrgInvitationRow, error) {
	s.steps = append(s.steps, "accept")
	return sqlc.AcceptOrgInvitationRow{Result: "accepted"}, nil
}

func TestInvitationAcceptanceHashesBeforeTheOrgLock(t *testing.T) {
	tests := []struct {
		name   string
		store  recordingInvitations
		want   []string
		status int
	}{
		{name: "live invitation", want: []string{"check", "hash", "lock", "accept"},
			status: http.StatusCreated},
		{name: "unknown token", store: recordingInvitations{checkErr: pgx.ErrNoRows},
			want: []string{"check"}, status: http.StatusUnauthorized},
		{name: "cancelled between the check and the lock",
			store:  recordingInvitations{lockErr: pgx.ErrNoRows},
			want:   []string{"check", "hash", "lock"},
			status: http.StatusUnauthorized},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := test.store
			response, refused, err := invitationAcceptance{
				Hash: func(string) (string, error) {
					store.steps = append(store.steps, "hash")
					return "hash", nil
				},
			}.run(context.Background(), &store)
			if err != nil {
				t.Fatal(err)
			}
			status := response.Status
			if refused != nil {
				status = refused.Details.ProblemDetails().Status
			}
			if !slices.Equal(store.steps, test.want) || status != test.status {
				t.Fatalf("steps = %v status = %d, want %v %d",
					store.steps, status, test.want, test.status)
			}
		})
	}
}
