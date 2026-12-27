package main

import (
	"encoding/json"
	"fmt"
	"os"
)

// accountsFile is the document the k6 scenarios read (PRF-SEED-007).
type accountsFile struct {
	// Password is what every seeded user signs in with.
	Password string                     `json:"password"`
	Regions  map[string]*regionAccounts `json:"regions"`
}

type regionAccounts struct {
	BaseURL  string       `json:"baseURL"`
	HubUsers []hubAccount `json:"hubUsers"`
	Orgs     []orgAccount `json:"orgs"`
}

type hubAccount struct {
	Handle string `json:"handle"`
	Token  string `json:"token"`
}

type orgAccount struct {
	Domain string           `json:"domain"`
	Users  []orgUserAccount `json:"users"`
	// Invitations are the tokens of the pending invitations; only the first
	// Org of a tenant has them.
	Invitations []string `json:"invitations,omitempty"`
}

type orgUserAccount struct {
	Email string `json:"email"`
	Token string `json:"token"`
}

// writeAccounts writes the file with mode 0600: the tokens are bearer
// credentials.
func writeAccounts(path string, accounts accountsFile) error {
	data, err := json.MarshalIndent(accounts, "", "  ")
	if err != nil {
		return fmt.Errorf("encode accounts: %w", err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return os.Chmod(path, 0o600)
}
