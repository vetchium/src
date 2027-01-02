package appconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"backend/internal/countrytable"
	subscriptionspec "github.com/vetchium/src/typespec/hub/subscriptions"
)

func TestLoadFile(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(
		passwordFile, []byte("p@ss/word\n"), 0o600,
	); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadFile(writeConfig(t, passwordFile, ""))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TenantID != "sgp" || cfg.Env != EnvironmentDev ||
		cfg.AdminAPIServer.SessionTTL != 24*time.Hour {
		t.Fatalf("config = %+v, want tenant sgp and admin-session TTL 24h", cfg)
	}
	if cfg.Workers.RetryBackoffLimit != 5*time.Minute ||
		cfg.Workers.PruneAdminSessionsTimer != time.Hour ||
		cfg.Workers.PruneEphemeralDataTimer != time.Hour {
		t.Fatalf(
			"workers config = %+v, want retry limit 5m and prune interval 1h",
			cfg.Workers,
		)
	}
	if cfg.GlobalCoordinator.BaseURL != "https://global-coordinator:8080" ||
		cfg.GlobalCoordinator.RequestTimeout != 5*time.Second ||
		cfg.GlobalCoordinator.TLS.CertificateFile == "" ||
		cfg.GlobalCoordinator.TLS.KeyFile == "" ||
		cfg.GlobalCoordinator.TLS.CAFile == "" ||
		cfg.GlobalCoordinator.TLS.ServerName !=
			"global-coordinator.mesh.vetchium.com" {
		t.Fatalf("global coordinator config = %+v", cfg.GlobalCoordinator)
	}
	if cfg.MeshAPIServer.PeerAddress != ":8443" ||
		cfg.MeshAPIServer.PeerTLS.CertificateFile == "" ||
		cfg.MeshAPIServer.PeerTLS.KeyFile == "" ||
		cfg.MeshAPIServer.PeerTLS.ClientCAFile == "" {
		t.Fatalf("mesh API config = %+v", cfg.MeshAPIServer)
	}
	if cfg.HubAPIServer.SessionTTL != 24*time.Hour ||
		cfg.HubAPIServer.RememberedSessionTTL != 6360*time.Hour ||
		cfg.HubAPIServer.PublicBaseURL != "http://vetchium.localhost" {
		t.Fatalf("hub API config = %+v", cfg.HubAPIServer)
	}
	if !slices.Equal(cfg.HubAPIServer.OfferedPlans, []subscriptionspec.Plan{
		subscriptionspec.FreeTier, subscriptionspec.SilverTier,
	}) {
		t.Fatalf("offered plans = %v", cfg.HubAPIServer.OfferedPlans)
	}
	if cfg.ObjectStorage.PrivateBaseURL != "http://seaweedfs-sgp:8333" ||
		cfg.ObjectStorage.MediaBaseURL != "http://media.sgp.localhost" {
		t.Fatalf("object storage config = %+v", cfg.ObjectStorage)
	}
	if cfg.Marketplace.DeletedPartyConversationRetention != 8760*time.Hour {
		t.Fatalf("DeletedPartyConversationRetention = %s, want 8760h",
			cfg.Marketplace.DeletedPartyConversationRetention)
	}
	if cfg.Marketplace.ConversationWindow != 2160*time.Hour {
		t.Fatalf("ConversationWindow = %s, want 2160h",
			cfg.Marketplace.ConversationWindow)
	}
	if cfg.Workers.AdvanceHubSubscriptionsTimer != time.Minute {
		t.Fatalf(
			"advance hub subscriptions timer = %s, want 1m",
			cfg.Workers.AdvanceHubSubscriptionsTimer,
		)
	}
	if cfg.Workers.ExpireOrgEngagementsTimer != time.Minute {
		t.Fatalf("ExpireOrgEngagementsTimer = %s",
			cfg.Workers.ExpireOrgEngagementsTimer)
	}
	if cfg.Workers.ExpireApplicationOffersTimer != time.Minute {
		t.Fatalf("ExpireApplicationOffersTimer = %s",
			cfg.Workers.ExpireApplicationOffersTimer)
	}
	if cfg.Workers.RetainApplicationsTimer != time.Minute ||
		cfg.Workers.RefreshHubApplicationsTimer != time.Minute {
		t.Fatalf("application timers = %s, %s",
			cfg.Workers.RetainApplicationsTimer,
			cfg.Workers.RefreshHubApplicationsTimer)
	}
	if cfg.Workers.ExpireOrgOpeningsTimer != time.Minute {
		t.Fatalf("expire Org Openings timer = %s, want 1m",
			cfg.Workers.ExpireOrgOpeningsTimer)
	}
	if cfg.Workers.ReconcileHubSignupTimer != time.Minute {
		t.Fatalf(
			"reconcile Hub signup timer = %s, want 1m",
			cfg.Workers.ReconcileHubSignupTimer,
		)
	}
	if cfg.Workers.ReconcileHubEmailChangeTimer != time.Minute {
		t.Fatalf(
			"reconcile Hub email change timer = %s, want 1m",
			cfg.Workers.ReconcileHubEmailChangeTimer,
		)
	}
	if cfg.SMTP.Host != "mailpit" || cfg.SMTP.Port != 1025 ||
		cfg.SMTP.StartTLS != StartTLSDisabled {
		t.Fatalf("SMTP config = %+v", cfg.SMTP)
	}

	databaseURL, err := cfg.Database.URL()
	if err != nil {
		t.Fatal(err)
	}
	wantedURLParts := []string{
		"pguser:p%40ss%2Fword", "db:5433",
		"/tenant_db", "sslmode=verify-full",
	}
	for _, want := range wantedURLParts {
		if !strings.Contains(databaseURL, want) {
			t.Errorf("database URL = %q, missing %q", databaseURL, want)
		}
	}
	if strings.Contains(databaseURL, "%0A") {
		t.Fatalf("database URL contains password-file newline: %q", databaseURL)
	}
}

