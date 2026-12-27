package orgs

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	subscriptionspec "github.com/vetchium/src/typespec/orgs/subscriptions"
	"github.com/vetchium/src/typespec/problem"

	"backend/internal/apiserver"
	"backend/internal/countrytable"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/directoryclient"
	"backend/internal/federation/commands"
	"backend/internal/imagesanitize"
	orgai "backend/internal/orgs/ai"
	"backend/internal/orgs/auth"
	"backend/internal/orgs/domainverification"
	"backend/internal/orgs/listingread"
	"backend/internal/orgs/listingsearch"
	"backend/internal/orgs/signupcompletion"
	"backend/internal/orgs/workfanout"
	"backend/internal/profileclient"
	"backend/internal/publicopeningclient"
	"backend/internal/shardkeys"
	"backend/internal/workclient"
)

// Directory is the part of the global directory orgs-api reads directly;
// commands go through the signup and domain-verification services.
type Directory interface {
	CountryShardID(
		context.Context, common.CountryCode, directoryspec.TenantID,
	) (directoryspec.CountryShardID, error)
	CountryShard(
		context.Context, directoryspec.CountryShardID,
	) (directoryspec.CountryShard, error)
	ResolveOrgDomain(
		context.Context, directoryspec.ResolveOrgDomainRequest,
	) (directoryclient.OrgDomainRoute, *problem.Details, error)
	ResolveOrgSignInDomain(
		context.Context, directoryspec.ResolveOrgDomainRequest,
	) (directoryclient.OrgDomainRoute, *problem.Details, error)
}

type Server struct {
	*apiserver.Runtime
	Queries          sqlc.Querier
	Directory        Directory
	Countries        *countrytable.Table
	SignupCompletion *signupcompletion.Service
	Domains          *domainverification.Service
	// Commands sends durable commands to other tenants' aggregates.
	Commands *commands.Sender
	// ListingRead reads one provider's Listing from the tenant that holds it;
	// ListingSearch fans a search out to every tenant. ListingDeadline bounds
	// one such read or fan-out.
	ListingRead     listingread.Reader
	ListingSearch   listingsearch.Searcher
	ListingDeadline time.Duration
	// WorkRelay reads one client tenant's work for the provider; WorkFanout
	// merges the answers of every tenant.
	WorkRelay  *workclient.Client
	WorkFanout workfanout.Fanout
	// Profiles reads a Hub user's profile for an agency (MKT-PRF).
	Profiles *profileclient.Client
	// Openings reads public Openings across tenants (MKT-SRC-004).
	Openings *publicopeningclient.Client
	Signup   countrytable.Admission
	// AllowSpecialUseDomains admits signups for names such as acme.test.
	AllowSpecialUseDomains bool

	// Values below come from the shared application config.
	TenantID      string
	SessionTTL    time.Duration
	SignupTTL     time.Duration
	InvitationTTL time.Duration
	PublicBaseURL string
	// CredentialKey is the tenant's key, for what no other tenant reads:
	// pagination and object ids. Keys holds the key of each number.
	CredentialKey [32]byte
	Keys          shardkeys.Source
	Now           func() time.Time

	// OfferedPlans are the plans available in this tenant.
	OfferedPlans []subscriptionspec.Plan

	// Logos is the tenant's object store for Org logos.
	Logos LogoStorage

	// OfferLetters is the tenant's object store for offer letters.
	OfferLetters OfferLetterStorage

	// AI is nil when the tenant offers no AI.
	AI *orgai.Runtime
}

// LogoStorage stores Org logos and signs short-lived read URLs for them.
type LogoStorage interface {
	PutLogo(context.Context, pgtype.UUID, imagesanitize.Image) error
	DeleteLogo(context.Context, pgtype.UUID) error
	SignLogoGet(context.Context, pgtype.UUID) (string, error)
}

// OfferLetterStorage stores offer letters and signs short-lived read URLs
// for them.
type OfferLetterStorage interface {
	PutOfferLetter(context.Context, pgtype.UUID, []byte) error
	SignOfferLetterGet(context.Context, pgtype.UUID) (string, error)
}

// Offers reports whether this tenant offers plan.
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

func (s *Server) SessionDurations() apiserver.SessionDurations {
	return apiserver.SessionDurations{Default: s.SessionTTL}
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
