package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	hubsubscriptions "github.com/vetchium/src/typespec/hub/subscriptions"
	orgsubscriptions "github.com/vetchium/src/typespec/orgs/subscriptions"

	"backend/internal/identitydigest"
)

const (
	defaultHubUsers = 1000
	defaultOrgs     = 20
	defaultOrgUsers = 5
	maxCount        = 1_000_000
)

// regionTable lists the profiling tenants and the countries of their users,
// two each, so that the seeded accounts of every tenant use two country shard
// numbers. Each country must be one that Hub signup offers the tenant.
var regionTable = []struct {
	id        string
	countries []string
}{
	{"sgp", []string{"SG", "MY"}},
	{"deu", []string{"DE", "AT"}},
}

type regionConfig struct {
	id        string
	countries []string
	dsn       string
	baseURL   string
	// hubPlan and orgPlan are the highest plans the tenant offers
	// (PRF-SEED-006).
	hubPlan hubsubscriptions.Plan
	orgPlan orgsubscriptions.Plan
}

type config struct {
	globalDSN    string
	regions      []regionConfig
	accountsFile string
	hubUsers     int
	orgs         int
	orgUsers     int
	password     string
	sessionKey   []byte
	digestKey    identitydigest.Key
}

type tenantPlans struct {
	HubAPIServer struct {
		OfferedPlans []string `json:"offeredPlans"`
	} `json:"hubAPIServer"`
	OrgBilling struct {
		OfferedPlans []string `json:"offeredPlans"`
	} `json:"orgBilling"`
}

// loadConfig reads the environment through getenv and the files it names. An
// error names the variable at fault.
func loadConfig(getenv func(string) string) (config, error) {
	var cfg config
	var err error
	if cfg.globalDSN, err = requiredEnv(getenv, "PROFILING_GLOBAL_DSN"); err != nil {
		return cfg, err
	}
	secretsDir, err := requiredEnv(getenv, "PROFILING_SECRETS_DIR")
	if err != nil {
		return cfg, err
	}
	configDir, err := requiredEnv(getenv, "PROFILING_CONFIG_DIR")
	if err != nil {
		return cfg, err
	}
	if cfg.accountsFile, err = requiredEnv(getenv, "PROFILING_ACCOUNTS_FILE"); err != nil {
		return cfg, err
	}
	if cfg.hubUsers, err = countEnv(getenv, "HUB_USERS", defaultHubUsers); err != nil {
		return cfg, err
	}
	if cfg.orgs, err = countEnv(getenv, "ORGS", defaultOrgs); err != nil {
		return cfg, err
	}
	if cfg.orgUsers, err = countEnv(getenv, "ORG_USERS", defaultOrgUsers); err != nil {
		return cfg, err
	}
	digestSecret, err := secretFile(secretsDir, "identity_digest_key")
	if err != nil {
		return cfg, fmt.Errorf("PROFILING_SECRETS_DIR: %w", err)
	}
	cfg.digestKey = identitydigest.NewKey(digestSecret)
	if cfg.password, err = secretFile(secretsDir, "profiling_user_password"); err != nil {
		return cfg, fmt.Errorf("PROFILING_SECRETS_DIR: %w", err)
	}
	sessionSecret, err := secretFile(secretsDir, "profiling_session_key")
	if err != nil {
		return cfg, fmt.Errorf("PROFILING_SECRETS_DIR: %w", err)
	}
	cfg.sessionKey = []byte(sessionSecret)
	for _, entry := range regionTable {
		upper := strings.ToUpper(entry.id)
		region := regionConfig{id: entry.id, countries: entry.countries}
		if region.dsn, err = requiredEnv(getenv, "PROFILING_"+upper+"_DSN"); err != nil {
			return cfg, err
		}
		if region.baseURL, err = requiredEnv(getenv, "PROFILING_"+upper+"_BASE_URL"); err != nil {
			return cfg, err
		}
		plans, err := readTenantPlans(configDir, entry.id)
		if err != nil {
			return cfg, fmt.Errorf("PROFILING_CONFIG_DIR: %w", err)
		}
		if region.hubPlan, err = highestHubPlan(plans.HubAPIServer.OfferedPlans); err != nil {
			return cfg, fmt.Errorf("PROFILING_CONFIG_DIR: %s: %w", entry.id, err)
		}
		if region.orgPlan, err = highestOrgPlan(
			plans.OrgBilling.OfferedPlans, cfg.orgUsers,
		); err != nil {
			return cfg, fmt.Errorf("ORG_USERS: %s: %w", entry.id, err)
		}
		cfg.regions = append(cfg.regions, region)
	}
	return cfg, nil
}

func requiredEnv(getenv func(string) string, name string) (string, error) {
	value := getenv(name)
	if value == "" {
		return "", fmt.Errorf("%s is not set", name)
	}
	return value, nil
}

func countEnv(
	getenv func(string) string, name string, fallback int,
) (int, error) {
	text := getenv(name)
	if text == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(text)
	if err != nil || value < 1 || value > maxCount {
		return 0, fmt.Errorf(
			"%s must be a whole number from 1 to %d, got %q", name, maxCount, text,
		)
	}
	return value, nil
}

func secretFile(dir, name string) (string, error) {
	value, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return "", fmt.Errorf("read secret %s: %w", name, err)
	}
	secret := strings.TrimRight(string(value), "\r\n")
	if secret == "" {
		return "", fmt.Errorf("secret %s is empty", name)
	}
	return secret, nil
}

func readTenantPlans(configDir, tenant string) (tenantPlans, error) {
	var plans tenantPlans
	path := filepath.Join(configDir, tenant, "config.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return plans, fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(data, &plans); err != nil {
		return plans, fmt.Errorf("parse %s: %w", path, err)
	}
	return plans, nil
}

func highestHubPlan(offered []string) (hubsubscriptions.Plan, error) {
	var best hubsubscriptions.Plan
	for _, name := range offered {
		plan := hubsubscriptions.Plan(name)
		if hubsubscriptions.Rank(plan) > hubsubscriptions.Rank(best) {
			best = plan
		}
	}
	if best == "" {
		return "", errors.New("the tenant offers no known Hub plan")
	}
	return best, nil
}

// highestOrgPlan picks the highest offered plan with a seat for each user.
func highestOrgPlan(
	offered []string, orgUsers int,
) (orgsubscriptions.Plan, error) {
	var best orgsubscriptions.Plan
	for _, name := range offered {
		plan := orgsubscriptions.Plan(name)
		if orgsubscriptions.MaxUsers(plan) < orgUsers {
			continue
		}
		if orgsubscriptions.Rank(plan) > orgsubscriptions.Rank(best) {
			best = plan
		}
	}
	if best == "" {
		return "", fmt.Errorf(
			"no offered Org plan has %d seats", orgUsers,
		)
	}
	return best, nil
}
