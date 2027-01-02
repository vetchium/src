package main

import (
	"log/slog"

	"backend/internal/appconfig"
	"backend/internal/countrytable"
	"backend/internal/db"
	dbsqlc "backend/internal/db/sqlc"
	"backend/internal/directoryclient"
	"backend/internal/dnsverify"
	"backend/internal/email"
	"backend/internal/federation/commandkinds"
	"backend/internal/federation/commands"
	"backend/internal/federation/eventkinds"
	"backend/internal/federation/events"
	hubauthn "backend/internal/hub/auth"
	"backend/internal/hub/emailchange"
	"backend/internal/hub/signupcompletion"
	"backend/internal/identitydigest"
	"backend/internal/objectstorage"
	orgsauthn "backend/internal/orgs/auth"
	"backend/internal/orgs/domainverification"
	orgsignup "backend/internal/orgs/signupcompletion"
	"backend/internal/service"
	"backend/internal/shardkeys"
	"backend/internal/workers"
)

func main() {
	service.MainWithoutServer("workers", run)
}

func run(log *slog.Logger) error {
	cfg, err := appconfig.Load()
	if err != nil {
		return err
	}
	databaseURL, err := cfg.Database.URL()
	if err != nil {
		return err
	}

	log = service.WithTenant(log, cfg.TenantID)

	ctx, stop := service.SignalContext()
	defer stop()

	pool, err := db.Connect(ctx, databaseURL, cfg.Database.MaxConnections.Workers, log)
	if err != nil {
		return err
	}
	defer pool.Close()

	renderer, err := email.NewRenderer()
	if err != nil {
		return err
	}
	sender, err := email.NewSMTPSender(cfg.SMTP)
	if err != nil {
		return err
	}
	hubCredentialSecret, err := appconfig.HubCredentialSecret()
	if err != nil {
		return err
	}
	hubCredentialKey := hubauthn.DeriveCredentialKey(
		cfg.TenantID, hubCredentialSecret,
	)
	digestSecret, err := appconfig.IdentityDigestSecret()
	if err != nil {
		return err
	}
	digestKey := identitydigest.NewKey(digestSecret)
	meshCredential, err := cfg.MeshAPIServer.Credential()
	if err != nil {
		return err
	}
	directory := directoryclient.New(
		cfg.MeshAPIServer.BaseURL, directoryclient.MeshPrefix,
		meshCredential, cfg.MeshAPIServer.RequestTimeout,
	)
	shards := directory.UseTenantCopy(pool, cfg.TenantID, "workers", log)
	orgsCredentialSecret, err := appconfig.OrgsCredentialSecret()
	if err != nil {
		return err
	}
	orgsCredentialKey := orgsauthn.DeriveCredentialKey(
		cfg.TenantID, orgsCredentialSecret,
	)
	hubKeys := shardkeys.New(shardkeys.Config{
		Database: pool, Portal: shardkeys.Hub,
		TenantSubkey: func(purpose string) [32]byte {
			return hubauthn.DeriveCredentialSubkey(hubCredentialKey, purpose)
		},
		Shards: shards, TenantID: cfg.TenantID, Process: "workers", Log: log,
	})
	orgKeys := shardkeys.New(shardkeys.Config{
		Database: pool, Portal: shardkeys.Orgs,
		TenantSubkey: func(purpose string) [32]byte {
			return orgsauthn.DeriveCredentialSubkey(orgsCredentialKey, purpose)
		},
		Shards: shards, TenantID: cfg.TenantID, Process: "workers", Log: log,
	})
	shards.AfterUpdate(hubKeys.Ensure)
	shards.AfterUpdate(orgKeys.Ensure)
	shards.Start(ctx, log, cfg.CountryShards.RefreshTimer, shards.Refresh)
	countries, err := countrytable.Load(cfg.CountryTableFile)
	if err != nil {
		return err
	}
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
	if err := pictures.EnsureBucket(ctx); err != nil {
		return err
	}
	signupRecovery := signupcompletion.New(
		pool, directory, cfg.TenantID, hubKeys, digestKey, log, nil,
	)
	emailChangeRecovery := emailchange.New(
		pool, directory, cfg.TenantID, hubKeys, digestKey, log, nil,
	)
	worker := workers.New(
		pool, log, cfg.TenantID, cfg.Workers, cfg.Marketplace, cfg.Retention,
		&workers.HubEmailDelivery{
			TenantID:      cfg.TenantID,
			Renderer:      renderer,
			Sender:        sender,
			Keys:          hubKeys,
			LeaseTTL:      cfg.Workers.HubEmailLeaseTTL,
			MaxAttempts:   cfg.Workers.HubEmailMaxAttempts,
			PublicBaseURL: cfg.HubAPIServer.PublicBaseURL,
			Location:      countries.Location(cfg.TenantID),
			Shards:        shards,
		},
		signupRecovery,
		emailChangeRecovery,
	)
	orgRenderer, err := email.NewOrgRenderer()
	if err != nil {
		return err
	}
	verification := cfg.OrgDomainVerification
	checker := dnsverify.New(
		verification.ResolverAddress, verification.LookupTimeout,
	)
	if verification.TrustReservedDomains {
		checker.TrustReservedTLDs()
	}
	worker.EnableOrgs(cfg.Workers, workers.OrgWork{
		Email: workers.OrgEmailDelivery{
			Renderer: orgRenderer, Sender: sender, Keys: orgKeys,
			LeaseTTL:      cfg.Workers.OrgEmailLeaseTTL,
			MaxAttempts:   cfg.Workers.OrgEmailMaxAttempts,
			PublicBaseURL: cfg.OrgsAPIServer.PublicBaseURL,
			Location:      countries.Location(cfg.TenantID),
			Shards:        shards,
		},
		Signup: orgsignup.New(
			pool, directory, checker, cfg.TenantID,
			cfg.OrgsAPIServer.AllowSpecialUseDomains, orgKeys,
			verification.CheckInterval, nil,
		),
		Domains: domainverification.New(
			dbsqlc.New(pool), domainverification.ShardWriter(pool),
			directory, checker,
			domainverification.PolicyFrom(verification), cfg.TenantID,
			orgKeys, log,
		),
	})
	worker.EnablePictureDeletion(pictures)
	worker.EnableOrgLogoDeletion(pictures)
	worker.EnableOfferLetterDeletion(pictures)
	worker.EnableArticleImageDeletion(pictures)
	worker.EnableAliasOperations(directory)
	commandSender := commands.NewSender(commands.SenderConfig{
		Pool: pool, TenantID: cfg.TenantID, Source: "workers",
		Executor: commands.NewExecutor(commands.ExecutorConfig{
			Pool: pool, TenantID: cfg.TenantID,
			Registry: commandkinds.Registry(), Shards: shards,
		}),
		Relay: commands.NewRelay(
			cfg.MeshAPIServer.BaseURL, meshCredential,
			cfg.MeshAPIServer.RequestTimeout,
		),
		ResultKeys: map[commands.OwnerType]shardkeys.Source{
			commands.OwnerHubUser: hubKeys,
			commands.OwnerOrgUser: orgKeys,
		},
		Log: log,
	})
	worker.EnableFederationCommands(commandSender)
	worker.EnableSuspendedWithdrawals(commandSender)
	worker.EnableFederationEvents(events.NewDeliverer(events.DelivererConfig{
		Pool: pool, TenantID: cfg.TenantID,
		Receiver: events.NewReceiver(events.ReceiverConfig{
			Pool: pool, TenantID: cfg.TenantID, Source: "workers",
			Registry: eventkinds.Registry(), Shards: shards,
		}),
		Relay: events.NewRelay(
			cfg.MeshAPIServer.BaseURL, meshCredential,
			cfg.MeshAPIServer.EventBatchTimeout,
		),
		Log:    log,
		MaxAge: cfg.Workers.FederationEventMaxAge,
	}))
	if cfg.AI != nil {
		worker.EnableOrgAI(*cfg.AI)
	}
	worker.Run(ctx)
	return service.ServeMetrics(ctx, log)
}
