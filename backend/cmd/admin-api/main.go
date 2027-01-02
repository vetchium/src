package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"

	adminruntime "backend/internal/admin"
	adminauthn "backend/internal/admin/auth"
	"backend/internal/apiserver"
	"backend/internal/appconfig"
	"backend/internal/db"
	dbsqlc "backend/internal/db/sqlc"
	"backend/internal/metrics"
	"backend/internal/middleware"
	"backend/internal/objectstorage"
	"backend/internal/routes"
	"backend/internal/service"
)

func main() {
	service.Main("admin-api", run)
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
	credentialSecret, err := appconfig.AdminCredentialSecret()
	if err != nil {
		return err
	}
	log = service.WithTenant(log, cfg.TenantID)

	ctx, stop := service.SignalContext()
	defer stop()

	pool, err := db.Connect(ctx, databaseURL, cfg.Database.MaxConnections.AdminAPI, log)
	if err != nil {
		return err
	}
	defer pool.Close()

	accessKey, secretKey, err := cfg.ObjectStorage.Credentials()
	if err != nil {
		return err
	}
	// Only signs read links, which needs no request to object storage; the
	// other processes create the buckets.
	media, err := objectstorage.New(
		cfg.ObjectStorage.PrivateBaseURL, cfg.ObjectStorage.MediaBaseURL,
		accessKey, secretKey,
	)
	if err != nil {
		return err
	}
	hubURL, err := url.Parse(cfg.HubAPIServer.PublicBaseURL)
	if err != nil {
		return fmt.Errorf("hubAPIServer.publicBaseURL: %w", err)
	}

	s := &adminruntime.Server{
		Runtime:  apiserver.New(pool, log),
		TenantID: cfg.TenantID,
		Queries:  dbsqlc.New(pool),
		Media:    media,
		HubHost:  hubURL.Host,
		SessionDurations: apiserver.SessionDurations{
			Default: cfg.AdminAPIServer.SessionTTL,
		},
		CredentialKey: adminauthn.DeriveCredentialKey(
			cfg.TenantID, credentialSecret,
		),
	}
	mux := http.NewServeMux()
	routes.RegisterAdminRoutes(mux, s)

	return service.ListenAndServe(
		ctx, log, address, metrics.Instrument(mux, middleware.RequestLogger(s.Runtime)(mux)),
	)
}
