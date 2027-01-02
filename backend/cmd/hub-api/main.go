package main

import (
	"fmt"
	"log/slog"
	"net/http"

	directoryspec "github.com/vetchium/src/typespec/directory"

	"backend/internal/answercache"
	"backend/internal/apiserver"
	"backend/internal/appconfig"
	"backend/internal/blocksclient"
	"backend/internal/conversationclient"
	"backend/internal/countrytable"
	"backend/internal/db"
	dbsqlc "backend/internal/db/sqlc"
	"backend/internal/directoryclient"
	"backend/internal/federation/commandkinds"
	"backend/internal/federation/commands"
	hubruntime "backend/internal/hub"
	hubauthn "backend/internal/hub/auth"
	"backend/internal/hub/emailchange"
	"backend/internal/hub/signupcompletion"
	"backend/internal/hubapplicationclient"
	"backend/internal/identitydigest"
	"backend/internal/metrics"
	"backend/internal/middleware"
	"backend/internal/objectstorage"
	"backend/internal/openingsearch"
	"backend/internal/postsclient"
	"backend/internal/profileclient"
	"backend/internal/publicopeningclient"
	"backend/internal/publicopenings"
	"backend/internal/routes"
	"backend/internal/service"
	"backend/internal/shardkeys"
)

func main() {
	service.Main("hub-api", run)
}

