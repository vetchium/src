package main

import (
	"fmt"
	"log/slog"
	"net/http"

	"backend/internal/apiserver"
	"backend/internal/appconfig"
	"backend/internal/chatmodel"
	"backend/internal/countrytable"
	"backend/internal/db"
	dbsqlc "backend/internal/db/sqlc"
	"backend/internal/directoryclient"
	"backend/internal/dnsverify"
	"backend/internal/federation/commandkinds"
	"backend/internal/federation/commands"
	"backend/internal/listingclient"
	"backend/internal/metrics"
	"backend/internal/middleware"
	"backend/internal/objectstorage"
	orgsruntime "backend/internal/orgs"
	orgai "backend/internal/orgs/ai"
	orgsauthn "backend/internal/orgs/auth"
	"backend/internal/orgs/domainverification"
	"backend/internal/orgs/listingread"
	"backend/internal/orgs/listingsearch"
	"backend/internal/orgs/signupcompletion"
	"backend/internal/orgs/workfanout"
	"backend/internal/profileclient"
	"backend/internal/publicopeningclient"
	"backend/internal/routes"
	"backend/internal/service"
	"backend/internal/shardkeys"
	"backend/internal/workclient"
)

func main() {
	service.Main("orgs-api", run)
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
	credentialSecret, err := appconfig.OrgsCredentialSecret()
	if err != nil {
		return err
	}
	countries, err := countrytable.Load(cfg.CountryTableFile)
	if err != nil {
		return err
	}
	// The portals offer what the country table says; this setting
	// decides whether Org signup is served. Refuse to start when they
	// disagree.
	if countries.OrgSignupEnabled(cfg.TenantID) !=
		cfg.OrgsAPIServer.Signup.Enabled {
		return fmt.Errorf(
			"country table says orgSignupEnabled=%t for %q but orgsAPIServer.signup.enabled is %t",
			countries.OrgSignupEnabled(cfg.TenantID), cfg.TenantID,
			cfg.OrgsAPIServer.Signup.Enabled,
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
	listings := listingclient.NewRelay(
		cfg.MeshAPIServer.BaseURL, meshCredential,
		cfg.MeshAPIServer.RequestTimeout,
	)
	workRelay := workclient.NewRelay(
		cfg.MeshAPIServer.BaseURL, meshCredential,
		cfg.MeshAPIServer.RequestTimeout,
	)
	profiles := profileclient.NewRelay(
		cfg.MeshAPIServer.BaseURL, meshCredential,
		cfg.MeshAPIServer.RequestTimeout,
	)
	openings := publicopeningclient.NewRelay(
		cfg.MeshAPIServer.BaseURL, meshCredential,
		cfg.MeshAPIServer.RequestTimeout,
	)
	verification := cfg.OrgDomainVerification
	checker := dnsverify.New(
		verification.ResolverAddress, verification.LookupTimeout,
	)
	if verification.TrustReservedDomains {
		checker.TrustReservedTLDs()
	}
	log = service.WithTenant(log, cfg.TenantID)

	ctx, stop := service.SignalContext()
	defer stop()

	pool, err := db.Connect(ctx, databaseURL, cfg.Database.MaxConnections.OrgsAPI, log)
	if err != nil {
		return err
	}
	defer pool.Close()
	shards := globalDirectory.UseTenantCopy(pool, cfg.TenantID, "orgs-api", log)
	credentialKey := orgsauthn.DeriveCredentialKey(
		cfg.TenantID, credentialSecret,
	)
	keys := shardkeys.New(shardkeys.Config{
		Database: pool, Portal: shardkeys.Orgs,
		TenantSubkey: func(purpose string) [32]byte {
			return orgsauthn.DeriveCredentialSubkey(credentialKey, purpose)
		},
		Shards: shards, TenantID: cfg.TenantID, Process: "orgs-api", Log: log,
	})
	shards.AfterUpdate(keys.Ensure)
	shards.Start(ctx, log, cfg.CountryShards.RefreshTimer, shards.Load)

	accessKey, secretKey, err := cfg.ObjectStorage.Credentials()
	if err != nil {
		return err
	}
	logos, err := objectstorage.New(
		cfg.ObjectStorage.PrivateBaseURL, cfg.ObjectStorage.MediaBaseURL,
		accessKey, secretKey,
	)
	if err != nil {
		return err
	}
	if err := logos.EnsureBucket(ctx); err != nil {
		return err
	}

	queries := dbsqlc.New(pool)
	federationCommands := commands.NewSender(commands.SenderConfig{
		Pool: pool, TenantID: cfg.TenantID, Source: "orgs-api",
		Executor: commands.NewExecutor(commands.ExecutorConfig{
			Pool: pool, TenantID: cfg.TenantID,
			Registry: commandkinds.Registry(), Shards: shards,
		}),
		Relay: commands.NewRelay(
			cfg.MeshAPIServer.BaseURL, meshCredential,
			cfg.MeshAPIServer.RequestTimeout,
		),
		ResultKeys: map[commands.OwnerType]shardkeys.Source{
			commands.OwnerOrgUser: keys,
		},
		Log: log,
	})
	s := &orgsruntime.Server{
		Runtime:   apiserver.New(pool, log),
		Queries:   queries,
		Directory: globalDirectory,
		Countries: countries,
		SignupCompletion: signupcompletion.New(
			pool, globalDirectory, checker, cfg.TenantID,
			cfg.OrgsAPIServer.AllowSpecialUseDomains, keys,
			verification.CheckInterval, nil,
		),
		Domains: domainverification.New(
			queries, domainverification.ShardWriter(pool), globalDirectory, checker,
			domainverification.PolicyFrom(verification),
			cfg.TenantID, keys, log,
		),
		Commands: federationCommands,
		ListingRead: listingread.Reader{
			Listings: listings, Directory: globalDirectory, Orgs: queries,
			TenantID: cfg.TenantID, Log: log,
		},
		ListingSearch: listingsearch.Searcher{
			Peers: listings, Tenants: countries.TenantIDs(),
			Deadline: cfg.MeshAPIServer.RequestTimeout,
		},
		ListingDeadline: cfg.MeshAPIServer.RequestTimeout,
		WorkRelay:       workRelay,
		Profiles:        profiles,
		Openings:        openings,
		WorkFanout: workfanout.Fanout{
			Peers: workRelay, Tenants: countries.TenantIDs(),
			Deadline: cfg.MeshAPIServer.RequestTimeout,
		},
		Signup:                 cfg.OrgsAPIServer.Signup,
		AllowSpecialUseDomains: cfg.OrgsAPIServer.AllowSpecialUseDomains,
		TenantID:               cfg.TenantID,
		SessionTTL:             cfg.OrgsAPIServer.SessionTTL,
		SignupTTL:              cfg.OrgsAPIServer.SignupTTL,
		InvitationTTL:          cfg.OrgsAPIServer.InvitationTTL,
		PublicBaseURL:          cfg.OrgsAPIServer.PublicBaseURL,
		CredentialKey:          credentialKey,
		Keys:                   keys,
		OfferedPlans:           cfg.OrgBilling.OfferedPlans,
		Logos:                  logos,
		OfferLetters:           logos,
	}
	if cfg.AI != nil {
		s.AI, err = orgai.NewRuntime(*cfg.AI, chatmodel.New())
		if err != nil {
			return err
		}
	}
	mux := http.NewServeMux()
	routes.RegisterOrgsRoutes(mux, s)

	return service.ListenAndServe(
		ctx, log, address, shards.HealthGate(
			metrics.Instrument(mux, middleware.RequestLogger(s.Runtime)(mux)),
		),
	)
}
