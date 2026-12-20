package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/vetchium/src/typespec/orgs/subscriptions"
)

// Rolling 24-hour limits that answer 429 (PST-POS-003, PST-FOL-004), and the
// share of the measured traffic that posts and follows: 10% and 5% of the
// Timeline workload (PRF-LOAD-006), which is 60% of RATE (PRF-LOAD-009).
const (
	postLimit    = 100
	followLimit  = 200
	postShare    = 0.06
	followShare  = 0.03
	regionCount  = 2
	maxCountEach = 1_000_000_000
	// load.sh samples load host CPU every 20 s and needs two samples inside
	// the hold (PRF-LOAD-011).
	minHold = time.Minute
)

var (
	nameShape = regexp.MustCompile(`^[a-z0-9-]+$`)
	// durationShape is the duration form k6/lib/env.ts accepts, exactly.
	durationShape = regexp.MustCompile(`^\d+(ms|s|m|h)$`)
)

// tenants are the profiling tenants whose config.json lists the Org plans.
var tenants = []string{"sgp", "deu"}

// Criteria are the pass limits of PRF-SIZ-001.
type Criteria struct {
	MaxServerErrorRatio        float64 `json:"maxServerErrorRatio"`
	MaxUnexpectedResponseRatio float64 `json:"maxUnexpectedResponseRatio"`
	MaxConnectionErrorRatio    float64 `json:"maxConnectionErrorRatio"`
	MaxP99Milliseconds         float64 `json:"maxP99Milliseconds"`
	MaxDroppedIterationRatio   float64 `json:"maxDroppedIterationRatio"`
	MaxLoadHostCPURatio        float64 `json:"maxLoadHostCpuRatio"`
}

// Sizing is one size of accounts, content, and traffic. Counts are per
// region except Rate, which is total iterations per second.
type Sizing struct {
	Name                string `json:"name"`
	HubUsers            int    `json:"hubUsers"`
	Orgs                int    `json:"orgs"`
	OrgUsers            int    `json:"orgUsers"`
	OpeningsPerOrg      int    `json:"openingsPerOrg"`
	PostsPerUser        int    `json:"postsPerUser"`
	FollowsPerUser      int    `json:"followsPerUser"`
	ApplicationsPerUser int    `json:"applicationsPerUser"`
	SeedVUs             int    `json:"seedVUs"`
	Rate                int    `json:"rate"`
	Warmup              string `json:"warmup"`
	Hold                string `json:"hold"`
}

// File is the content of a sizings file.
type File struct {
	Criteria Criteria `json:"criteria"`
	Sizings  []Sizing `json:"sizings"`
}

// LoadFile reads and validates a sizings file.
func LoadFile(path string) (*File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f File
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := f.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &f, nil
}

// Validate applies the rules of PRF-SIZ-002 and returns every problem, each
// naming the sizing and the field.
func (f *File) Validate() error {
	var errs []error
	add := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(format, args...))
	}

	c := f.Criteria
	for _, r := range []struct {
		field string
		value float64
	}{
		{"maxServerErrorRatio", c.MaxServerErrorRatio},
		{"maxUnexpectedResponseRatio", c.MaxUnexpectedResponseRatio},
		{"maxConnectionErrorRatio", c.MaxConnectionErrorRatio},
		{"maxDroppedIterationRatio", c.MaxDroppedIterationRatio},
		{"maxLoadHostCpuRatio", c.MaxLoadHostCPURatio},
	} {
		if !(r.value > 0 && r.value <= 1) {
			add("criteria.%s must be above 0 and at most 1, got %v",
				r.field, r.value)
		}
	}
	if !(c.MaxP99Milliseconds > 0) {
		add("criteria.maxP99Milliseconds must be positive, got %v",
			c.MaxP99Milliseconds)
	}

	if len(f.Sizings) == 0 {
		add("sizings must list at least one sizing")
	}
	seen := map[string]bool{}
	for i, s := range f.Sizings {
		label := fmt.Sprintf("sizing %q", s.Name)
		switch {
		case !nameShape.MatchString(s.Name):
			add("sizing #%d: name %q must match [a-z0-9-]+", i+1, s.Name)
		case seen[s.Name]:
			add("%s: name is not unique", label)
		}
		seen[s.Name] = true

		for _, n := range []struct {
			field string
			value int
		}{
			{"hubUsers", s.HubUsers},
			{"orgs", s.Orgs},
			{"orgUsers", s.OrgUsers},
			{"openingsPerOrg", s.OpeningsPerOrg},
			{"postsPerUser", s.PostsPerUser},
			{"followsPerUser", s.FollowsPerUser},
			{"applicationsPerUser", s.ApplicationsPerUser},
			{"seedVUs", s.SeedVUs},
			{"rate", s.Rate},
		} {
			if n.value < 1 || n.value > maxCountEach {
				add("%s: %s must be a positive integer, got %d",
					label, n.field, n.value)
			}
		}
		for _, d := range []struct {
			field string
			value string
			min   time.Duration
		}{
			{"warmup", s.Warmup, time.Nanosecond}, {"hold", s.Hold, minHold},
		} {
			dur, ok := parseDuration(d.value)
			switch {
			case !ok || dur <= 0:
				add("%s: %s must be a positive whole number with ms, s, m, or h, such as 10m, got %q",
					label, d.field, d.value)
			case dur < d.min:
				add("%s: %s must be at least %s, got %q",
					label, d.field, d.min, d.value)
			}
		}
		if i > 0 && s.OrgUsers != f.Sizings[0].OrgUsers {
			add("%s: orgUsers %d must equal %d of sizing %q, because the seeder "+
				"refuses Orgs of another size", label, s.OrgUsers,
				f.Sizings[0].OrgUsers, f.Sizings[0].Name)
		}

		if i > 0 {
			p := f.Sizings[i-1]
			for _, g := range []struct {
				field     string
				cur, prev int
			}{
				{"hubUsers", s.HubUsers, p.HubUsers},
				{"orgs", s.Orgs, p.Orgs},
				{"rate", s.Rate, p.Rate},
			} {
				if g.cur <= g.prev {
					add("%s: %s %d must exceed %d of sizing %q",
						label, g.field, g.cur, g.prev, p.Name)
				}
			}
		}

		posts, follows, ok := perUserLoad(s)
		if ok {
			if float64(s.PostsPerUser)+posts > postLimit {
				add("%s: %d seeded and %.1f measured posts for each Hub user "+
					"exceed the limit of %d in 24 hours (PST-POS-003)",
					label, s.PostsPerUser, posts, postLimit)
			}
			if float64(s.FollowsPerUser)+follows > followLimit {
				add("%s: %d seeded and %.1f measured follows for each Hub "+
					"user exceed the limit of %d in 24 hours (PST-FOL-004)",
					label, s.FollowsPerUser, follows, followLimit)
			}
		}
	}
	return errors.Join(errs...)
}