func TestLoadUsesConfiguredPathAndDatabaseOverrides(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(passwordFile, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APP_CONFIG_FILE", writeConfig(t, passwordFile, ""))
	t.Setenv("PGDATABASE", "overridden_db")
	t.Setenv("PGSSLMODE", "require")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database.Name != "overridden_db" || cfg.Database.SSLMode != "require" {
		t.Fatalf("database config = %+v, want deployment overrides", cfg.Database)
	}
}

func TestAdminCredentialSecretUsesConfiguredFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "admin-credential-key")
	if err := os.WriteFile(path, []byte("separate-secret\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADMIN_CREDENTIAL_KEY_FILE", path)

	secret, err := AdminCredentialSecret()
	if err != nil {
		t.Fatal(err)
	}
	if secret != "separate-secret" {
		t.Fatalf("AdminCredentialSecret() = %q, want trimmed secret", secret)
	}
}

func TestAdminCredentialSecretRejectsEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "admin-credential-key")
	if err := os.WriteFile(path, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADMIN_CREDENTIAL_KEY_FILE", path)

	_, err := AdminCredentialSecret()
	if err == nil || !strings.Contains(err.Error(), "is empty") {
		t.Fatalf("AdminCredentialSecret() error = %v, want empty-file error", err)
	}
}

func TestHubCredentialSecretUsesConfiguredFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub-credential-key")
	if err := os.WriteFile(path, []byte("hub-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HUB_CREDENTIAL_KEY_FILE", path)

	secret, err := HubCredentialSecret()
	if err != nil {
		t.Fatal(err)
	}
	if secret != "hub-secret" {
		t.Fatalf("HubCredentialSecret() = %q, want trimmed secret", secret)
	}
}

func TestIdentityDigestSecretUsesConfiguredFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity-digest-key")
	if err := os.WriteFile(path, []byte("identity-secret\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IDENTITY_DIGEST_KEY_FILE", path)

	secret, err := IdentityDigestSecret()
	if err != nil {
		t.Fatal(err)
	}
	if secret != "identity-secret" {
		t.Fatalf("IdentityDigestSecret() = %q, want trimmed secret", secret)
	}
}

func TestIdentityDigestSecretRejectsEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity-digest-key")
	if err := os.WriteFile(path, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IDENTITY_DIGEST_KEY_FILE", path)

	_, err := IdentityDigestSecret()
	if err == nil || !strings.Contains(err.Error(), "is empty") {
		t.Fatalf("IdentityDigestSecret() error = %v, want empty-file error", err)
	}
}

func TestParseSMTPRequiresTLSForCredentials(t *testing.T) {
	for _, mode := range []StartTLSMode{
		StartTLSDisabled,
		StartTLSOpportunistic,
	} {
		t.Run(string(mode), func(t *testing.T) {
			_, err := parseSMTP(fileSMTP{
				Host: "smtp.example.com", Port: 587,
				FromAddress: "noreply@example.com", FromName: "Vetchium",
				UsernameFile:      "/run/secrets/smtp_username",
				PasswordFile:      "/run/secrets/smtp_password",
				StartTLS:          string(mode),
				ConnectionTimeout: "10s",
			})
			if err == nil || !strings.Contains(err.Error(), "must be required") {
				t.Fatalf(
					"parseSMTP() error = %v, want TLS-required error", err,
				)
			}
		})
	}
}

func TestLoadFileRejectsUnknownFields(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	path := writeConfig(t, passwordFile, `,"pruneInterval":"1h"`)

	_, err := LoadFile(path)
	if err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("LoadFile() error = %v, want unknown field error", err)
	}
}

func TestLoadFileRejectsLegacySectionNames(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	path := writeConfig(t, passwordFile, "")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contents = []byte(strings.Replace(
		string(contents), `"adminAPIServer"`, `"admin-api-server"`, 1,
	))
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err = LoadFile(path)
	if err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("LoadFile() error = %v, want legacy-key rejection", err)
	}
}

func TestLoadFileRejectsUnknownEnvironment(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	path := writeConfig(t, passwordFile, "")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contents = []byte(strings.Replace(
		string(contents), `"env": "dev"`, `"env": "preview"`, 1,
	))
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err = LoadFile(path)
	if err == nil || !strings.Contains(err.Error(), "env must be one of ci, dev, production, profiling, staging") {
		t.Fatalf("LoadFile() error = %v, want environment error", err)
	}
}

