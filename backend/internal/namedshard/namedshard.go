// Package namedshard is the analyzer of CS-WRT-001: every write of the tenant
// database runs in a transaction of backend/internal/shardtx.
package namedshard

import (
	"slices"

	"backend/internal/singlecommit"
)

// exempt names the packages that open no tenant transaction of their own to
// convert: shardtx itself, and the coordinator's global database.
var exempt = []string{
	"backend/internal/shardtx",
	"backend/internal/globalcoordinator",
	"backend/internal/globaldirectory",
}

// unconverted lists the packages that still write without naming a number.
// The task beside each entry removes it; the list is empty after T17.
var unconverted = []string{
	"backend/handlers/admin/aiusage",           // T14
	"backend/handlers/admin/auth",              // T14
	"backend/handlers/admin/authorization",     // T14
	"backend/handlers/admin/hubsignupdomains",  // T14
	"backend/handlers/admin/users",             // T14
	"backend/handlers/hub/auth",                // T13
	"backend/handlers/hub/blocks",              // T13
	"backend/handlers/hub/follows",             // T13
	"backend/handlers/hub/messages",            // T13
	"backend/handlers/hub/posts",               // T13
	"backend/handlers/hub/profile",             // T13
	"backend/handlers/hub/users",               // T13
	"backend/handlers/orgs/ai",                 // T14
	"backend/handlers/orgs/applications",       // T14
	"backend/handlers/orgs/auth",               // T14
	"backend/handlers/orgs/contacts",           // T14
	"backend/handlers/orgs/settings",           // T14
	"backend/handlers/orgs/users",              // T14
	"backend/internal/federation/commands",     // T15
	"backend/internal/federation/events",       // T15
	"backend/internal/handlerauth",             // T13
	"backend/internal/hub/emailchange",         // T15
	"backend/internal/hub/signupcompletion",    // T15
	"backend/internal/orgs/domainverification", // T15
	"backend/internal/orgs/signupcompletion",   // T15
	"backend/internal/workers",                 // T17
}

var Analyzer = singlecommit.NamedShard(func(path string) bool {
	return slices.Contains(exempt, path) || slices.Contains(unconverted, path)
})
