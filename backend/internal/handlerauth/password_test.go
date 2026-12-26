package handlerauth

import (
	"context"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/problem"

	"backend/internal/db/sqlc"
)

// The hash is slow, so it runs before the user's row is locked, and only for a
// token that a read accepted.
func TestPasswordResetHashesBeforeTheLock(t *testing.T) {
	tests := []struct {
		name    string
		resolve error
		want    []string
	}{
		{name: "live token", want: []string{"resolve", "hash", "lock", "complete"}},
		{name: "unknown token", resolve: pgx.ErrNoRows, want: []string{"resolve"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var steps []string
			real := hashPassword
			t.Cleanup(func() { hashPassword = real })
			hashPassword = func(string) (string, error) {
				steps = append(steps, "hash")
				return "hash", nil
			}
			_, _, err := PasswordReset{
				InvalidToken: problem.Details{},
				ResolveUser: func(context.Context, *sqlc.Queries, []byte) (pgtype.UUID, error) {
					steps = append(steps, "resolve")
					return pgtype.UUID{}, test.resolve
				},
				LockUser: func(context.Context, *sqlc.Queries, pgtype.UUID) error {
					steps = append(steps, "lock")
					return nil
				},
				Complete: func(context.Context, *sqlc.Queries, CompletedPasswordReset) (bool, error) {
					steps = append(steps, "complete")
					return true, nil
				},
			}.Run(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(steps, test.want) {
				t.Fatalf("steps = %v, want %v", steps, test.want)
			}
		})
	}
}