func TestLoadFileRejectsCoordinatorURLCredentials(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	path := writeConfig(t, passwordFile, "")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contents = []byte(strings.Replace(
		string(contents),
		"https://global-coordinator:8080",
		"https://credential@global-coordinator:8080",
		1,
	))
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = LoadFile(path)
	if err == nil || !strings.Contains(err.Error(), "must be an HTTPS origin") {
		t.Fatalf("LoadFile() error = %v, want coordinator origin error", err)
	}
}

func TestLoadFileRejectsInsecureCoordinatorURL(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	path := writeConfig(t, passwordFile, "")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contents = []byte(strings.Replace(
		string(contents),
		"https://global-coordinator:8080",
		"http://global-coordinator:8080",
		1,
	))
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = LoadFile(path)
	if err == nil || !strings.Contains(err.Error(), "must be an HTTPS origin") {
		t.Fatalf("LoadFile() error = %v, want HTTPS-only error", err)
	}
}

func TestLoadFileAcceptsCIEnvironment(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	path := writeConfig(t, passwordFile, "")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contents = []byte(strings.Replace(
		string(contents), "\"env\": \"dev\"", "\"env\": \"ci\"", 1,
	))
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Env != EnvironmentCI {
		t.Fatalf("environment = %q, want %q", cfg.Env, EnvironmentCI)
	}
}

func TestProductionMediaOriginMustUseHTTPS(t *testing.T) {
	path := writeConfig(t, "password-not-read", "")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contents = []byte(strings.Replace(string(contents),
		`"env": "dev"`, `"env": "production"`, 1))
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFile(path); err == nil ||
		!strings.Contains(err.Error(), "mediaBaseURL must use HTTPS") {
		t.Fatalf("insecure production media origin error = %v", err)
	}
}

func TestProfilingAcceptsHTTPMediaOrigin(t *testing.T) {
	path := writeConfig(t, "password-not-read", "")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contents = []byte(strings.Replace(string(contents),
		`"env": "dev"`, `"env": "profiling"`, 1))
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Env != EnvironmentProfiling {
		t.Fatalf("environment = %q, want %q", cfg.Env, EnvironmentProfiling)
	}
}

func TestLoadFileRequiresPositiveDurations(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	path := filepath.Join(t.TempDir(), "config.json")
	contents := fmt.Sprintf(`{
  "countryTableFile": "/etc/vetchium/country-table.json",
  "tenantId": "sgp",
  "env": "dev",
  "database": {
    "host": "db",
    "port": 5432,
    "user": "pguser",
    "name": "tenant_db",
    "passwordFile": %q,
    "sslMode": "disable",
    "maxConnections": {"adminAPI": 5, "hubAPI": 20, "orgsAPI": 10, "meshAPI": 10, "mcpServer": 5, "workers": 10}
  },
  "countryShards": {
    "refreshTimer": "5m"
  },
  "workers": {
    "retryBackoffLimit": "0s",
    "pruneAdminSessionsTimer": "1h",
    "pruneEphemeralDataTimer": "1h",
    "deliverHubEmailTimer": "1s",
    "hubEmailLeaseTTL": "1m",
    "hubEmailMaxAttempts": 5,
    "advanceHubSubscriptionsTimer": "1m",
    "expireOrgOpeningsTimer": "1m",
    "expireOrgEngagementsTimer": "1m",
    "expireApplicationOffersTimer": "1m",
    "retainApplicationsTimer": "1m",
    "withdrawSuspendedApplicationsTimer": "1m",
    "retainOrgContactsTimer": "1m",
    "expireChatRequestsTimer": "1m",
    "refreshHubApplicationsTimer": "1m",
    "reapHubPendingRepliesTimer": "1m",
    "reapHubPendingFollowsTimer": "1m",
    "cleanRemovedHubPostsTimer": "1m",
    "purgeHubPostsTimer": "1m",
    "fanOutHubPostsTimer": "1m",
    "applyHubCountsTimer": "1m",
    "trimHubTimelinesTimer": "1m",
    "reapHubRelationshipsTimer": "1m",
    "reconcileHubSignupTimer": "1m",
    "reconcileHubEmailChangeTimer": "1m",
    "driveFederationCommandsTimer": "1m",
    "deliverFederationEventsTimer": "1m",
    "deliverFederationEventsConcurrency": 4,
    "ensurePartitionsTimer": "24h",
    "dropExpiredPartitionsTimer": "24h",
    "pruneFederationHistoryTimer": "24h",
    "federationEventMaxAge": "720h",
    "deliverOrgEmailTimer": "1s",
    "orgEmailLeaseTTL": "1m",
    "orgEmailMaxAttempts": 5,
    "reconcileOrgSignupTimer": "1m",
    "verifyOrgDomainsTimer": "1m"
  },
  "adminAPIServer": {
    "sessionTTL": "24h"
  },
  "globalCoordinator": {
    "baseURL": "https://global-coordinator:8080",
    "requestTimeout": "5s",
    "tls": {
      "certificateFile": "/run/secrets/mesh_client_certificate",
      "keyFile": "/run/secrets/mesh_client_key",
      "caFile": "/run/secrets/mesh_ca_certificate",
      "serverName": "global-coordinator.mesh.vetchium.com"
    }
  },
  "meshAPIServer": {
    "baseURL": "http://mesh-api-sgp:8080",
    "credentialFile": "/run/secrets/mesh_credential",
    "requestTimeout": "5s",
    "eventBatchTimeout": "30s",
    "eventPeerTimeout": "20s",
    "peerAddress": ":8443",
    "peerTLS": {
      "certificateFile": "/run/secrets/mesh_server_certificate",
      "keyFile": "/run/secrets/mesh_server_key",
      "clientCAFile": "/run/secrets/mesh_ca_certificate"
    }
  },
  "hubAPIServer": {
    "sessionTTL": "24h",
    "rememberedSessionTTL": "6360h",
    "publicBaseURL": "http://vetchium.localhost",
    "offeredPlans": ["hub-free-tier", "hub-silver-tier"]
  },
  "objectStorage": {
    "privateBaseURL": "http://seaweedfs-sgp:8333",
    "mediaBaseURL": "http://media.sgp.localhost",
    "accessKeyFile": "/run/secrets/seaweed_s3_access_key",
    "secretKeyFile": "/run/secrets/seaweed_s3_secret_key"
  },
  "smtp": {
    "host": "mailpit",
    "port": 1025,
    "fromAddress": "no-reply@vetchium.local",
    "fromName": "Vetchium",
    "usernameFile": "",
    "passwordFile": "",
    "startTLS": "disabled",
    "connectionTimeout": "5s"
  },
  "orgsAPIServer": {
    "sessionTTL": "12h",
    "signupTTL": "168h",
    "invitationTTL": "168h",
    "publicBaseURL": "http://orgs.vetchium.localhost/"
  },
  "orgDomainVerification": {
    "resolverAddress": "dns-dev:53",
    "lookupTimeout": "5s",
    "checkInterval": "168h",
    "failureThreshold": 2,
    "failingGracePeriod": "720h",
    "inconclusiveRetry": "1h",
    "inconclusiveLimit": "168h"
  },
  "orgBilling": {
    "offeredPlans": ["org-free-tier", "org-silver-tier", "org-gold-tier"]
  },
  "retention": {
    "auditEvents": "8760h",
    "federationHistory": "8760h",
    "moderationRecords": "8760h"
  },
  "marketplace": {
    "deletedPartyConversationRetention": "8760h",
    "conversationWindow": "2160h"
  },
  "mcpServer": {}
}`, passwordFile)
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := LoadFile(path)
	if err == nil || !strings.Contains(
		err.Error(), "workers.retryBackoffLimit must be positive",
	) {
		t.Fatalf("LoadFile() error = %v, want positive retry backoff error", err)
	}
}