func run(log *slog.Logger, address string) error {
	cfg, err := appconfig.Load()
	if err != nil {
		return err
	}
	databaseURL, err := cfg.Database.URL()
	if err != nil {
		return err
	}
	credentialSecret, err := appconfig.HubCredentialSecret()
	if err != nil {
		return err
	}
	digestSecret, err := appconfig.IdentityDigestSecret()
	if err != nil {
		return err
	}
	digestKey := identitydigest.NewKey(digestSecret)
	countries, err := countrytable.Load(cfg.CountryTableFile)
	if err != nil {
		return err
	}
	// The country table, mirrored in the portals, decides which regions are
	// offered; this setting decides whether signup is actually served.
	// Disagreement would send visitors to a region that then refuses them, so
	// refuse to start instead.
	if countries.HubSignupEnabled(cfg.TenantID) != cfg.HubAPIServer.Signup.Enabled {
		return fmt.Errorf(
			"country table says enabled=%t for %q but hubAPIServer.signup.enabled is %t",
			countries.HubSignupEnabled(cfg.TenantID), cfg.TenantID,
			cfg.HubAPIServer.Signup.Enabled,
		)
	}
	meshCredential, err := cfg.MeshAPIServer.Credential()
	if err != nil {
		return err
	}
	globalDirectory := directoryclient.New(
		cfg.MeshAPIServer.BaseURL, directoryclient.MeshPrefix,
		meshCredential, cfg.MeshAPIServer.RequestTimeout,
	)
	profiles := profileclient.NewRelay(
		cfg.MeshAPIServer.BaseURL, meshCredential,
		cfg.MeshAPIServer.RequestTimeout,
	)
	blocks := blocksclient.NewRelay(
		cfg.MeshAPIServer.BaseURL, meshCredential,
		cfg.MeshAPIServer.RequestTimeout,
	)
	posts := postsclient.NewRelay(
		cfg.MeshAPIServer.BaseURL, meshCredential,
		cfg.MeshAPIServer.RequestTimeout,
	)
	openings := publicopeningclient.NewRelay(
		cfg.MeshAPIServer.BaseURL, meshCredential,
		cfg.MeshAPIServer.RequestTimeout,
	)
	applications := hubapplicationclient.NewRelay(
		cfg.MeshAPIServer.BaseURL, meshCredential,
		cfg.MeshAPIServer.RequestTimeout,
	)
	conversations := conversationclient.NewRelay(
		cfg.MeshAPIServer.BaseURL, meshCredential,
		cfg.MeshAPIServer.RequestTimeout,
	)
	accessKey, secretKey, err := cfg.ObjectStorage.Credentials()
	if err != nil {
		return err
	}
	pictures, err := objectstorage.New(
		cfg.ObjectStorage.PrivateBaseURL, cfg.ObjectStorage.MediaBaseURL,
		accessKey, secretKey,
	)
	if err != nil {
		return err
	}
	log = service.WithTenant(log, cfg.TenantID)

	ctx, stop := service.SignalContext()
	defer stop()

	pool, err := db.Connect(ctx, databaseURL, cfg.Database.MaxConnections.HubAPI, log)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := pictures.EnsureBucket(ctx); err != nil {
		return err
	}

	shards := globalDirectory.UseTenantCopy(pool, cfg.TenantID, "hub-api", log)
	hubCredentialKey := hubauthn.DeriveCredentialKey(cfg.TenantID, credentialSecret)
	keys := shardkeys.New(shardkeys.Config{
		Database: pool, Portal: shardkeys.Hub,
		TenantSubkey: func(purpose string) [32]byte {
			return hubauthn.DeriveCredentialSubkey(hubCredentialKey, purpose)
		},
		Shards: shards, TenantID: cfg.TenantID, Process: "hub-api", Log: log,
	})
	shards.AfterUpdate(keys.Ensure)
	shards.Start(ctx, log, cfg.CountryShards.RefreshTimer, shards.Load)

	signupCompletion := signupcompletion.New(
		pool, globalDirectory, cfg.TenantID, keys, digestKey, log, nil,
	)
	emailChange := emailchange.New(
		pool, globalDirectory, cfg.TenantID, keys, digestKey, log, nil,
	)
	federationCommands := commands.NewSender(commands.SenderConfig{
		Pool: pool, TenantID: cfg.TenantID, Source: "hub-api",
		Executor: commands.NewExecutor(commands.ExecutorConfig{
			Pool: pool, TenantID: cfg.TenantID,
			Registry: commandkinds.Registry(), Shards: shards,
		}),
		Relay: commands.NewRelay(
			cfg.MeshAPIServer.BaseURL, meshCredential,
			cfg.MeshAPIServer.RequestTimeout,
		),
		ResultKeys: map[commands.OwnerType]shardkeys.Source{
			commands.OwnerHubUser: keys,
		},
		Log: log,
	})
	s := &hubruntime.Server{
		Runtime:       apiserver.New(pool, log),
		Queries:       dbsqlc.New(pool),
		Shards:        shards,
		Directory:     globalDirectory,
		Profiles:      profiles,
		Blocks:        blocks,
		Posts:         posts,
		Openings:      openings,
		Applications:  applications,
		Conversations: conversations,
		PublicOpenings: publicopenings.Reader{
			Queries: dbsqlc.New(pool), Logos: pictures,
		},
		OpeningSearch: openingsearch.Searcher{
			Local: openingsearch.Reader{
				Queries: dbsqlc.New(pool), Logos: pictures,
			},
			Remote:  openingsearch.Relay{Client: openings},
			Home:    directoryspec.TenantID(cfg.TenantID),
			Tenants: countries.TenantIDs(),
			Cache: answercache.New(cfg.HubAPIServer.OpeningSearchCache.TTL,
				cfg.HubAPIServer.OpeningSearchCache.MaxBytes, nil),
			Pauses: openingsearch.NewPauses(nil),
			Log:    log,
		},
		Pictures:         pictures,
		ArticleImages:    pictures,
		PictureURLs:      pictures,
		OfferLetters:     pictures,
		SignupCompletion: signupCompletion,
		EmailChange:      emailChange,
		Commands:         federationCommands,
		DigestKey:        digestKey,
		Countries:        countries,
		Signup:           cfg.HubAPIServer.Signup,
		TenantID:         cfg.TenantID,
		SessionDurations: apiserver.SessionDurations{
			Default:    cfg.HubAPIServer.SessionTTL,
			Remembered: cfg.HubAPIServer.RememberedSessionTTL,
		},
		PublicBaseURL:      cfg.HubAPIServer.PublicBaseURL,
		CredentialKey:      hubCredentialKey,
		Keys:               keys,
		OfferedPlans:       cfg.HubAPIServer.OfferedPlans,
		ConversationWindow: cfg.Marketplace.ConversationWindow,
	}
	mux := http.NewServeMux()
	routes.RegisterHubRoutes(mux, s)

	return service.ListenAndServe(
		ctx, log, address, shards.HealthGate(
			metrics.Instrument(mux, middleware.RequestLogger(s.Runtime)(mux)),
		),
	)
}
