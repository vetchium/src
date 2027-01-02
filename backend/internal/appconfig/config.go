// Package appconfig loads the shared, non-secret backend configuration.
package appconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/mail"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	subscriptionspec "github.com/vetchium/src/typespec/hub/subscriptions"
	orgsubscriptionspec "github.com/vetchium/src/typespec/orgs/subscriptions"

	"backend/internal/answercache"
	"backend/internal/countrytable"
)

const defaultPath = "/etc/vetchium/config.json"
const defaultAdminCredentialKeyPath = "/run/secrets/admin_credential_key"
const defaultHubCredentialKeyPath = "/run/secrets/hub_credential_key"
const defaultOrgsCredentialKeyPath = "/run/secrets/orgs_credential_key"
const defaultIdentityDigestKeyPath = "/run/secrets/identity_digest_key"

type Config struct {
	CountryTableFile      string
	CountryShards         CountryShards
	TenantID              string
	Env                   Environment
	Database              Database
	Workers               Workers
	AdminAPIServer        AdminAPIServer
	GlobalCoordinator     GlobalCoordinator
	MeshAPIServer         MeshAPIServer
	HubAPIServer          HubAPIServer
	ObjectStorage         ObjectStorage
	SMTP                  SMTP
	OrgsAPIServer         OrgsAPIServer
	OrgDomainVerification OrgDomainVerification
	OrgBilling            OrgBilling
	Marketplace           Marketplace
	Retention             Retention
	MCPServer             Server
	// AI is nil when the tenant offers no AI.
	AI *AI
}

type Environment string

const (
	EnvironmentCI         Environment = "ci"
	EnvironmentDev        Environment = "dev"
	EnvironmentProduction Environment = "production"
	EnvironmentProfiling  Environment = "profiling"
	EnvironmentStaging    Environment = "staging"
)

type Database struct {
	Host         string
	Port         uint16
	User         string
	Name         string
	PasswordFile string
	SSLMode      string
	// MaxConnections is the pgx pool size of each service. One tenant's
	// services together must stay well below PostgreSQL max_connections
	// (database.md).
	MaxConnections MaxConnections
}

type MaxConnections struct {
	AdminAPI  int32
	HubAPI    int32
	OrgsAPI   int32
	MeshAPI   int32
	MCPServer int32
	Workers   int32
}

type AdminAPIServer struct {
	SessionTTL time.Duration
}

// CountryShards configures the tenant's copy of the country_shards table.
type CountryShards struct {
	// RefreshTimer is how often the workers refresh the copy from the
	// directory and the other processes reload it.
	RefreshTimer time.Duration
}

type fileCountryShards struct {
	RefreshTimer string `json:"refreshTimer"`
}

type Workers struct {
	RetryBackoffLimit                  time.Duration
	PruneAdminSessionsTimer            time.Duration
	PruneEphemeralDataTimer            time.Duration
	DeliverHubEmailTimer               time.Duration
	HubEmailLeaseTTL                   time.Duration
	HubEmailMaxAttempts                int
	AdvanceHubSubscriptionsTimer       time.Duration
	ExpireOrgOpeningsTimer             time.Duration
	ExpireOrgEngagementsTimer          time.Duration
	ExpireApplicationOffersTimer       time.Duration
	RetainApplicationsTimer            time.Duration
	WithdrawSuspendedApplicationsTimer time.Duration
	RetainOrgContactsTimer             time.Duration
	ExpireChatRequestsTimer            time.Duration
	RefreshHubApplicationsTimer        time.Duration
	ReapHubPendingRepliesTimer         time.Duration
	ReapHubPendingFollowsTimer         time.Duration
	CleanRemovedHubPostsTimer          time.Duration
	PurgeHubPostsTimer                 time.Duration
	FanOutHubPostsTimer                time.Duration
	ApplyHubCountsTimer                time.Duration
	TrimHubTimelinesTimer              time.Duration
	ReapHubRelationshipsTimer          time.Duration
	ReconcileHubSignupTimer            time.Duration
	ReconcileHubEmailChangeTimer       time.Duration
	DriveFederationCommandsTimer       time.Duration
	DeliverFederationEventsTimer       time.Duration
	DeliverFederationEventsConcurrency int
	EnsurePartitionsTimer              time.Duration
	DropExpiredPartitionsTimer         time.Duration
	PruneFederationHistoryTimer        time.Duration
	// FederationEventMaxAge is the age after which the sender stops
	// retrying an event and marks it failed.
	FederationEventMaxAge   time.Duration
	DeliverOrgEmailTimer    time.Duration
	OrgEmailLeaseTTL        time.Duration
	OrgEmailMaxAttempts     int
	ReconcileOrgSignupTimer time.Duration
	VerifyOrgDomainsTimer   time.Duration
}

type HubAPIServer struct {
	Signup               countrytable.Admission
	SessionTTL           time.Duration
	RememberedSessionTTL time.Duration
	PublicBaseURL        string
	OfferedPlans         []subscriptionspec.Plan
	OpeningSearchCache   OpeningSearchCache
}

// OpeningSearchCache bounds the answers of other tenants that each hub-api
// process keeps in memory (agent-guides/openings.md).
type OpeningSearchCache struct {
	TTL      time.Duration
	MaxBytes int
}

// The cache of a config that names none.
const (
	defaultOpeningSearchCacheTTL      = 5 * time.Minute
	defaultOpeningSearchCacheMaxBytes = 32 << 20
)

type OrgsAPIServer struct {
	Signup countrytable.Admission
	// AllowSpecialUseDomains admits signups for names such as acme.test,
	// which no public DNS can serve. Production leaves it false.
	AllowSpecialUseDomains bool
	SessionTTL             time.Duration
	SignupTTL              time.Duration
	InvitationTTL          time.Duration
	PublicBaseURL          string
}

// OrgBilling sets which Org plans a tenant offers.
type OrgBilling struct {
	OfferedPlans []orgsubscriptionspec.Plan
}

// OrgDomainVerification sets how Org domain TXT records are looked up and how
// the re-verification lifecycle in agent-guides/orgs.md is timed.
type OrgDomainVerification struct {
	// ResolverAddress is the only resolver queried; there is no fallback to
	// the system resolver.
	ResolverAddress string
	// TrustReservedDomains makes every name under the reserved .test and
	// .example TLDs verify without a lookup. Production leaves it false.
	TrustReservedDomains bool
	LookupTimeout        time.Duration
	CheckInterval        time.Duration
	FailureThreshold     int
	FailingGracePeriod   time.Duration
	InconclusiveRetry    time.Duration
	InconclusiveLimit    time.Duration
}

// MinimumRetention is the shortest retention of the audit and federation
// history tables (90 days).
const MinimumRetention = 2160 * time.Hour

// Retention is how long the tenant keeps records that no product feature
// reads again. Whole monthly partitions older than it are dropped, so a
// record may outlive it by up to a month.
type Retention struct {
	AuditEvents time.Duration
	// FederationHistory covers delivered outbox rows, received-event
	// receipts and watermarks, and failed outbox rows.
	FederationHistory time.Duration
	// ModerationRecords is how long a closed moderation case is kept after its
	// last activity (MOD-RET-001). Rows, not partitions, are deleted.
	ModerationRecords time.Duration
}

