package admin

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/admin/auth"
	"backend/internal/apiserver"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
)

// MediaSigner signs the read links of what a moderation case shows.
type MediaSigner interface {
	SignGet(context.Context, pgtype.UUID) (string, error)
	SignLogoReviewGet(context.Context, pgtype.UUID) (string, error)
	SignArticleImageReviewGet(context.Context, pgtype.UUID) (string, error)
}

type Server struct {
	*apiserver.Runtime

	Queries sqlc.Querier
	Media   MediaSigner
	// HubHost is the host of the Hub portal's URLs, which an administrator
	// pastes to open a case (MOD-CAS-006).
	HubHost string

	// Values below come from the shared application config.
	TenantID         string
	SessionDurations apiserver.SessionDurations
	CredentialKey    [32]byte
	Now              func() time.Time
}

func (s *Server) CurrentTime() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Server) CredentialSubkey(purpose string) [32]byte {
	return auth.DeriveCredentialSubkey(s.CredentialKey, purpose)
}

func (s *Server) SessionDuration(remembered bool) time.Duration {
	return s.SessionDurations.Duration(remembered)
}

func (s *Server) HandlerRuntime() *apiserver.Runtime {
	return s.Runtime
}

func (s *Server) HandlerQueries() sqlc.Querier {
	return s.Queries
}

// The secrets of admins use the tenant's key, whatever the number
// (CS-KEY-002).
func (s *Server) EncryptIdempotency(
	_ context.Context, _ int32, plaintext []byte,
) ([]byte, error) {
	return credentials.Encrypt(s.CredentialSubkey("idempotency"), plaintext)
}

func (s *Server) DecryptIdempotency(
	_ context.Context, _ int32, ciphertext []byte,
) ([]byte, error) {
	return credentials.Decrypt(s.CredentialSubkey("idempotency"), ciphertext)
}