func TestLoadFileRequiresPositiveConversationWindow(t *testing.T) {
	for name, field := range map[string]string{
		"missing":  "",
		"zero":     `, "conversationWindow": "0s"`,
		"negative": `, "conversationWindow": "-1h"`,
	} {
		t.Run(name, func(t *testing.T) {
			passwordFile := filepath.Join(t.TempDir(), "password")
			path := writeConfig(t, passwordFile, "")
			contents, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			contents = []byte(strings.Replace(
				string(contents),
				`"deletedPartyConversationRetention": "8760h",
    "conversationWindow": "2160h"`,
				`"deletedPartyConversationRetention": "8760h"`+field,
				1,
			))
			if err := os.WriteFile(path, contents, 0o600); err != nil {
				t.Fatal(err)
			}

			_, err = LoadFile(path)
			if err == nil || !strings.Contains(
				err.Error(), "marketplace.conversationWindow",
			) {
				t.Fatalf("LoadFile() error = %v, want conversation window error",
					err)
			}
		})
	}
}

func TestLoadFileRequiresPositiveAdvanceHubSubscriptionsTimer(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	path := writeConfig(t, passwordFile, "")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contents = []byte(strings.Replace(
		string(contents),
		`"advanceHubSubscriptionsTimer": "1m"`,
		`"advanceHubSubscriptionsTimer": "0s"`,
		1,
	))
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err = LoadFile(path)
	if err == nil || !strings.Contains(
		err.Error(), "workers.advanceHubSubscriptionsTimer must be positive",
	) {
		t.Fatalf("LoadFile() error = %v, want positive timer error", err)
	}
}

func TestLoadFileRequiresPositiveExpireOrgOpeningsTimer(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	path := writeConfig(t, passwordFile, "")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contents = []byte(strings.Replace(
		string(contents),
		`"expireOrgOpeningsTimer": "1m"`,
		`"expireOrgOpeningsTimer": "0s"`,
		1,
	))
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = LoadFile(path)
	if err == nil || !strings.Contains(err.Error(),
		"workers.expireOrgOpeningsTimer must be positive") {
		t.Fatalf("LoadFile() error = %v, want positive timer error", err)
	}
}