type Marketplace struct {
	DeletedPartyConversationRetention time.Duration
	// ConversationWindow is how long each side's activity lets the other
	// write (MKT-REQ-004); the Hub user's tenant sends it with each command.
	ConversationWindow time.Duration
}

type ObjectStorage struct {
	PrivateBaseURL string
	MediaBaseURL   string
	AccessKeyFile  string
	SecretKeyFile  string
}

type SMTP struct {
	Host              string
	Port              uint16
	FromAddress       string
	FromName          string
	UsernameFile      string
	PasswordFile      string
	StartTLS          StartTLSMode
	ConnectionTimeout time.Duration
}

type StartTLSMode string

const (
	StartTLSDisabled      StartTLSMode = "disabled"
	StartTLSOpportunistic StartTLSMode = "opportunistic"
	StartTLSRequired      StartTLSMode = "required"
)

// GlobalCoordinator is the mesh API's mutually authenticated link to the
// coordinator. No other tenant process may dial the coordinator.
type GlobalCoordinator struct {
	BaseURL        string
	RequestTimeout time.Duration
	TLS            MeshClientTLS
}

type MeshClientTLS struct {
	CertificateFile string
	KeyFile         string
	CAFile          string
	ServerName      string
}

type MeshServerTLS struct {
	CertificateFile string
	KeyFile         string
	ClientCAFile    string
}

// MeshAPIServer is this tenant's own mesh API: the origin hub-api dials for
// region discovery, and the credential both sides of that hop present. A
// compromised hub-api therefore cannot reach the coordinator or another
// tenant's mesh.
type MeshAPIServer struct {
	BaseURL        string
	CredentialFile string
	RequestTimeout time.Duration
	// EventBatchTimeout bounds the workers' relay call of one event batch,
	// which covers up to 100 directory lookups and the peer calls;
	// EventPeerTimeout bounds one peer call inside it.
	EventBatchTimeout time.Duration
	EventPeerTimeout  time.Duration
	PeerAddress       string
	PeerTLS           MeshServerTLS
}

// FederationEventLease is how long the event deliverer leases a claimed batch.
// The batch relay timeout nests inside it.
const FederationEventLease = time.Minute

type Server struct{}

type fileConfig struct {
	CountryTableFile      string                     `json:"countryTableFile"`
	CountryShards         fileCountryShards          `json:"countryShards"`
	TenantID              string                     `json:"tenantId"`
	Env                   string                     `json:"env"`
	Database              fileDatabase               `json:"database"`
	Workers               fileWorkers                `json:"workers"`
	AdminAPIServer        *fileAdminAPIServer        `json:"adminAPIServer"`
	GlobalCoordinator     *fileGlobalCoordinator     `json:"globalCoordinator"`
	MeshAPIServer         *fileMeshAPIServer         `json:"meshAPIServer"`
	HubAPIServer          *fileHubAPIServer          `json:"hubAPIServer"`
	ObjectStorage         *fileObjectStorage         `json:"objectStorage"`
	SMTP                  *fileSMTP                  `json:"smtp"`
	OrgsAPIServer         *fileOrgsAPIServer         `json:"orgsAPIServer"`
	OrgDomainVerification *fileOrgDomainVerification `json:"orgDomainVerification"`
	OrgBilling            *fileOrgBilling            `json:"orgBilling"`
	Marketplace           *fileMarketplace           `json:"marketplace"`
	Retention             *fileRetention             `json:"retention"`
	MCPServer             *Server                    `json:"mcpServer"`
	AI                    *fileAI                    `json:"ai"`
}

type fileRetention struct {
	AuditEvents       string `json:"auditEvents"`
	FederationHistory string `json:"federationHistory"`
	ModerationRecords string `json:"moderationRecords"`
}

type fileMarketplace struct {
	DeletedPartyConversationRetention string `json:"deletedPartyConversationRetention"`
	ConversationWindow                string `json:"conversationWindow"`
}

type fileGlobalCoordinator struct {
	BaseURL        string            `json:"baseURL"`
	RequestTimeout string            `json:"requestTimeout"`
	TLS            fileMeshClientTLS `json:"tls"`
}

type fileMeshClientTLS struct {
	CertificateFile string `json:"certificateFile"`
	KeyFile         string `json:"keyFile"`
	CAFile          string `json:"caFile"`
	ServerName      string `json:"serverName"`
}

type fileMeshAPIServer struct {
	BaseURL           string            `json:"baseURL"`
	CredentialFile    string            `json:"credentialFile"`
	RequestTimeout    string            `json:"requestTimeout"`
	EventBatchTimeout string            `json:"eventBatchTimeout"`
	EventPeerTimeout  string            `json:"eventPeerTimeout"`
	PeerAddress       string            `json:"peerAddress"`
	PeerTLS           fileMeshServerTLS `json:"peerTLS"`
}

type fileMeshServerTLS struct {
	CertificateFile string `json:"certificateFile"`
	KeyFile         string `json:"keyFile"`
	ClientCAFile    string `json:"clientCAFile"`
}

type fileDatabase struct {
	Host         string `json:"host"`
	Port         int    `json:"port"`
	User         string `json:"user"`
	Name         string `json:"name"`
	PasswordFile string `json:"passwordFile"`
	SSLMode      string `json:"sslMode"`

	MaxConnections fileMaxConnections `json:"maxConnections"`
}

type fileMaxConnections struct {
	AdminAPI  int32 `json:"adminAPI"`
	HubAPI    int32 `json:"hubAPI"`
	OrgsAPI   int32 `json:"orgsAPI"`
	MeshAPI   int32 `json:"meshAPI"`
	MCPServer int32 `json:"mcpServer"`
	Workers   int32 `json:"workers"`
}

type fileAdminAPIServer struct {
	SessionTTL string `json:"sessionTTL"`
}

