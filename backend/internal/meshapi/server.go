package meshapi

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"

	"backend/internal/apiserver"
	"backend/internal/articles"
	"backend/internal/blocksclient"
	"backend/internal/conversationclient"
	"backend/internal/db/sqlc"
	"backend/internal/directoryclient"
	"backend/internal/federation/commands"
	"backend/internal/federation/events"
	"backend/internal/federation/msgcheck"
	"backend/internal/hubapplicationclient"
	"backend/internal/listingclient"
	"backend/internal/listings"
	"backend/internal/openingsearch"
	"backend/internal/postsclient"
	"backend/internal/profileclient"
	"backend/internal/providerwork"
	"backend/internal/publicopeningclient"
	"backend/internal/publicopenings"
	"backend/internal/workclient"
)

type PictureSigner interface {
	SignGet(context.Context, pgtype.UUID) (string, error)
}

// OfferLetterSigner signs a short-lived read URL for an offer letter.
type OfferLetterSigner interface {
	SignOfferLetterGet(context.Context, pgtype.UUID) (string, error)
}

// CommandPeers sends a command to another tenant's peer listener.
type CommandPeers interface {
	Execute(
		context.Context, directoryspec.TenantID,
		federationspec.ExecuteCommandRequest,
	) (commands.PeerOutcome, error)
}

// EventPeers delivers outbox events to another tenant's peer listener in one
// call and answers each, in order.
type EventPeers interface {
	DeliverBatch(
		context.Context, directoryspec.TenantID,
		[]federationspec.DeliverEventRequest,
	) ([]events.Delivery, error)
}

type Server struct {
	*apiserver.Runtime

	// Values below come from the shared application config.
	TenantID       string
	Directory      *directoryclient.Client
	Profiles       *profileclient.Client
	Blocks         *blocksclient.Client
	Posts          *postsclient.Client
	Openings       *publicopeningclient.Client
	Applications   *hubapplicationclient.Client
	PublicOpenings publicopenings.Reader
	// OpeningSearch answers this tenant's Opening search; Openings asks
	// another tenant's peer.
	OpeningSearch openingsearch.Reader
	// ListingPeers reads another tenant's Listings; PublicListings this
	// tenant's.
	ListingPeers   *listingclient.Client
	PublicListings listings.Reader
	// WorkPeers reads another tenant's provider work; ProviderWork answers
	// this tenant's own.
	WorkPeers         *workclient.Client
	ConversationPeers *conversationclient.Client
	ProviderWork      providerwork.Reader
	Pictures          PictureSigner
	// ArticleImages signs the images of this tenant's authors.
	ArticleImages articles.ImageSigner
	OfferLetters  OfferLetterSigner
	Queries       sqlc.Querier
	Credential    string
	Commands      *commands.Executor
	CommandPeers  CommandPeers
	Events        *events.Receiver
	// Shards gives the tenant of a number, and loads the table again for a
	// message that the copy refuses.
	Shards     msgcheck.Table
	EventPeers EventPeers
}