func TestLoadFileRequiresPositiveExpireApplicationOffersTimer(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	path := writeConfig(t, passwordFile, "")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contents = []byte(strings.Replace(
		string(contents),
		`"expireApplicationOffersTimer": "1m"`,
		`"expireApplicationOffersTimer": "0s"`,
		1,
	))
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = LoadFile(path)
	if err == nil || !strings.Contains(err.Error(),
		"workers.expireApplicationOffersTimer must be positive") {
		t.Fatalf("LoadFile() error = %v, want positive timer error", err)
	}
}

func TestLoadFileRequiresPositiveExpireOrgEngagementsTimer(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	path := writeConfig(t, passwordFile, "")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contents = []byte(strings.Replace(
		string(contents),
		`"expireOrgEngagementsTimer": "1m"`,
		`"expireOrgEngagementsTimer": "0s"`,
		1,
	))
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = LoadFile(path)
	if err == nil || !strings.Contains(err.Error(),
		"workers.expireOrgEngagementsTimer must be positive") {
		t.Fatalf("LoadFile() error = %v, want positive timer error", err)
	}
}

func TestLoadFileRequiresPositiveApplicationTimers(t *testing.T) {
	for _, key := range []string{
		"retainApplicationsTimer", "retainOrgContactsTimer", "expireChatRequestsTimer",
		"withdrawSuspendedApplicationsTimer",
		"refreshHubApplicationsTimer", "reapHubPendingRepliesTimer",
		"reapHubPendingFollowsTimer",
		"cleanRemovedHubPostsTimer", "purgeHubPostsTimer",
		"fanOutHubPostsTimer", "applyHubCountsTimer", "trimHubTimelinesTimer", "reapHubRelationshipsTimer",
	} {
		passwordFile := filepath.Join(t.TempDir(), "password")
		path := writeConfig(t, passwordFile, "")
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		contents = []byte(strings.Replace(
			string(contents), `"`+key+`": "1m"`, `"`+key+`": "0s"`, 1,
		))
		if err := os.WriteFile(path, contents, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err = LoadFile(path)
		if err == nil || !strings.Contains(err.Error(),
			"workers."+key+" must be positive") {
			t.Fatalf("%s: LoadFile() error = %v", key, err)
		}
	}
}

func TestLoadFileRequiresPositiveDriveFederationCommandsTimer(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	path := writeConfig(t, passwordFile, "")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contents = []byte(strings.Replace(
		string(contents),
		`"driveFederationCommandsTimer": "1m"`,
		`"driveFederationCommandsTimer": "0s"`,
		1,
	))
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = LoadFile(path)
	if err == nil || !strings.Contains(err.Error(),
		"workers.driveFederationCommandsTimer must be positive") {
		t.Fatalf("LoadFile() error = %v, want positive timer error", err)
	}
}

func TestLoadFileRequiresPositiveDeliverFederationEventsTimer(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	path := writeConfig(t, passwordFile, "")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contents = []byte(strings.Replace(
		string(contents),
		`"deliverFederationEventsTimer": "1m"`,
		`"deliverFederationEventsTimer": "0s"`,
		1,
	))
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = LoadFile(path)
	if err == nil || !strings.Contains(err.Error(),
		"workers.deliverFederationEventsTimer must be positive") {
		t.Fatalf("LoadFile() error = %v, want positive timer error", err)
	}
}

func TestLoadFileBoundsFederationDeliveryConcurrencyAndPartitionTimer(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	for _, test := range []struct {
		name        string
		replacement string
		old         string
		want        string
	}{
		{
			"zero deliverers", `"deliverFederationEventsConcurrency": 0`,
			`"deliverFederationEventsConcurrency": 4`,
			"workers.deliverFederationEventsConcurrency must be between 1 and 16",
		},
		{
			"too many deliverers", `"deliverFederationEventsConcurrency": 17`,
			`"deliverFederationEventsConcurrency": 4`,
			"workers.deliverFederationEventsConcurrency must be between 1 and 16",
		},
		{
			"partition timer", `"ensurePartitionsTimer": "0s"`,
			`"ensurePartitionsTimer": "24h"`,
			"workers.ensurePartitionsTimer must be positive",
		},
		{
			"drop timer", `"dropExpiredPartitionsTimer": "0s"`,
			`"dropExpiredPartitionsTimer": "24h"`,
			"workers.dropExpiredPartitionsTimer must be positive",
		},
		{
			"prune timer", `"pruneFederationHistoryTimer": "-1h"`,
			`"pruneFederationHistoryTimer": "24h"`,
			"workers.pruneFederationHistoryTimer must be positive",
		},
		{
			"age limit", `"federationEventMaxAge": "0s"`,
			`"federationEventMaxAge": "720h"`,
			"workers.federationEventMaxAge must be positive",
		},
		{
			"age limit above half the history",
			`"federationEventMaxAge": "4381h"`,
			`"federationEventMaxAge": "720h"`,
			"workers.federationEventMaxAge must not exceed half of retention.federationHistory",
		},
		{
			"audit retention", `"auditEvents": "0s"`, `"auditEvents": "8760h"`,
			"retention.auditEvents must be positive",
		},
		{
			"batch timeout missing", `"eventBatchTimeout": ""`,
			`"eventBatchTimeout": "30s"`,
			"missing meshAPIServer.eventBatchTimeout",
		},
		{
			"peer timeout not shorter than the batch timeout",
			`"eventPeerTimeout": "30s"`, `"eventPeerTimeout": "20s"`,
			"eventPeerTimeout must be shorter than eventBatchTimeout",
		},
		{
			"batch timeout not shorter than the lease",
			`"eventBatchTimeout": "60s"`, `"eventBatchTimeout": "30s"`,
			"must be shorter than the 1m0s federation event lease",
		},
		{
			"audit retention below the floor", `"auditEvents": "8760m"`,
			`"auditEvents": "8760h"`,
			"retention.auditEvents must be at least 2160h0m0s",
		},
		{
			"federation retention below the floor",
			`"federationHistory": "2159h"`, `"federationHistory": "8760h"`,
			"retention.federationHistory must be at least 2160h0m0s",
		},
		{
			"federation retention", `"federationHistory": ""`,
			`"federationHistory": "8760h"`,
			"missing retention.federationHistory",
		},
		{
			"moderation retention", `"moderationRecords": "0s"`,
			`"moderationRecords": "8760h"`,
			"retention.moderationRecords must be positive",
		},
	} {
		path := writeConfig(t, passwordFile, "")
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(contents), test.old) {
			t.Fatalf("%s: base config lacks %s", test.name, test.old)
		}
		if err := os.WriteFile(path, []byte(strings.Replace(
			string(contents), test.old, test.replacement, 1,
		)), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadFile(path); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: LoadFile() error = %v, want %q", test.name, err, test.want)
		}
	}
	path := writeConfig(t, passwordFile, "")
	config, err := LoadFile(path)
	if err != nil || config.Workers.DeliverFederationEventsConcurrency != 4 ||
		config.Workers.EnsurePartitionsTimer != 24*time.Hour ||
		config.Workers.FederationEventMaxAge != 720*time.Hour ||
		config.Retention.AuditEvents != 8760*time.Hour ||
		config.Retention.FederationHistory != 8760*time.Hour {
		t.Fatalf("workers = %+v, err = %v", config.Workers, err)
	}
}