type fileWorkers struct {
	RetryBackoffLimit                  string `json:"retryBackoffLimit"`
	PruneAdminSessionsTimer            string `json:"pruneAdminSessionsTimer"`
	PruneEphemeralDataTimer            string `json:"pruneEphemeralDataTimer"`
	DeliverHubEmailTimer               string `json:"deliverHubEmailTimer"`
	HubEmailLeaseTTL                   string `json:"hubEmailLeaseTTL"`
	HubEmailMaxAttempts                int    `json:"hubEmailMaxAttempts"`
	AdvanceHubSubscriptionsTimer       string `json:"advanceHubSubscriptionsTimer"`
	ExpireOrgOpeningsTimer             string `json:"expireOrgOpeningsTimer"`
	ExpireOrgEngagementsTimer          string `json:"expireOrgEngagementsTimer"`
	ExpireApplicationOffersTimer       string `json:"expireApplicationOffersTimer"`
	RetainApplicationsTimer            string `json:"retainApplicationsTimer"`
	WithdrawSuspendedApplicationsTimer string `json:"withdrawSuspendedApplicationsTimer"`
	RetainOrgContactsTimer             string `json:"retainOrgContactsTimer"`
	ExpireChatRequestsTimer            string `json:"expireChatRequestsTimer"`
	RefreshHubApplicationsTimer        string `json:"refreshHubApplicationsTimer"`
	ReapHubPendingRepliesTimer         string `json:"reapHubPendingRepliesTimer"`
	ReapHubPendingFollowsTimer         string `json:"reapHubPendingFollowsTimer"`
	CleanRemovedHubPostsTimer          string `json:"cleanRemovedHubPostsTimer"`
	PurgeHubPostsTimer                 string `json:"purgeHubPostsTimer"`
	FanOutHubPostsTimer                string `json:"fanOutHubPostsTimer"`
	ApplyHubCountsTimer                string `json:"applyHubCountsTimer"`
	TrimHubTimelinesTimer              string `json:"trimHubTimelinesTimer"`
	ReapHubRelationshipsTimer          string `json:"reapHubRelationshipsTimer"`
	ReconcileHubSignupTimer            string `json:"reconcileHubSignupTimer"`
	ReconcileHubEmailChangeTimer       string `json:"reconcileHubEmailChangeTimer"`
	DriveFederationCommandsTimer       string `json:"driveFederationCommandsTimer"`
	DeliverFederationEventsTimer       string `json:"deliverFederationEventsTimer"`
	DeliverFederationEventsConcurrency int    `json:"deliverFederationEventsConcurrency"`
	EnsurePartitionsTimer              string `json:"ensurePartitionsTimer"`
	DropExpiredPartitionsTimer         string `json:"dropExpiredPartitionsTimer"`
	PruneFederationHistoryTimer        string `json:"pruneFederationHistoryTimer"`
	FederationEventMaxAge              string `json:"federationEventMaxAge"`
	DeliverOrgEmailTimer               string `json:"deliverOrgEmailTimer"`
	OrgEmailLeaseTTL                   string `json:"orgEmailLeaseTTL"`
	OrgEmailMaxAttempts                int    `json:"orgEmailMaxAttempts"`
	ReconcileOrgSignupTimer            string `json:"reconcileOrgSignupTimer"`
	VerifyOrgDomainsTimer              string `json:"verifyOrgDomainsTimer"`
}

type fileHubAPIServer struct {
	Signup               *countrytable.Admission `json:"signup"`
	SessionTTL           string                  `json:"sessionTTL"`
	RememberedSessionTTL string                  `json:"rememberedSessionTTL"`
	PublicBaseURL        string                  `json:"publicBaseURL"`
	OfferedPlans         []string                `json:"offeredPlans"`
	OpeningSearchCache   *fileOpeningSearchCache `json:"openingSearchCache"`
}

type fileOpeningSearchCache struct {
	TTL      string `json:"ttl"`
	MaxBytes int    `json:"maxBytes"`
}

func parseOpeningSearchCache(raw *fileOpeningSearchCache) (OpeningSearchCache, error) {
	if raw == nil {
		return OpeningSearchCache{
			TTL:      defaultOpeningSearchCacheTTL,
			MaxBytes: defaultOpeningSearchCacheMaxBytes,
		}, nil
	}
	ttl, err := positiveDuration("hubAPIServer.openingSearchCache.ttl", raw.TTL)
	if err != nil {
		return OpeningSearchCache{}, err
	}
	// A cached answer holds signed logo links, which must outlive it.
	if ttl > answercache.MaxTTL {
		return OpeningSearchCache{}, fmt.Errorf(
			"hubAPIServer.openingSearchCache.ttl must be at most %s", answercache.MaxTTL)
	}
	if raw.MaxBytes <= 0 {
		return OpeningSearchCache{}, fmt.Errorf(
			"hubAPIServer.openingSearchCache.maxBytes must be positive")
	}
	return OpeningSearchCache{TTL: ttl, MaxBytes: raw.MaxBytes}, nil
}

type fileOrgsAPIServer struct {
	Signup                 *countrytable.Admission `json:"signup"`
	AllowSpecialUseDomains bool                    `json:"allowSpecialUseDomains"`
	SessionTTL             string                  `json:"sessionTTL"`
	SignupTTL              string                  `json:"signupTTL"`
	InvitationTTL          string                  `json:"invitationTTL"`
	PublicBaseURL          string                  `json:"publicBaseURL"`
}

type fileOrgBilling struct {
	OfferedPlans []string `json:"offeredPlans"`
}

type fileOrgDomainVerification struct {
	ResolverAddress      string `json:"resolverAddress"`
	TrustReservedDomains bool   `json:"trustReservedDomains"`
	LookupTimeout        string `json:"lookupTimeout"`
	CheckInterval        string `json:"checkInterval"`
	FailureThreshold     int    `json:"failureThreshold"`
	FailingGracePeriod   string `json:"failingGracePeriod"`
	InconclusiveRetry    string `json:"inconclusiveRetry"`
	InconclusiveLimit    string `json:"inconclusiveLimit"`
}

type fileObjectStorage struct {
	PrivateBaseURL string `json:"privateBaseURL"`
	MediaBaseURL   string `json:"mediaBaseURL"`
	AccessKeyFile  string `json:"accessKeyFile"`
	SecretKeyFile  string `json:"secretKeyFile"`
}

type fileSMTP struct {
	Host              string `json:"host"`
	Port              int    `json:"port"`
	FromAddress       string `json:"fromAddress"`
	FromName          string `json:"fromName"`
	UsernameFile      string `json:"usernameFile"`
	PasswordFile      string `json:"passwordFile"`
	StartTLS          string `json:"startTLS"`
	ConnectionTimeout string `json:"connectionTimeout"`
}

func Load() (Config, error) {
	path := os.Getenv("APP_CONFIG_FILE")
	if path == "" {
		path = defaultPath
	}
	config, err := LoadFile(path)
	if err != nil {
		return Config{}, err
	}

	// These overrides preserve the ability to use a database name and TLS mode
	// supplied by Compose. A Kubernetes ConfigMap can set both values directly
	// in the JSON and omit the overrides.
	if value := os.Getenv("PGDATABASE"); value != "" {
		config.Database.Name = value
	}
	if value := os.Getenv("PGSSLMODE"); value != "" {
		config.Database.SSLMode = value
	}
	return config, nil
}

