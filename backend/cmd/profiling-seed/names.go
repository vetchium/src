package main

import (
	"fmt"
	"strings"
)

// handlePrefix starts every seeded handle of a tenant: "prf", the three-letter
// region, and "00" make the eight-character part, then a hyphen. The suffix is
// the user's number as eleven digits.
func handlePrefix(region string) string {
	return "prf" + region + "00-"
}

func hubHandle(region string, number int) string {
	return fmt.Sprintf("%s%011d", handlePrefix(region), number)
}

func hubEmail(region string, number int) string {
	return fmt.Sprintf("user%d@%s.profiling.test", number, region)
}

func hubDisplayName(region string, number int) string {
	return fmt.Sprintf("Profiling user %d %s", number, strings.ToUpper(region))
}

func orgDomain(region string, number int) string {
	return fmt.Sprintf("org%d.%s.profiling.test", number, region)
}

func orgDisplayName(region string, number int) string {
	return fmt.Sprintf("Profiling Org %d %s", number, strings.ToUpper(region))
}

func orgUserEmail(region string, org, user int) string {
	return fmt.Sprintf("user%d@%s", user, orgDomain(region, org))
}

// orgDomainSuffix matches the domain of every seeded Org of a tenant.
func orgDomainSuffix(region string) string {
	return "." + region + ".profiling.test"
}
