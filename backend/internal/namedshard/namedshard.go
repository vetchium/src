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
	"backend/internal/workers", // T17
}

var Analyzer = singlecommit.NamedShard(func(path string) bool {
	return slices.Contains(exempt, path) || slices.Contains(unconverted, path)
})