func LoadFile(path string) (Config, error) {
	contents, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read application config %q: %w", path, err)
	}

	var raw fileConfig
	decoder := json.NewDecoder(bytes.NewReader(contents))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&raw); err != nil {
		return Config{}, fmt.Errorf("decode application config %q: %w", path, err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			err = fmt.Errorf("multiple JSON values")
		}
		return Config{}, fmt.Errorf("decode application config %q: %w", path, err)
	}

	if err := required("tenantId", raw.TenantID); err != nil {
		return Config{}, configError(path, err)
	}
	environment := Environment(raw.Env)
	switch environment {
	case EnvironmentCI, EnvironmentDev, EnvironmentProduction,
		EnvironmentProfiling, EnvironmentStaging:
	default:
		err := fmt.Errorf("env must be one of ci, dev, production, profiling, staging")
		return Config{}, configError(path, err)
	}
	if err := required("database.host", raw.Database.Host); err != nil {
		return Config{}, configError(path, err)
	}
	if raw.Database.Port < 1 || raw.Database.Port > 65535 {
		err := fmt.Errorf("database.port must be between 1 and 65535")
		return Config{}, configError(path, err)
	}
	for name, value := range map[string]string{
		"database.user":         raw.Database.User,
		"database.name":         raw.Database.Name,
		"database.passwordFile": raw.Database.PasswordFile,
		"database.sslMode":      raw.Database.SSLMode,
	} {
		if err := required(name, value); err != nil {
			return Config{}, configError(path, err)
		}
	}
	for name, value := range map[string]int32{
		"database.maxConnections.adminAPI":  raw.Database.MaxConnections.AdminAPI,
		"database.maxConnections.hubAPI":    raw.Database.MaxConnections.HubAPI,
		"database.maxConnections.orgsAPI":   raw.Database.MaxConnections.OrgsAPI,
		"database.maxConnections.meshAPI":   raw.Database.MaxConnections.MeshAPI,
		"database.maxConnections.mcpServer": raw.Database.MaxConnections.MCPServer,
		"database.maxConnections.workers":   raw.Database.MaxConnections.Workers,
	} {
		if value < 1 {
			err := fmt.Errorf("%s must be a positive integer", name)
			return Config{}, configError(path, err)
		}
	}

	if raw.AdminAPIServer == nil {
		err := fmt.Errorf("missing adminAPIServer")
		return Config{}, configError(path, err)
	}
	if raw.HubAPIServer == nil {
		err := fmt.Errorf("missing hubAPIServer")
		return Config{}, configError(path, err)
	}
	if raw.ObjectStorage == nil {
		return Config{}, configError(path, fmt.Errorf("missing objectStorage"))
	}
	if raw.SMTP == nil {
		err := fmt.Errorf("missing smtp")
		return Config{}, configError(path, err)
	}
	if raw.OrgsAPIServer == nil {
		err := fmt.Errorf("missing orgsAPIServer")
		return Config{}, configError(path, err)
	}
	if raw.OrgDomainVerification == nil {
		err := fmt.Errorf("missing orgDomainVerification")
		return Config{}, configError(path, err)
	}
	if raw.OrgBilling == nil {
		err := fmt.Errorf("missing orgBilling")
		return Config{}, configError(path, err)
	}
	if raw.MCPServer == nil {
		err := fmt.Errorf("missing mcpServer")
		return Config{}, configError(path, err)
	}
	if raw.GlobalCoordinator == nil {
		err := fmt.Errorf("missing globalCoordinator")
		return Config{}, configError(path, err)
	}
	if raw.MeshAPIServer == nil {
		err := fmt.Errorf("missing meshAPIServer")
		return Config{}, configError(path, err)
	}
	// Every tenant program loads the country table from this path and refuses
	// to start without it, so an absent setting is a configuration error rather
	// than something to discover at boot.
	if err := required(
		"countryTableFile", raw.CountryTableFile,
	); err != nil {
		return Config{}, configError(path, err)
	}
	coordinatorURL, err := url.Parse(raw.GlobalCoordinator.BaseURL)
	if err != nil || coordinatorURL.Scheme == "" || coordinatorURL.Host == "" ||
		coordinatorURL.Scheme != "https" ||
		coordinatorURL.User != nil || coordinatorURL.RawQuery != "" ||
		coordinatorURL.Fragment != "" {
		err := fmt.Errorf("globalCoordinator.baseURL must be an HTTPS origin")
		return Config{}, configError(path, err)
	}
	if coordinatorURL.Path != "" && coordinatorURL.Path != "/" {
		err := fmt.Errorf("globalCoordinator.baseURL must not contain a path")
		return Config{}, configError(path, err)
	}
	for _, field := range []struct {
		name  string
		value string
	}{
		{"globalCoordinator.tls.certificateFile", raw.GlobalCoordinator.TLS.CertificateFile},
		{"globalCoordinator.tls.keyFile", raw.GlobalCoordinator.TLS.KeyFile},
		{"globalCoordinator.tls.caFile", raw.GlobalCoordinator.TLS.CAFile},
		{"globalCoordinator.tls.serverName", raw.GlobalCoordinator.TLS.ServerName},
	} {
		if err := required(field.name, field.value); err != nil {
			return Config{}, configError(path, err)
		}
	}
	coordinatorTimeout, err := positiveDuration(
		"globalCoordinator.requestTimeout",
		raw.GlobalCoordinator.RequestTimeout,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}

	meshBaseURL, err := httpOrigin(
		"meshAPIServer.baseURL", raw.MeshAPIServer.BaseURL,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	if err := required(
		"meshAPIServer.credentialFile", raw.MeshAPIServer.CredentialFile,
	); err != nil {
		return Config{}, configError(path, err)
	}
	meshTimeout, err := positiveDuration(
		"meshAPIServer.requestTimeout", raw.MeshAPIServer.RequestTimeout,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	eventBatchTimeout, err := positiveDuration(
		"meshAPIServer.eventBatchTimeout", raw.MeshAPIServer.EventBatchTimeout,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	eventPeerTimeout, err := positiveDuration(
		"meshAPIServer.eventPeerTimeout", raw.MeshAPIServer.EventPeerTimeout,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	// The peer call nests inside the relay call, which nests inside the
	// deliverer's lease; otherwise a slow batch outlives its lease and is
	// delivered twice.
	if eventPeerTimeout >= eventBatchTimeout ||
		eventBatchTimeout >= FederationEventLease {
		return Config{}, configError(path, fmt.Errorf(
			"meshAPIServer.eventPeerTimeout must be shorter than "+
				"eventBatchTimeout, which must be shorter than the %s "+
				"federation event lease", FederationEventLease))
	}
	if _, err := net.ResolveTCPAddr("tcp", raw.MeshAPIServer.PeerAddress); err != nil {
		return Config{}, configError(path, fmt.Errorf(
			"meshAPIServer.peerAddress must be a TCP listen address: %w", err,
		))
	}
	for _, field := range []struct {
		name  string
		value string
	}{
		{"meshAPIServer.peerTLS.certificateFile", raw.MeshAPIServer.PeerTLS.CertificateFile},
		{"meshAPIServer.peerTLS.keyFile", raw.MeshAPIServer.PeerTLS.KeyFile},
		{"meshAPIServer.peerTLS.clientCAFile", raw.MeshAPIServer.PeerTLS.ClientCAFile},
	} {
		if err := required(field.name, field.value); err != nil {
			return Config{}, configError(path, err)
		}
	}

	adminSessionTTL, err := positiveDuration(
		"adminAPIServer.sessionTTL",
		raw.AdminAPIServer.SessionTTL,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	admission := countrytable.Admission{Enabled: true}
	if raw.HubAPIServer.Signup != nil {
		admission = *raw.HubAPIServer.Signup
	}
	hubSessionTTL, err := positiveDuration(
		"hubAPIServer.sessionTTL", raw.HubAPIServer.SessionTTL,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	rememberedSessionTTL, err := positiveDuration(
		"hubAPIServer.rememberedSessionTTL",
		raw.HubAPIServer.RememberedSessionTTL,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	if rememberedSessionTTL <= hubSessionTTL {
		err := fmt.Errorf(
			"hubAPIServer.rememberedSessionTTL must exceed sessionTTL",
		)
		return Config{}, configError(path, err)
	}
	hubBaseURL, err := httpOrigin(
		"hubAPIServer.publicBaseURL", raw.HubAPIServer.PublicBaseURL,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	offeredPlans, err := parseOfferedPlans(raw.HubAPIServer.OfferedPlans)
	if err != nil {
		return Config{}, configError(path, err)
	}
	searchCache, err := parseOpeningSearchCache(raw.HubAPIServer.OpeningSearchCache)
	if err != nil {
		return Config{}, configError(path, err)
	}
	orgsAPIServer, err := parseOrgsAPIServer(*raw.OrgsAPIServer)
	if err != nil {
		return Config{}, configError(path, err)
	}
	orgDomainVerification, err := parseOrgDomainVerification(
		*raw.OrgDomainVerification,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	orgBilling, err := parseOrgBilling(*raw.OrgBilling)
	if err != nil {
		return Config{}, configError(path, err)
	}
	var aiConfig *AI
	if raw.AI != nil {
		parsed, err := parseAI(*raw.AI)
		if err != nil {
			return Config{}, configError(path, err)
		}
		aiConfig = &parsed
	}
	privateObjectURL, err := httpOrigin(
		"objectStorage.privateBaseURL", raw.ObjectStorage.PrivateBaseURL,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	mediaURL, err := httpOrigin(
		"objectStorage.mediaBaseURL", raw.ObjectStorage.MediaBaseURL,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	if (environment == EnvironmentProduction || environment == EnvironmentStaging) &&
		!strings.HasPrefix(mediaURL, "https://") {
		return Config{}, configError(path, fmt.Errorf(
			"objectStorage.mediaBaseURL must use HTTPS outside development and CI",
		))
	}
	if err := required("objectStorage.accessKeyFile", raw.ObjectStorage.AccessKeyFile); err != nil {
		return Config{}, configError(path, err)
	}
	if err := required("objectStorage.secretKeyFile", raw.ObjectStorage.SecretKeyFile); err != nil {
		return Config{}, configError(path, err)
	}
	retryBackoffLimit, err := positiveDuration(
		"workers.retryBackoffLimit",
		raw.Workers.RetryBackoffLimit,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	pruneTimer, err := positiveDuration(
		"workers.pruneAdminSessionsTimer",
		raw.Workers.PruneAdminSessionsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	pruneEphemeralTimer, err := positiveDuration(
		"workers.pruneEphemeralDataTimer",
		raw.Workers.PruneEphemeralDataTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	deliverHubEmailTimer, err := positiveDuration(
		"workers.deliverHubEmailTimer", raw.Workers.DeliverHubEmailTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	hubEmailLeaseTTL, err := positiveDuration(
		"workers.hubEmailLeaseTTL", raw.Workers.HubEmailLeaseTTL,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	if raw.Workers.HubEmailMaxAttempts < 1 ||
		raw.Workers.HubEmailMaxAttempts > 20 {
		err := fmt.Errorf("workers.hubEmailMaxAttempts must be between 1 and 20")
		return Config{}, configError(path, err)
	}
	advanceHubSubscriptionsTimer, err := positiveDuration(
		"workers.advanceHubSubscriptionsTimer",
		raw.Workers.AdvanceHubSubscriptionsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	expireOrgOpeningsTimer, err := positiveDuration(
		"workers.expireOrgOpeningsTimer", raw.Workers.ExpireOrgOpeningsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	expireOrgEngagementsTimer, err := positiveDuration(
		"workers.expireOrgEngagementsTimer", raw.Workers.ExpireOrgEngagementsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	expireApplicationOffersTimer, err := positiveDuration(
		"workers.expireApplicationOffersTimer",
		raw.Workers.ExpireApplicationOffersTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	retainApplicationsTimer, err := positiveDuration(
		"workers.retainApplicationsTimer", raw.Workers.RetainApplicationsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	withdrawSuspendedTimer, err := positiveDuration(
		"workers.withdrawSuspendedApplicationsTimer",
		raw.Workers.WithdrawSuspendedApplicationsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	retainOrgContactsTimer, err := positiveDuration(
		"workers.retainOrgContactsTimer", raw.Workers.RetainOrgContactsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	expireChatRequestsTimer, err := positiveDuration(
		"workers.expireChatRequestsTimer", raw.Workers.ExpireChatRequestsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	countryShardsRefreshTimer, err := positiveDuration(
		"countryShards.refreshTimer", raw.CountryShards.RefreshTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	refreshHubApplicationsTimer, err := positiveDuration(
		"workers.refreshHubApplicationsTimer",
		raw.Workers.RefreshHubApplicationsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	reapHubPendingRepliesTimer, err := positiveDuration(
		"workers.reapHubPendingRepliesTimer",
		raw.Workers.ReapHubPendingRepliesTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	reapHubPendingFollowsTimer, err := positiveDuration(
		"workers.reapHubPendingFollowsTimer",
		raw.Workers.ReapHubPendingFollowsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	cleanRemovedHubPostsTimer, err := positiveDuration(
		"workers.cleanRemovedHubPostsTimer",
		raw.Workers.CleanRemovedHubPostsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	purgeHubPostsTimer, err := positiveDuration(
		"workers.purgeHubPostsTimer", raw.Workers.PurgeHubPostsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	fanOutHubPostsTimer, err := positiveDuration(
		"workers.fanOutHubPostsTimer", raw.Workers.FanOutHubPostsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	applyHubCountsTimer, err := positiveDuration(
		"workers.applyHubCountsTimer", raw.Workers.ApplyHubCountsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	trimHubTimelinesTimer, err := positiveDuration(
		"workers.trimHubTimelinesTimer", raw.Workers.TrimHubTimelinesTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	reapHubRelationshipsTimer, err := positiveDuration(
		"workers.reapHubRelationshipsTimer", raw.Workers.ReapHubRelationshipsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	reconcileHubSignupTimer, err := positiveDuration(
		"workers.reconcileHubSignupTimer",
		raw.Workers.ReconcileHubSignupTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	reconcileHubEmailChangeTimer, err := positiveDuration(
		"workers.reconcileHubEmailChangeTimer",
		raw.Workers.ReconcileHubEmailChangeTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	driveFederationCommandsTimer, err := positiveDuration(
		"workers.driveFederationCommandsTimer",
		raw.Workers.DriveFederationCommandsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	deliverFederationEventsTimer, err := positiveDuration(
		"workers.deliverFederationEventsTimer",
		raw.Workers.DeliverFederationEventsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	if raw.Workers.DeliverFederationEventsConcurrency < 1 ||
		raw.Workers.DeliverFederationEventsConcurrency > 16 {
		err := fmt.Errorf(
			"workers.deliverFederationEventsConcurrency must be between 1 and 16",
		)
		return Config{}, configError(path, err)
	}
	ensurePartitionsTimer, err := positiveDuration(
		"workers.ensurePartitionsTimer", raw.Workers.EnsurePartitionsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	dropExpiredPartitionsTimer, err := positiveDuration(
		"workers.dropExpiredPartitionsTimer",
		raw.Workers.DropExpiredPartitionsTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	pruneFederationHistoryTimer, err := positiveDuration(
		"workers.pruneFederationHistoryTimer",
		raw.Workers.PruneFederationHistoryTimer,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	federationEventMaxAge, err := positiveDuration(
		"workers.federationEventMaxAge", raw.Workers.FederationEventMaxAge,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	if raw.Retention == nil {
		return Config{}, configError(path, fmt.Errorf("missing retention"))
	}
	auditRetention, err := positiveDuration(
		"retention.auditEvents", raw.Retention.AuditEvents,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	federationRetention, err := positiveDuration(
		"retention.federationHistory", raw.Retention.FederationHistory,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	// The floor keeps a typo such as 8760m from dropping a year of history;
	// the database function vetchium.drop_expired_partitions repeats it.
	for name, value := range map[string]time.Duration{
		"retention.auditEvents":       auditRetention,
		"retention.federationHistory": federationRetention,
	} {
		if value < MinimumRetention {
			return Config{}, configError(path, fmt.Errorf(
				"%s must be at least %s", name, MinimumRetention))
		}
	}
	// A receiver prunes its receipt and watermark of an event after its own
	// retention, and a late redelivery would then apply twice or out of order;
	// the sender stops retrying well before that. Other tenants' retention
	// cannot be checked here, so the rule is on this tenant's two values.
	if federationEventMaxAge > federationRetention/2 {
		return Config{}, configError(path, fmt.Errorf(
			"workers.federationEventMaxAge must not exceed half of "+
				"retention.federationHistory"))
	}
	moderationRetention, err := positiveDuration(
		"retention.moderationRecords", raw.Retention.ModerationRecords,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	orgWorkers, err := parseOrgWorkers(raw.Workers)
	if err != nil {
		return Config{}, configError(path, err)
	}
	smtp, err := parseSMTP(*raw.SMTP)
	if err != nil {
		return Config{}, configError(path, err)
	}
	if raw.Marketplace == nil {
		return Config{}, configError(path, fmt.Errorf("missing marketplace"))
	}
	deletedPartyConversationRetention, err := positiveDuration(
		"marketplace.deletedPartyConversationRetention",
		raw.Marketplace.DeletedPartyConversationRetention,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}
	conversationWindow, err := positiveDuration(
		"marketplace.conversationWindow", raw.Marketplace.ConversationWindow,
	)
	if err != nil {
		return Config{}, configError(path, err)
	}

	return Config{
		CountryTableFile: raw.CountryTableFile,
		CountryShards: CountryShards{
			RefreshTimer: countryShardsRefreshTimer,
		},
		TenantID: raw.TenantID,
		Env:      environment,
		Database: Database{
			Host:           raw.Database.Host,
			Port:           uint16(raw.Database.Port),
			User:           raw.Database.User,
			Name:           raw.Database.Name,
			PasswordFile:   raw.Database.PasswordFile,
			SSLMode:        raw.Database.SSLMode,
			MaxConnections: MaxConnections(raw.Database.MaxConnections),
		},
		AdminAPIServer: AdminAPIServer{
			SessionTTL: adminSessionTTL,
		},
		MeshAPIServer: MeshAPIServer{
			BaseURL:           meshBaseURL,
			CredentialFile:    raw.MeshAPIServer.CredentialFile,
			RequestTimeout:    meshTimeout,
			EventBatchTimeout: eventBatchTimeout,
			EventPeerTimeout:  eventPeerTimeout,
			PeerAddress:       raw.MeshAPIServer.PeerAddress,
			PeerTLS: MeshServerTLS{
				CertificateFile: raw.MeshAPIServer.PeerTLS.CertificateFile,
				KeyFile:         raw.MeshAPIServer.PeerTLS.KeyFile,
				ClientCAFile:    raw.MeshAPIServer.PeerTLS.ClientCAFile,
			},
		},
		GlobalCoordinator: GlobalCoordinator{
			BaseURL:        strings.TrimRight(coordinatorURL.String(), "/"),
			RequestTimeout: coordinatorTimeout,
			TLS: MeshClientTLS{
				CertificateFile: raw.GlobalCoordinator.TLS.CertificateFile,
				KeyFile:         raw.GlobalCoordinator.TLS.KeyFile,
				CAFile:          raw.GlobalCoordinator.TLS.CAFile,
				ServerName:      raw.GlobalCoordinator.TLS.ServerName,
			},
		},
		Workers: Workers{
			RetryBackoffLimit:                  retryBackoffLimit,
			PruneAdminSessionsTimer:            pruneTimer,
			PruneEphemeralDataTimer:            pruneEphemeralTimer,
			DeliverHubEmailTimer:               deliverHubEmailTimer,
			HubEmailLeaseTTL:                   hubEmailLeaseTTL,
			HubEmailMaxAttempts:                raw.Workers.HubEmailMaxAttempts,
			AdvanceHubSubscriptionsTimer:       advanceHubSubscriptionsTimer,
			ExpireOrgOpeningsTimer:             expireOrgOpeningsTimer,
			ExpireOrgEngagementsTimer:          expireOrgEngagementsTimer,
			ExpireApplicationOffersTimer:       expireApplicationOffersTimer,
			RetainApplicationsTimer:            retainApplicationsTimer,
			WithdrawSuspendedApplicationsTimer: withdrawSuspendedTimer,
			RetainOrgContactsTimer:             retainOrgContactsTimer,
			ExpireChatRequestsTimer:            expireChatRequestsTimer,
			RefreshHubApplicationsTimer:        refreshHubApplicationsTimer,
			ReapHubPendingRepliesTimer:         reapHubPendingRepliesTimer,
			ReapHubPendingFollowsTimer:         reapHubPendingFollowsTimer,
			CleanRemovedHubPostsTimer:          cleanRemovedHubPostsTimer,
			PurgeHubPostsTimer:                 purgeHubPostsTimer,
			FanOutHubPostsTimer:                fanOutHubPostsTimer,
			ApplyHubCountsTimer:                applyHubCountsTimer,
			TrimHubTimelinesTimer:              trimHubTimelinesTimer,
			ReapHubRelationshipsTimer:          reapHubRelationshipsTimer,
			ReconcileHubSignupTimer:            reconcileHubSignupTimer,
			ReconcileHubEmailChangeTimer:       reconcileHubEmailChangeTimer,
			DriveFederationCommandsTimer:       driveFederationCommandsTimer,
			DeliverFederationEventsTimer:       deliverFederationEventsTimer,
			DeliverFederationEventsConcurrency: raw.Workers.DeliverFederationEventsConcurrency,
			EnsurePartitionsTimer:              ensurePartitionsTimer,
			DropExpiredPartitionsTimer:         dropExpiredPartitionsTimer,
			PruneFederationHistoryTimer:        pruneFederationHistoryTimer,
			FederationEventMaxAge:              federationEventMaxAge,
			DeliverOrgEmailTimer:               orgWorkers.DeliverOrgEmailTimer,
			OrgEmailLeaseTTL:                   orgWorkers.OrgEmailLeaseTTL,
			OrgEmailMaxAttempts:                orgWorkers.OrgEmailMaxAttempts,
			ReconcileOrgSignupTimer:            orgWorkers.ReconcileOrgSignupTimer,
			VerifyOrgDomainsTimer:              orgWorkers.VerifyOrgDomainsTimer,
		},
		HubAPIServer: HubAPIServer{
			Signup:               admission,
			SessionTTL:           hubSessionTTL,
			RememberedSessionTTL: rememberedSessionTTL,
			PublicBaseURL:        hubBaseURL,
			OfferedPlans:         offeredPlans,
			OpeningSearchCache:   searchCache,
		},
		ObjectStorage: ObjectStorage{
			PrivateBaseURL: privateObjectURL,
			MediaBaseURL:   mediaURL,
			AccessKeyFile:  raw.ObjectStorage.AccessKeyFile,
			SecretKeyFile:  raw.ObjectStorage.SecretKeyFile,
		},
		SMTP:                  smtp,
		OrgsAPIServer:         orgsAPIServer,
		OrgDomainVerification: orgDomainVerification,
		OrgBilling:            orgBilling,
		Marketplace: Marketplace{
			DeletedPartyConversationRetention: deletedPartyConversationRetention,
			ConversationWindow:                conversationWindow,
		},
		Retention: Retention{
			AuditEvents:       auditRetention,
			FederationHistory: federationRetention,
			ModerationRecords: moderationRetention,
		},
		AI:        aiConfig,
		MCPServer: Server{},
	}, nil
}

func (s ObjectStorage) Credentials() (string, string, error) {
	accessKey, err := readTrimmedSecret("object-storage access key", s.AccessKeyFile)
	if err != nil {
		return "", "", err
	}
	secretKey, err := readTrimmedSecret("object-storage secret key", s.SecretKeyFile)
	if err != nil {
		return "", "", err
	}
	if len(accessKey) < 16 || len(secretKey) < 32 {
		return "", "", fmt.Errorf("object-storage credentials are too short")
	}
	return accessKey, secretKey, nil
}

func (m MeshAPIServer) Credential() (string, error) {
	return readCredential("mesh", m.CredentialFile)
}

func readCredential(kind, path string) (string, error) {
	value, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s credential file %q: %w", kind, path, err)
	}
	credential := strings.TrimRight(string(value), "\r\n")
	if len(credential) < 32 {
		return "", fmt.Errorf(
			"%s credential file %q must contain at least 32 bytes", kind, path,
		)
	}
	return credential, nil
}

func (d Database) URL() (string, error) {
	password, err := d.Password()
	if err != nil {
		return "", err
	}

	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(d.User, password),
		Host:   net.JoinHostPort(d.Host, strconv.Itoa(int(d.Port))),
		Path:   "/" + d.Name,
	}
	query := u.Query()
	query.Set("sslmode", d.SSLMode)
	u.RawQuery = query.Encode()
	return u.String(), nil
}

func (d Database) Password() (string, error) {
	value, err := os.ReadFile(d.PasswordFile)
	if err != nil {
		return "", fmt.Errorf(
			"read database password file %q: %w",
			d.PasswordFile, err,
		)
	}
	return strings.TrimRight(string(value), "\r\n"), nil
}

func AdminCredentialSecret() (string, error) {
	path := os.Getenv("ADMIN_CREDENTIAL_KEY_FILE")
	if path == "" {
		path = defaultAdminCredentialKeyPath
	}
	return credentialSecret("admin", path)
}

func HubCredentialSecret() (string, error) {
	path := os.Getenv("HUB_CREDENTIAL_KEY_FILE")
	if path == "" {
		path = defaultHubCredentialKeyPath
	}
	return credentialSecret("hub", path)
}

func OrgsCredentialSecret() (string, error) {
	path := os.Getenv("ORGS_CREDENTIAL_KEY_FILE")
	if path == "" {
		path = defaultOrgsCredentialKeyPath
	}
	return credentialSecret("orgs", path)
}

// IdentityDigestSecret is, unlike the per-portal credential secrets above,
// identical in every tenant: it derives the shared identitydigest.Key so
// every tenant computes the same digest for the same address. Only hub-api
// and workers read it.
func IdentityDigestSecret() (string, error) {
	path := os.Getenv("IDENTITY_DIGEST_KEY_FILE")
	if path == "" {
		path = defaultIdentityDigestKeyPath
	}
	return credentialSecret("identity digest", path)
}

func credentialSecret(kind, path string) (string, error) {
	value, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf(
			"read %s credential key file %q: %w", kind, path, err,
		)
	}
	secret := strings.TrimRight(string(value), "\r\n")
	if secret == "" {
		return "", fmt.Errorf("%s credential key file %q is empty", kind, path)
	}
	return secret, nil
}

func (s SMTP) Credentials() (string, string, error) {
	if s.UsernameFile == "" {
		return "", "", nil
	}
	username, err := readTrimmedSecret("SMTP username", s.UsernameFile)
	if err != nil {
		return "", "", err
	}
	password, err := readTrimmedSecret("SMTP password", s.PasswordFile)
	if err != nil {
		return "", "", err
	}
	return username, password, nil
}

func readTrimmedSecret(kind, path string) (string, error) {
	value, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s file %q: %w", kind, path, err)
	}
	secret := strings.TrimRight(string(value), "\r\n")
	if secret == "" {
		return "", fmt.Errorf("%s file %q is empty", kind, path)
	}
	return secret, nil
}

func parseSMTP(raw fileSMTP) (SMTP, error) {
	if err := required("smtp.host", raw.Host); err != nil {
		return SMTP{}, err
	}
	if raw.Port < 1 || raw.Port > 65535 {
		return SMTP{}, fmt.Errorf("smtp.port must be between 1 and 65535")
	}
	if err := required("smtp.fromAddress", raw.FromAddress); err != nil {
		return SMTP{}, err
	}
	address, err := mail.ParseAddress(raw.FromAddress)
	if err != nil || address.Address != raw.FromAddress {
		return SMTP{}, fmt.Errorf("smtp.fromAddress must be a bare email address")
	}
	if err := required("smtp.fromName", raw.FromName); err != nil {
		return SMTP{}, err
	}
	if strings.ContainsAny(raw.FromName, "\r\n") {
		return SMTP{}, fmt.Errorf("smtp.fromName must not contain line breaks")
	}
	if (raw.UsernameFile == "") != (raw.PasswordFile == "") {
		return SMTP{}, fmt.Errorf(
			"smtp.usernameFile and smtp.passwordFile must both be set or empty",
		)
	}
	startTLS := StartTLSMode(raw.StartTLS)
	switch startTLS {
	case StartTLSDisabled, StartTLSOpportunistic, StartTLSRequired:
	default:
		return SMTP{}, fmt.Errorf(
			"smtp.startTLS must be disabled, opportunistic, or required",
		)
	}
	if raw.UsernameFile != "" && startTLS != StartTLSRequired {
		return SMTP{}, fmt.Errorf(
			"smtp.startTLS must be required when credentials are configured",
		)
	}
	timeout, err := positiveDuration(
		"smtp.connectionTimeout", raw.ConnectionTimeout,
	)
	if err != nil {
		return SMTP{}, err
	}
	return SMTP{
		Host: raw.Host, Port: uint16(raw.Port),
		FromAddress: raw.FromAddress, FromName: raw.FromName,
		UsernameFile: raw.UsernameFile, PasswordFile: raw.PasswordFile,
		StartTLS: startTLS, ConnectionTimeout: timeout,
	}, nil
}

func parseOrgsAPIServer(raw fileOrgsAPIServer) (OrgsAPIServer, error) {
	admission := countrytable.Admission{Enabled: true}
	if raw.Signup != nil {
		admission = *raw.Signup
	}
	sessionTTL, err := positiveDuration(
		"orgsAPIServer.sessionTTL", raw.SessionTTL,
	)
	if err != nil {
		return OrgsAPIServer{}, err
	}
	signupTTL, err := positiveDuration(
		"orgsAPIServer.signupTTL", raw.SignupTTL,
	)
	if err != nil {
		return OrgsAPIServer{}, err
	}
	invitationTTL, err := positiveDuration(
		"orgsAPIServer.invitationTTL", raw.InvitationTTL,
	)
	if err != nil {
		return OrgsAPIServer{}, err
	}
	publicBaseURL, err := httpOrigin(
		"orgsAPIServer.publicBaseURL", raw.PublicBaseURL,
	)
	if err != nil {
		return OrgsAPIServer{}, err
	}
	server := OrgsAPIServer{
		Signup:                 admission,
		AllowSpecialUseDomains: raw.AllowSpecialUseDomains,
		SessionTTL:             sessionTTL,
		SignupTTL:              signupTTL,
		InvitationTTL:          invitationTTL,
		PublicBaseURL:          publicBaseURL,
	}
	return server, nil
}

func parseOrgBilling(raw fileOrgBilling) (OrgBilling, error) {
	plans, err := parseOrgOfferedPlans(raw.OfferedPlans)
	return OrgBilling{OfferedPlans: plans}, err
}

func parseOrgDomainVerification(
	raw fileOrgDomainVerification,
) (OrgDomainVerification, error) {
	const prefix = "orgDomainVerification."
	result := OrgDomainVerification{
		ResolverAddress:      raw.ResolverAddress,
		TrustReservedDomains: raw.TrustReservedDomains,
		FailureThreshold:     raw.FailureThreshold,
	}
	if err := validateResolverAddress(
		prefix+"resolverAddress", raw.ResolverAddress,
	); err != nil {
		return OrgDomainVerification{}, err
	}
	for _, field := range []struct {
		name   string
		value  string
		target *time.Duration
	}{
		{"lookupTimeout", raw.LookupTimeout, &result.LookupTimeout},
		{"checkInterval", raw.CheckInterval, &result.CheckInterval},
		{"failingGracePeriod", raw.FailingGracePeriod, &result.FailingGracePeriod},
		{"inconclusiveRetry", raw.InconclusiveRetry, &result.InconclusiveRetry},
		{"inconclusiveLimit", raw.InconclusiveLimit, &result.InconclusiveLimit},
	} {
		duration, err := positiveDuration(prefix+field.name, field.value)
		if err != nil {
			return OrgDomainVerification{}, err
		}
		*field.target = duration
	}
	if raw.FailureThreshold < 1 || raw.FailureThreshold > 10 {
		return OrgDomainVerification{}, fmt.Errorf(
			"%sfailureThreshold must be between 1 and 10", prefix,
		)
	}
	// Retries of an inconclusive lookup happen within one check cycle, so a
	// retry delay as long as the cycle would never run before the next
	// scheduled check.
	if result.InconclusiveRetry >= result.CheckInterval {
		return OrgDomainVerification{}, fmt.Errorf(
			"%sinconclusiveRetry must be shorter than checkInterval", prefix,
		)
	}
	return result, nil
}

// validateResolverAddress does not resolve the host: a Compose service name
// such as dns-dev resolves only inside the container network.
func validateResolverAddress(name, value string) error {
	host, port, err := net.SplitHostPort(value)
	if err != nil || host == "" {
		return fmt.Errorf("%s must be a host:port address", name)
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return fmt.Errorf("%s must have a port between 1 and 65535", name)
	}
	return nil
}

type orgWorkers struct {
	DeliverOrgEmailTimer    time.Duration
	OrgEmailLeaseTTL        time.Duration
	OrgEmailMaxAttempts     int
	ReconcileOrgSignupTimer time.Duration
	VerifyOrgDomainsTimer   time.Duration
}

func parseOrgWorkers(raw fileWorkers) (orgWorkers, error) {
	result := orgWorkers{OrgEmailMaxAttempts: raw.OrgEmailMaxAttempts}
	for _, field := range []struct {
		name   string
		value  string
		target *time.Duration
	}{
		{"deliverOrgEmailTimer", raw.DeliverOrgEmailTimer, &result.DeliverOrgEmailTimer},
		{"orgEmailLeaseTTL", raw.OrgEmailLeaseTTL, &result.OrgEmailLeaseTTL},
		{"reconcileOrgSignupTimer", raw.ReconcileOrgSignupTimer, &result.ReconcileOrgSignupTimer},
		{"verifyOrgDomainsTimer", raw.VerifyOrgDomainsTimer, &result.VerifyOrgDomainsTimer},
	} {
		duration, err := positiveDuration("workers."+field.name, field.value)
		if err != nil {
			return orgWorkers{}, err
		}
		*field.target = duration
	}
	if raw.OrgEmailMaxAttempts < 1 || raw.OrgEmailMaxAttempts > 20 {
		return orgWorkers{}, fmt.Errorf(
			"workers.orgEmailMaxAttempts must be between 1 and 20",
		)
	}
	return result, nil
}

// parseOfferedPlans has no silent default: that would let the backend and
// hub-ui portal disagree on offered plans without anyone editing either file.
func parseOfferedPlans(values []string) ([]subscriptionspec.Plan, error) {
	if len(values) == 0 {
		return nil, fmt.Errorf("hubAPIServer.offeredPlans must not be empty")
	}
	plans := make([]subscriptionspec.Plan, 0, len(values))
	seen := make(map[subscriptionspec.Plan]bool, len(values))
	for _, value := range values {
		plan := subscriptionspec.Plan(value)
		if !subscriptionspec.IsPlan(subscriptionspec.PlanOID(plan)) {
			return nil, fmt.Errorf(
				"hubAPIServer.offeredPlans: unknown plan %q", value,
			)
		}
		if seen[plan] {
			return nil, fmt.Errorf(
				"hubAPIServer.offeredPlans: duplicate plan %q", value,
			)
		}
		seen[plan] = true
		plans = append(plans, plan)
	}
	if !slices.Contains(plans, subscriptionspec.DefaultPlan) {
		return nil, fmt.Errorf(
			"hubAPIServer.offeredPlans must include %q",
			subscriptionspec.DefaultPlan,
		)
	}
	return plans, nil
}

// parseOrgOfferedPlans has no silent default, for the same reason as
// parseOfferedPlans.
func parseOrgOfferedPlans(
	values []string,
) ([]orgsubscriptionspec.Plan, error) {
	if len(values) == 0 {
		return nil, fmt.Errorf("orgBilling.offeredPlans must not be empty")
	}
	plans := make([]orgsubscriptionspec.Plan, 0, len(values))
	seen := make(map[orgsubscriptionspec.Plan]bool, len(values))
	for _, value := range values {
		plan := orgsubscriptionspec.Plan(value)
		if !orgsubscriptionspec.IsPlan(orgsubscriptionspec.PlanOID(plan)) {
			return nil, fmt.Errorf(
				"orgBilling.offeredPlans: unknown plan %q", value,
			)
		}
		if seen[plan] {
			return nil, fmt.Errorf(
				"orgBilling.offeredPlans: duplicate plan %q", value,
			)
		}
		seen[plan] = true
		plans = append(plans, plan)
	}
	if !slices.Contains(plans, orgsubscriptionspec.DefaultPlan) {
		return nil, fmt.Errorf(
			"orgBilling.offeredPlans must include %q",
			orgsubscriptionspec.DefaultPlan,
		)
	}
	return plans, nil
}

func httpOrigin(name, value string) (string, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" ||
		(parsed.Path != "" && parsed.Path != "/") {
		return "", fmt.Errorf("%s must be an HTTP(S) origin", name)
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func required(name, value string) error {
	if value == "" {
		return fmt.Errorf("missing %s", name)
	}
	return nil
}

func positiveDuration(name, value string) (time.Duration, error) {
	if err := required(name, value); err != nil {
		return 0, err
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", name, err)
	}
	if duration <= 0 {
		return 0, fmt.Errorf("%s must be positive", name)
	}
	return duration, nil
}

func configError(path string, err error) error {
	return fmt.Errorf("application config %q: %w", path, err)
}