func TestLoadFileRejectsOfferedPlansRules(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	for _, test := range []struct {
		name        string
		replacement string
		wantError   string
	}{
		{
			"empty", `"offeredPlans": []`,
			"hubAPIServer.offeredPlans must not be empty",
		},
		{
			"unknown plan", `"offeredPlans": ["hub-free-tier", "hub-gold-tier"]`,
			"unknown plan",
		},
		{
			"duplicate",
			`"offeredPlans": ["hub-free-tier", "hub-free-tier"]`,
			"duplicate plan",
		},
		{
			"missing free tier", `"offeredPlans": ["hub-silver-tier"]`,
			"must include",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := writeConfig(t, passwordFile, "")
			contents, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			contents = []byte(strings.Replace(
				string(contents),
				`"offeredPlans": ["hub-free-tier", "hub-silver-tier"]`,
				test.replacement, 1,
			))
			if err := os.WriteFile(path, contents, 0o600); err != nil {
				t.Fatal(err)
			}
			_, err = LoadFile(path)
			if err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Fatalf(
					"LoadFile() error = %v, want error containing %q",
					err, test.wantError,
				)
			}
		})
	}
}

func TestOpeningSearchCacheHasDefaultsAndBounds(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	const plans = `"offeredPlans": ["hub-free-tier", "hub-silver-tier"]`
	load := func(cache string) (Config, error) {
		t.Helper()
		path := writeConfig(t, passwordFile, "")
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if cache != "" {
			contents = []byte(strings.Replace(string(contents), plans,
				plans+`, "openingSearchCache": `+cache, 1))
		}
		if err := os.WriteFile(path, contents, 0o600); err != nil {
			t.Fatal(err)
		}
		return LoadFile(path)
	}
	for cache, want := range map[string]OpeningSearchCache{
		"":                                {TTL: 5 * time.Minute, MaxBytes: 32 << 20},
		`{"ttl": "7m", "maxBytes": 1024}`: {TTL: 7 * time.Minute, MaxBytes: 1024},
	} {
		cfg, err := load(cache)
		if err != nil || cfg.HubAPIServer.OpeningSearchCache != want {
			t.Fatalf("cache %q = %+v, %v", cache, cfg.HubAPIServer.OpeningSearchCache, err)
		}
	}
	for cache, want := range map[string]string{
		`{"ttl": "8m", "maxBytes": 1024}`: "at most 7m0s",
		`{"ttl": "0s", "maxBytes": 1024}`: "must be positive",
		`{"ttl": "5m", "maxBytes": 0}`:    "maxBytes must be positive",
		`{"maxBytes": 1024}`:              "openingSearchCache.ttl",
	} {
		if _, err := load(cache); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("cache %s: error = %v, want %q", cache, err, want)
		}
	}
}

func TestLoadFileRejectsMissingOfferedPlans(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	path := writeConfig(t, passwordFile, "")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	contents = []byte(strings.Replace(
		string(contents),
		`,
    "offeredPlans": ["hub-free-tier", "hub-silver-tier"]`,
		"", 1,
	))
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = LoadFile(path)
	if err == nil || !strings.Contains(
		err.Error(), "hubAPIServer.offeredPlans must not be empty",
	) {
		t.Fatalf("LoadFile() error = %v, want empty offeredPlans error", err)
	}
}

