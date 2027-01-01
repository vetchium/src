// Command dev-seed applies local-development fixtures that must go through a
// portal API rather than straight into the database, so that the fixture is
// created by the same validation, authorization and audit path a real
// operator or user would use. Fixtures that are pure table content stay in
// db/db-seed instead.
//
// DEV_SEED_MODE selects which fixtures a run applies:
//   - "domains" (the default) seeds the admin-managed Hub signup domain
//     allowlist. It runs automatically as one dev-seed-<tenant> container per
//     `make dev`.
//   - "hub-profiles" seeds Hub user profiles and job-search settings from a
//     hand-edited fixture file under dev/hub-seed-profiles/. It runs on
//     demand, from the host, via `make dev-seed-hub-profiles`.
//   - "orgs" creates a hiring company per plan in each tenant (org1 to
//     org3.<tenant>.test) through the Org APIs (signup, a simulated card, the
//     plan, invited users, and Openings in each reachable state). It runs on
//     demand, from the host, via `make dev-seed-orgs`.
//   - "applications" gives each seeded Org pipeline templates (one with
//     feedback forms) and Hub users' applications in every state the portal
//     APIs can reach, answering the engineering Opening's questions before a
//     revision changes them, and one interview with submitted feedback. It
//     needs the Hub profiles and Orgs seeded first and runs via
//     `make dev-seed-applications`.
//   - "posts" gives each tenant's Hub users timeline posts, threads across
//     two regions (one reply hidden, one post locked, one post closed to
//     replies), quotes of a post and of a published Opening, one block, one
//     mute, and Articles. It needs the Hub profiles and Orgs seeded and runs via
//     `make dev-seed-posts`.
//   - "accounts" prints every account the other modes and db-seed created,
//     read back from each tenant database, for a developer to sign in with.
//     `make dev-seed` ends with it; `make dev-accounts` prints it again.
//   - "marketplace" seeds each tenant's agencies (age1, age2) and stage
//     providers (itv1, asm1, bgv1) with Listings, clients across regions, Job
//     owners, engagements in each state, routed work (an interview with
//     feedback on the stage's form among it), and agency Contacts with
//     notes and conversations. It runs via `make dev-seed-marketplace`.
//
// It is never built into a production image and never deployed.
package main

import (
	"fmt"
	"log"
	"os"
	"strings"
)

func main() {
	log.SetFlags(0)
	if err := run(); err != nil {
		log.Fatalf("fatal error: %v", err)
	}
}

func run() error {
	switch mode := strings.TrimSpace(os.Getenv("DEV_SEED_MODE")); mode {
	case "", "domains":
		return runDomainSeed()
	case "hub-profiles":
		return runHubProfileSeed()
	case "orgs":
		return runOrgSeed()
	case "applications":
		return runApplicationSeed()
	case "posts":
		return runPostSeed()
	case "marketplace":
		return runMarketplaceSeed()
	case "accounts":
		return runAccountSummary()
	default:
		return fmt.Errorf("unknown DEV_SEED_MODE %q", mode)
	}
}
