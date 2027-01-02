package hub

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	subscriptionspec "github.com/vetchium/src/typespec/hub/subscriptions"

	"backend/internal/apiserver"
	"backend/internal/blocksclient"
	"backend/internal/conversationclient"
	"backend/internal/countryshards"
	"backend/internal/countrytable"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/directoryclient"
	"backend/internal/federation/commands"
	"backend/internal/hub/auth"
	"backend/internal/hub/emailchange"
	"backend/internal/hub/signupcompletion"
	"backend/internal/hubapplicationclient"
	"backend/internal/imagesanitize"
	"backend/internal/openingsearch"
	"backend/internal/postread"
	"backend/internal/postsclient"
	"backend/internal/profileclient"
	"backend/internal/profilepicture"
	"backend/internal/publicopeningclient"
	"backend/internal/publicopenings"
	"backend/internal/shardkeys"
)

type PictureStorage interface {
	Put(context.Context, pgtype.UUID, profilepicture.Sanitized) error
}

// ArticleImageStorage stores and signs the images of this tenant's authors.
type ArticleImageStorage interface {
	PutArticleImage(context.Context, pgtype.UUID, imagesanitize.Image) error
	SignArticleImageGet(context.Context, pgtype.UUID) (string, error)
}

// AccountEmailDigester is satisfied structurally by identitydigest.Key. This
// package must never import backend/internal/identitydigest directly: it is
// reachable from backend/internal/routes (hub_routes.go), which
// global-coordinator and mesh-api also import for their own unrelated
// routes, and identitydigest must never be linked into those binaries
// (GU-KEY-002). Only backend/cmd/hub-api constructs the concrete key.
type AccountEmailDigester interface {
	HubAccountEmail(address string) []byte
	ID() string
	MadeUpHubTenant(accountDigest []byte, tenants int) int
}

// OfferLetterSigner signs a short-lived read URL for an offer letter.
type OfferLetterSigner interface {
	SignOfferLetterGet(context.Context, pgtype.UUID) (string, error)
}

type Server struct {
	*apiserver.Runtime
	Countries *countrytable.Table
	// Shards says which tenant holds a stored number now (CS-TBL-004).
	Shards         *countryshards.Table
	Directory      *directoryclient.Client
	Profiles       *profileclient.Client
	Blocks         *blocksclient.Client
	Posts          *postsclient.Client
	Openings       *publicopeningclient.Client
	Applications   *hubapplicationclient.Client
	Conversations  *conversationclient.Client
	PublicOpenings publicopenings.Reader
	// OpeningSearch asks every tenant; it needs no directory.
	OpeningSearch openingsearch.Searcher
	Pictures      PictureStorage
	ArticleImages ArticleImageStorage
	// PictureURLs signs read URLs for the cards of users this tenant homes.
	PictureURLs postread.PictureSigner
	// OfferLetters signs the letters of local Orgs' offers to this tenant's
	// applicants.
	OfferLetters     OfferLetterSigner
	SignupCompletion *signupcompletion.Service
	EmailChange      *emailchange.Service
	// Commands sends durable commands to other tenants' aggregates.
	Commands *commands.Sender
	Signup   countrytable.Admission
	Queries  sqlc.Querier
	// DigestKey computes the keyed digests the global directory holds claims
	// for (GU-CFG-002); it never leaves hub-api and workers.
	DigestKey AccountEmailDigester

	// Values below come from the shared application config.
	TenantID         string
	SessionDurations apiserver.SessionDurations
	PublicBaseURL    string
	// CredentialKey is the tenant's key, for what no other tenant reads:
	// pagination and object ids. Keys holds the key of each number.
	CredentialKey [32]byte
	Keys          shardkeys.Source
	OfferedPlans  []subscriptionspec.Plan
	// ConversationWindow is how long each side's activity lets the other
	// write; Hub commands carry it to the agency (MKT-REQ-004).
	ConversationWindow time.Duration
	Now                func() time.Time
}

func (s *Server) Offers(plan subscriptionspec.Plan) bool {
	return slices.Contains(s.OfferedPlans, plan)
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

func (s *Server) HandlerRuntime() *apiserver.Runtime {
	return s.Runtime
}

func (s *Server) HandlerQueries() sqlc.Querier {
	return s.Queries
}

func (s *Server) EncryptIdempotency(
	ctx context.Context, number int32, plaintext []byte,
) ([]byte, error) {
	key, err := s.Keys.Subkey(ctx, number, "idempotency")
	if err != nil {
		return nil, err
	}
	return credentials.Encrypt(key, plaintext)
}

func (s *Server) DecryptIdempotency(
	ctx context.Context, number int32, ciphertext []byte,
) ([]byte, error) {
	key, err := s.Keys.StoredSubkey(ctx, number, "idempotency")
	if err != nil {
		return nil, err
	}
	return credentials.Decrypt(key, ciphertext)
}

func (s *Server) SessionDuration(remembered bool) time.Duration {
	return s.SessionDurations.Duration(remembered)
}