func TestLoadFileRequiresPositiveMaxConnections(t *testing.T) {
	passwordFile := filepath.Join(t.TempDir(), "password")
	valid, err := os.ReadFile(writeConfig(t, passwordFile, ""))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFile(writeConfig(t, passwordFile, ""))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Database.MaxConnections; got != (MaxConnections{
		AdminAPI: 5, HubAPI: 20, OrgsAPI: 10, MeshAPI: 10,
		MCPServer: 5, Workers: 10,
	}) {
		t.Fatalf("max connections = %+v", got)
	}
	for _, service := range []string{
		"adminAPI", "hubAPI", "orgsAPI", "meshAPI", "mcpServer", "workers",
	} {
		for _, value := range []string{"0", "-1", "null"} {
			t.Run(service+"="+value, func(t *testing.T) {
				pattern := regexp.MustCompile(`"` + service + `": \d+`)
				changed := pattern.ReplaceAllString(
					string(valid), `"`+service+`": `+value,
				)
				path := filepath.Join(t.TempDir(), "config.json")
				if err := os.WriteFile(path, []byte(changed), 0o600); err != nil {
					t.Fatal(err)
				}
				_, err := LoadFile(path)
				want := "database.maxConnections." + service +
					" must be a positive integer"
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("LoadFile() error = %v, want %q", err, want)
				}
			})
		}
	}
}

func TestCheckedInConfigs(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	for _, region := range []string{"deu", "ind1", "sgp", "usa1"} {
		for _, test := range []struct {
			path string
			env  Environment
		}{
			{
				filepath.Join(root, "config", "ci", region+".json"),
				EnvironmentCI,
			},
			{
				filepath.Join(root, "config", region+".json"),
				EnvironmentDev,
			},
			{
				filepath.Join(root, "deploy", "production", region, "config.json"),
				EnvironmentProduction,
			},
			{
				filepath.Join(root, "deploy", "staging", region, "config.json"),
				EnvironmentStaging,
			},
		} {
			t.Run(test.path, func(t *testing.T) {
				cfg, err := LoadFile(test.path)
				if err != nil {
					t.Fatal(err)
				}
				if cfg.TenantID != region || cfg.Env != test.env {
					t.Fatalf(
						"config identifies tenant %q in %q, want tenant %q in %q",
						cfg.TenantID, cfg.Env, region, test.env,
					)
				}
				// PostgreSQL's default max_connections is 100; migrations,
				// exporters, and administrators need the rest.
				pools := cfg.Database.MaxConnections
				if got := pools.AdminAPI + pools.HubAPI + pools.OrgsAPI +
					pools.MeshAPI + pools.MCPServer + pools.Workers; got > 70 {
					t.Fatalf("pool sizes add up to %d, want at most 70", got)
				}
			})
		}
	}
}