// perUserLoad returns the measured posts and follows each Hub user makes in
// one run, or false when the sizing lacks the numbers to compute them.
func perUserLoad(s Sizing) (posts, follows float64, ok bool) {
	warmup, ok1 := parseDuration(s.Warmup)
	hold, ok2 := parseDuration(s.Hold)
	if !ok1 || !ok2 || s.HubUsers < 1 || s.Rate < 1 {
		return 0, 0, false
	}
	iterations := float64(s.Rate) * (warmup + hold).Seconds()
	users := float64(s.HubUsers * regionCount)
	return iterations * postShare / users, iterations * followShare / users, true
}

// Select returns the chosen sizings in file order. An empty selection is the
// first sizing.
func (f *File) Select(names []string) ([]Sizing, error) {
	if len(names) == 0 {
		return f.Sizings[:1], nil
	}
	want := map[string]bool{}
	for _, n := range names {
		if n == "" {
			return nil, errors.New("selection holds an empty name")
		}
		found := false
		for _, s := range f.Sizings {
			if s.Name == n {
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("selection names unknown sizing %q", n)
		}
		want[n] = true
	}
	var out []Sizing
	for _, s := range f.Sizings {
		if want[s.Name] {
			out = append(out, s)
		}
	}
	return out, nil
}

// EnvLines returns the shell assignments for the named sizing of a
// selection. Every value is a number or a duration, so none needs quoting.
func EnvLines(selected []Sizing, name string) ([]string, error) {
	var cur, prev Sizing
	found := false
	for _, s := range selected {
		if s.Name == name {
			cur, found = s, true
			break
		}
		prev = s
	}
	if !found {
		return nil, fmt.Errorf("sizing %q is not in the selection", name)
	}
	if !durationShape.MatchString(cur.Warmup) || !durationShape.MatchString(cur.Hold) {
		return nil, fmt.Errorf("sizing %q: duration is not shell safe", name)
	}
	return []string{
		fmt.Sprintf("HUB_USERS=%d", cur.HubUsers),
		fmt.Sprintf("ORGS=%d", cur.Orgs),
		fmt.Sprintf("ORG_USERS=%d", cur.OrgUsers),
		fmt.Sprintf("OPENINGS_PER_ORG=%d", cur.OpeningsPerOrg),
		fmt.Sprintf("POSTS_PER_USER=%d", cur.PostsPerUser),
		fmt.Sprintf("FOLLOWS_PER_USER=%d", cur.FollowsPerUser),
		fmt.Sprintf("APPLICATIONS_PER_USER=%d", cur.ApplicationsPerUser),
		fmt.Sprintf("SEED_VUS=%d", cur.SeedVUs),
		fmt.Sprintf("RATE=%d", cur.Rate),
		"WARMUP=" + cur.Warmup,
		"HOLD=" + cur.Hold,
		fmt.Sprintf("PREV_HUB_USERS=%d", prev.HubUsers),
		fmt.Sprintf("PREV_ORGS=%d", prev.Orgs),
	}, nil
}

// parseDuration reads a duration of the form durationShape allows.
func parseDuration(s string) (time.Duration, bool) {
	if !durationShape.MatchString(s) {
		return 0, false
	}
	d, err := time.ParseDuration(s)
	return d, err == nil
}

// CheckSeats reports an error when no Org plan that a tenant's config.json
// offers has a seat for each Org user of the sizings, because the seeder
// refuses such a sizing after the deploy (PRF-SEED-006).
func (f *File) CheckSeats(configDir string) error {
	need := 0
	for _, s := range f.Sizings {
		need = max(need, s.OrgUsers)
	}
	var errs []error
	for _, tenant := range tenants {
		path := filepath.Join(configDir, tenant, "config.json")
		data, err := os.ReadFile(path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var cfg struct {
			OrgBilling struct {
				OfferedPlans []string `json:"offeredPlans"`
			} `json:"orgBilling"`
		}
		if err := json.Unmarshal(data, &cfg); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		seats := 0
		for _, plan := range cfg.OrgBilling.OfferedPlans {
			seats = max(seats, subscriptions.MaxUsers(subscriptions.Plan(plan)))
		}
		if seats < need {
			errs = append(errs, fmt.Errorf("orgUsers %d: no Org plan that %s "+
				"offers has that many seats (the most is %d)", need, path, seats))
		}
	}
	return errors.Join(errs...)
}
