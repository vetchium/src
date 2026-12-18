package main

import (
	"strings"
	"testing"
)

func TestCountEnvNamesTheVariable(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"0", "-1", "abc", "1000001"} {
		_, err := countEnv(
			func(string) string { return value }, "HUB_USERS", 1000,
		)
		if err == nil || !strings.Contains(err.Error(), "HUB_USERS") {
			t.Fatalf("value %q: error = %v, want one naming HUB_USERS", value, err)
		}
	}
	got, err := countEnv(func(string) string { return "" }, "ORGS", 20)
	if err != nil || got != 20 {
		t.Fatalf("default = %d, %v; want 20", got, err)
	}
}

func TestHighestOrgPlanNeedsEnoughSeats(t *testing.T) {
	t.Parallel()
	offered := []string{"org-free-tier", "org-silver-tier", "org-gold-tier"}
	for users, want := range map[int]string{
		5: "org-gold-tier", 1000: "org-gold-tier",
	} {
		got, err := highestOrgPlan(offered, users)
		if err != nil || string(got) != want {
			t.Fatalf("%d users: plan = %q, %v; want %q", users, got, err, want)
		}
	}
	got, err := highestOrgPlan(offered[:2], 40)
	if err != nil || got != "org-silver-tier" {
		t.Fatalf("40 users on silver: plan = %q, %v", got, err)
	}
	if _, err := highestOrgPlan(offered[:2], 51); err == nil {
		t.Fatal("51 users fit no offered plan, want an error")
	}
}

func TestSeededHandlesMatchTheHubHandleShape(t *testing.T) {
	t.Parallel()
	got := hubHandle("sgp", 7)
	if got != "prfsgp00-00000000007" {
		t.Fatalf("handle = %q", got)
	}
	if !strings.HasPrefix(got, handlePrefix("sgp")) {
		t.Fatalf("handle %q lacks the tenant prefix", got)
	}
}