// The profiling templates carry @TENANT_IP@, which the deploy target replaces
// with the host's address.
func TestCheckedInProfilingConfigs(t *testing.T) {
	root := filepath.Join("..", "..", "..", "deploy", "profiling")
	for _, region := range []string{"deu", "sgp"} {
		t.Run(region, func(t *testing.T) {
			contents, err := os.ReadFile(filepath.Join(root, region, "config.json"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(contents), "@TENANT_IP@") {
				t.Fatalf("%s config no longer holds @TENANT_IP@", region)
			}
			path := filepath.Join(t.TempDir(), "config.json")
			filled := strings.ReplaceAll(string(contents), "@TENANT_IP@", "192.0.2.10")
			if err := os.WriteFile(path, []byte(filled), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := LoadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.TenantID != region || cfg.Env != EnvironmentProfiling {
				t.Fatalf(
					"config identifies tenant %q in %q, want %q in profiling",
					cfg.TenantID, cfg.Env, region,
				)
			}
		})
	}
}

func writeConfig(t *testing.T, passwordFile, extraWorkerField string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	contents := fmt.Sprintf(`{
  "countryTableFile": "/etc/vetchium/country-table.json",
  "tenantId": "sgp",
  "env": "dev",
  "database": {
    "host": "db",
    "port": 5433,
    "user": "pguser",
    "name": "tenant_db",
    "passwordFile": %q,
    "sslMode": "verify-full",
    "maxConnections": {"adminAPI": 5, "hubAPI": 20, "orgsAPI": 10, "meshAPI": 10, "mcpServer": 5, "workers": 10}
  },
  "countryShards": {
    "refreshTimer": "5m"
  },
  "workers": {
    "retryBackoffLimit": "5m",
    "pruneAdminSessionsTimer": "1h",
    "pruneEphemeralDataTimer": "1h",
    "deliverHubEmailTimer": "1s",
    "hubEmailLeaseTTL": "1m",
    "hubEmailMaxAttempts": 5,
    "advanceHubSubscriptionsTimer": "1m",
    "expireOrgOpeningsTimer": "1m",
    "expireOrgEngagementsTimer": "1m",
    "expireApplicationOffersTimer": "1m",
    "retainApplicationsTimer": "1m",
    "withdrawSuspendedApplicationsTimer": "1m",
    "retainOrgContactsTimer": "1m",
    "expireChatRequestsTimer": "1m",
    "refreshHubApplicationsTimer": "1m",
    "reapHubPendingRepliesTimer": "1m",
    "reapHubPendingFollowsTimer": "1m",
    "cleanRemovedHubPostsTimer": "1m",
    "purgeHubPostsTimer": "1m",
    "fanOutHubPostsTimer": "1m",
    "applyHubCountsTimer": "1m",
    "trimHubTimelinesTimer": "1m",
    "reapHubRelationshipsTimer": "1m",
    "reconcileHubSignupTimer": "1m",
    "reconcileHubEmailChangeTimer": "1m",
    "driveFederationCommandsTimer": "1m",
    "deliverFederationEventsTimer": "1m",
    "deliverFederationEventsConcurrency": 4,
    "ensurePartitionsTimer": "24h",
    "dropExpiredPartitionsTimer": "24h",
    "pruneFederationHistoryTimer": "24h",
    "federationEventMaxAge": "720h",
    "deliverOrgEmailTimer": "1s",
    "orgEmailLeaseTTL": "1m",
    "orgEmailMaxAttempts": 5,
    "reconcileOrgSignupTimer": "1m",
    "verifyOrgDomainsTimer": "1m"%s
  },
  "adminAPIServer": {
    "sessionTTL": "24h"
  },
  "globalCoordinator": {
    "baseURL": "https://global-coordinator:8080",
    "requestTimeout": "5s",
    "tls": {
      "certificateFile": "/run/secrets/mesh_client_certificate",
      "keyFile": "/run/secrets/mesh_client_key",
      "caFile": "/run/secrets/mesh_ca_certificate",
      "serverName": "global-coordinator.mesh.vetchium.com"
    }
  },
  "meshAPIServer": {
    "baseURL": "http://mesh-api-sgp:8080",
    "credentialFile": "/run/secrets/mesh_credential",
    "requestTimeout": "5s",
    "eventBatchTimeout": "30s",
    "eventPeerTimeout": "20s",
    "peerAddress": ":8443",
    "peerTLS": {
      "certificateFile": "/run/secrets/mesh_server_certificate",
      "keyFile": "/run/secrets/mesh_server_key",
      "clientCAFile": "/run/secrets/mesh_ca_certificate"
    }
  },
  "hubAPIServer": {
    "sessionTTL": "24h",
    "rememberedSessionTTL": "6360h",
    "publicBaseURL": "http://vetchium.localhost",
    "offeredPlans": ["hub-free-tier", "hub-silver-tier"]
  },
  "objectStorage": {
    "privateBaseURL": "http://seaweedfs-sgp:8333",
    "mediaBaseURL": "http://media.sgp.localhost",
    "accessKeyFile": "/run/secrets/seaweed_s3_access_key",
    "secretKeyFile": "/run/secrets/seaweed_s3_secret_key"
  },
  "smtp": {
    "host": "mailpit",
    "port": 1025,
    "fromAddress": "no-reply@vetchium.local",
    "fromName": "Vetchium",
    "usernameFile": "",
    "passwordFile": "",
    "startTLS": "disabled",
    "connectionTimeout": "5s"
  },
  "orgsAPIServer": {
    "sessionTTL": "12h",
    "signupTTL": "168h",
    "invitationTTL": "168h",
    "publicBaseURL": "http://orgs.vetchium.localhost/"
  },
  "orgDomainVerification": {
    "resolverAddress": "dns-dev:53",
    "lookupTimeout": "5s",
    "checkInterval": "168h",
    "failureThreshold": 2,
    "failingGracePeriod": "720h",
    "inconclusiveRetry": "1h",
    "inconclusiveLimit": "168h"
  },
  "orgBilling": {
    "offeredPlans": ["org-free-tier", "org-silver-tier", "org-gold-tier"]
  },
  "retention": {
    "auditEvents": "8760h",
    "federationHistory": "8760h",
    "moderationRecords": "8760h"
  },
  "marketplace": {
    "deletedPartyConversationRetention": "8760h",
    "conversationWindow": "2160h"
  },
  "mcpServer": {}
}`, passwordFile, extraWorkerField)
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOrgUnavailableFixtureConfiguration(t *testing.T) {
	t.Parallel()
	cfg, err := LoadFile(filepath.Join("..", "..", "..", "config", "ci", "fixtures", "orgs-unavailable.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Env != EnvironmentCI || cfg.TenantID != "sgp" || cfg.OrgsAPIServer.Signup.Enabled {
		t.Fatal("Org unavailable fixture must be a CI sgp instance with signup unavailable")
	}
	catalog, err := countrytable.Load(filepath.Join("..", "..", "..", "config", "ci", "fixtures", "orgs-unavailable-country-table.json"))
	if err != nil {
		t.Fatal(err)
	}
	if catalog.OrgSignupEnabled(cfg.TenantID) != cfg.OrgsAPIServer.Signup.Enabled {
		t.Fatal("fixture signup catalog and API must agree")
	}
}
