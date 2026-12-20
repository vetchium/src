package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func goodFile() File {
	mk := func(name string, hub, orgs, rate int) Sizing {
		return Sizing{
			Name: name, HubUsers: hub, Orgs: orgs, OrgUsers: 5,
			OpeningsPerOrg: 10, PostsPerUser: 3, FollowsPerUser: 10,
			ApplicationsPerUser: 2, SeedVUs: 10, Rate: rate,
			Warmup: "2m", Hold: "10m",
		}
	}
	return File{
		Criteria: Criteria{
			MaxServerErrorRatio: 0.001, MaxUnexpectedResponseRatio: 0.001,
			MaxConnectionErrorRatio: 0.001,
			MaxP99Milliseconds:      1000, MaxDroppedIterationRatio: 0.01,
			MaxLoadHostCPURatio: 0.85,
		},
		Sizings: []Sizing{mk("xs", 500, 10, 25), mk("s", 2000, 40, 100), mk("m", 8000, 160, 400)},
	}
}

func TestValidate(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		mutate func(f *File)
		want   string
	}{
		{"valid", func(f *File) {}, ""},
		{"empty sizings", func(f *File) { f.Sizings = nil }, "at least one sizing"},
		{"bad name", func(f *File) { f.Sizings[0].Name = "XS" }, `name "XS" must match`},
		{"empty name", func(f *File) { f.Sizings[0].Name = "" }, "must match"},
		{"duplicate name", func(f *File) { f.Sizings[1].Name = "xs" }, `sizing "xs": name is not unique`},
		{"zero hubUsers", func(f *File) { f.Sizings[0].HubUsers = 0 }, `sizing "xs": hubUsers must be a positive integer`},
		{"negative orgs", func(f *File) { f.Sizings[0].Orgs = -1 }, `sizing "xs": orgs must be a positive integer`},
		{"zero orgUsers", func(f *File) { f.Sizings[0].OrgUsers = 0 }, "orgUsers must be a positive integer"},
		{"zero openingsPerOrg", func(f *File) { f.Sizings[0].OpeningsPerOrg = 0 }, "openingsPerOrg must be"},
		{"zero postsPerUser", func(f *File) { f.Sizings[0].PostsPerUser = 0 }, "postsPerUser must be"},
		{"zero followsPerUser", func(f *File) { f.Sizings[0].FollowsPerUser = 0 }, "followsPerUser must be"},
		{"zero applicationsPerUser", func(f *File) { f.Sizings[0].ApplicationsPerUser = 0 }, "applicationsPerUser must be"},
		{"zero seedVUs", func(f *File) { f.Sizings[0].SeedVUs = 0 }, "seedVUs must be"},
		{"zero rate", func(f *File) { f.Sizings[0].Rate = 0 }, "rate must be"},
		{"bad warmup", func(f *File) { f.Sizings[0].Warmup = "soon" }, `warmup must be a positive whole number with ms, s, m, or h`},
		{"zero hold", func(f *File) { f.Sizings[0].Hold = "0s" }, `hold must be a positive whole number`},
		{"unsafe duration", func(f *File) { f.Sizings[0].Hold = "-5m" }, "hold must be a positive whole number"},
		{"compound duration", func(f *File) { f.Sizings[0].Hold = "1h30m" }, `hold must be a positive whole number with ms, s, m, or h, such as 10m, got "1h30m"`},
		{"fractional duration", func(f *File) { f.Sizings[0].Warmup = "1.5m" }, `warmup must be a positive whole number`},
		{"microseconds", func(f *File) { f.Sizings[0].Warmup = "5us" }, `warmup must be a positive whole number`},
		{"milliseconds warmup", func(f *File) { f.Sizings[0].Warmup = "500ms" }, ""},
		{"seconds hold", func(f *File) { f.Sizings[0].Hold = "90s" }, ""},
		{"short hold", func(f *File) { f.Sizings[0].Hold = "59s" }, `sizing "xs": hold must be at least 1m0s, got "59s"`},
		{"orgUsers differ", func(f *File) { f.Sizings[2].OrgUsers = 6 }, `sizing "m": orgUsers 6 must equal 5 of sizing "xs"`},
		{"unexpected ratio zero", func(f *File) { f.Criteria.MaxUnexpectedResponseRatio = 0 }, "criteria.maxUnexpectedResponseRatio"},
		{"hubUsers not increasing", func(f *File) { f.Sizings[1].HubUsers = 500 }, `sizing "s": hubUsers 500 must exceed 500 of sizing "xs"`},
		{"orgs not increasing", func(f *File) { f.Sizings[2].Orgs = 40 }, `sizing "m": orgs 40 must exceed 40`},
		{"rate not increasing", func(f *File) { f.Sizings[1].Rate = 20 }, `sizing "s": rate 20 must exceed 25`},
		{"too many posts", func(f *File) { f.Sizings[0].PostsPerUser = 99; f.Sizings[0].Rate = 2000 }, "(PST-POS-003)"},
		{"too many follows", func(f *File) { f.Sizings[0].FollowsPerUser = 199; f.Sizings[0].Rate = 2000 }, "(PST-FOL-004)"},
		{"server ratio zero", func(f *File) { f.Criteria.MaxServerErrorRatio = 0 }, "criteria.maxServerErrorRatio"},
		{"connection ratio above one", func(f *File) { f.Criteria.MaxConnectionErrorRatio = 1.5 }, "criteria.maxConnectionErrorRatio"},
		{"dropped ratio negative", func(f *File) { f.Criteria.MaxDroppedIterationRatio = -1 }, "criteria.maxDroppedIterationRatio"},
		{"load cpu zero", func(f *File) { f.Criteria.MaxLoadHostCPURatio = 0 }, "criteria.maxLoadHostCpuRatio"},
		{"p99 zero", func(f *File) { f.Criteria.MaxP99Milliseconds = 0 }, "criteria.maxP99Milliseconds"},
		{"ratio one is valid", func(f *File) { f.Criteria.MaxServerErrorRatio = 1 }, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := goodFile()
			tc.mutate(&f)
			err := f.Validate()
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestSelect(t *testing.T) {
	t.Parallel()
	f := goodFile()
	names := func(s []Sizing) string {
		var out []string
		for _, x := range s {
			out = append(out, x.Name)
		}
		return strings.Join(out, ",")
	}
	cases := []struct {
		in   []string
		want string
		err  string
	}{
		{nil, "xs", ""},
		{[]string{"m"}, "m", ""},
		{[]string{"m", "xs"}, "xs,m", ""},
		{[]string{"m", "m", "s"}, "s,m", ""},
		{[]string{"xl"}, "", `unknown sizing "xl"`},
		{[]string{""}, "", "empty name"},
	}
	for _, tc := range cases {
		got, err := f.Select(tc.in)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("Select(%v) error = %v, want %q", tc.in, err, tc.err)
			}
			continue
		}
		if err != nil || names(got) != tc.want {
			t.Errorf("Select(%v) = %q, %v; want %q", tc.in, names(got), err, tc.want)
		}
	}
}

func TestEnvLines(t *testing.T) {
	t.Parallel()
	f := goodFile()
	sel, _ := f.Select([]string{"xs", "m"})
	first, err := EnvLines(sel, "xs")
	if err != nil {
		t.Fatal(err)
	}
	second, err := EnvLines(sel, "m")
	if err != nil {
		t.Fatal(err)
	}
	if !contains(first, "PREV_HUB_USERS=0") || !contains(first, "PREV_ORGS=0") {
		t.Errorf("first sizing PREV_* = %v", first)
	}
	// m follows xs in the selection, not s in the file.
	if !contains(second, "PREV_HUB_USERS=500") || !contains(second, "PREV_ORGS=10") {
		t.Errorf("second sizing PREV_* = %v", second)
	}
	for _, want := range []string{"HUB_USERS=8000", "ORGS=160", "ORG_USERS=5",
		"OPENINGS_PER_ORG=10", "POSTS_PER_USER=3", "FOLLOWS_PER_USER=10",
		"APPLICATIONS_PER_USER=2", "SEED_VUS=10", "RATE=400", "WARMUP=2m", "HOLD=10m"} {
		if !contains(second, want) {
			t.Errorf("missing %q in %v", want, second)
		}
	}
	for _, l := range second {
		if !regexpEnv.MatchString(l) {
			t.Errorf("line %q is not shell safe", l)
		}
	}
	if _, err := EnvLines(sel, "s"); err == nil {
		t.Error("a sizing outside the selection must fail")
	}
}

func contains(lines []string, want string) bool {
	for _, l := range lines {
		if l == want {
			return true
		}
	}
	return false
}

func TestRunCheckAndEnv(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	good := filepath.Join(dir, "good.json")
	data := `{"criteria":{"maxServerErrorRatio":0.1,"maxUnexpectedResponseRatio":0.1,"maxConnectionErrorRatio":0.1,"maxP99Milliseconds":1,"maxDroppedIterationRatio":0.1,"maxLoadHostCpuRatio":0.5},
"sizings":[{"name":"a","hubUsers":1,"orgs":1,"orgUsers":1,"openingsPerOrg":1,"postsPerUser":1,"followsPerUser":1,"applicationsPerUser":1,"seedVUs":1,"rate":1,"warmup":"1m","hold":"1m"},
{"name":"b","hubUsers":2,"orgs":2,"orgUsers":1,"openingsPerOrg":1,"postsPerUser":1,"followsPerUser":1,"applicationsPerUser":1,"seedVUs":1,"rate":2,"warmup":"1m","hold":"1m"}]}`
	if err := os.WriteFile(good, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"sizings":[{"name":"a","bogus":1}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	if code := run([]string{"check", "--file", good, "--select", "b,a"}, &out, &errOut); code != 0 || out.String() != "a\nb\n" {
		t.Errorf("check = %d %q %q", code, out.String(), errOut.String())
	}
	out.Reset()
	if code := run([]string{"check", "--file", good}, &out, &errOut); code != 0 || out.String() != "a\n" {
		t.Errorf("check default = %d %q", code, out.String())
	}
	for _, args := range [][]string{
		{"check", "--file", good, "--select", "zz"},
		{"check", "--file", bad},
		{"check", "--file", filepath.Join(dir, "missing.json")},
		{"env", "--file", good, "--select", "a", "--name", "b"},
	} {
		out.Reset()
		errOut.Reset()
		if code := run(args, &out, &errOut); code != 2 || errOut.Len() == 0 || out.Len() != 0 {
			t.Errorf("%v = %d, stdout %q, stderr %q", args, code, out.String(), errOut.String())
		}
	}
	out.Reset()
	if code := run([]string{"env", "--file", good, "--select", "a,b", "--name", "b"}, &out, &errOut); code != 0 ||
		!strings.Contains(out.String(), "PREV_HUB_USERS=1\n") {
		t.Errorf("env = %d %q", code, out.String())
	}
}

func TestDefaultSizingsFile(t *testing.T) {
	t.Parallel()
	f, err := LoadFile("../../../deploy/profiling/vmsizing.json")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"xs", "s", "m", "l", "xl"}
	if len(f.Sizings) != len(want) {
		t.Fatalf("sizings = %d", len(f.Sizings))
	}
	for i, n := range want {
		if f.Sizings[i].Name != n {
			t.Errorf("sizing %d = %q, want %q", i, f.Sizings[i].Name, n)
		}
	}
}

var regexpEnv = regexp.MustCompile(`^[A-Z_]+=[0-9a-z.]+$`)

func TestCheckSeats(t *testing.T) {
	t.Parallel()
	f := goodFile()
	if err := f.CheckSeats("../../../deploy/profiling"); err != nil {
		t.Fatalf("the default config must seat 5 Org users: %v", err)
	}
	dir := t.TempDir()
	for _, tenant := range []string{"sgp", "deu"} {
		if err := os.MkdirAll(filepath.Join(dir, tenant), 0o755); err != nil {
			t.Fatal(err)
		}
		plans := `{"orgBilling":{"offeredPlans":["org-free-tier","org-silver-tier"]}}`
		if err := os.WriteFile(filepath.Join(dir, tenant, "config.json"), []byte(plans), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i := range f.Sizings {
		f.Sizings[i].OrgUsers = 60
	}
	err := f.CheckSeats(dir)
	if err == nil || !strings.Contains(err.Error(), "orgUsers 60: no Org plan that "+filepath.Join(dir, "sgp", "config.json")) {
		t.Errorf("err = %v", err)
	}
	if err := f.CheckSeats(t.TempDir()); err == nil {
		t.Error("a missing config.json must fail")
	}
	var out, errOut bytes.Buffer
	code := run([]string{"check", "--file", "../../../deploy/profiling/vmsizing.json",
		"--config-dir", dir}, &out, &errOut)
	if code != 0 {
		t.Errorf("5 Org users fit silver: %d %q", code, errOut.String())
	}
	code = run([]string{"check", "--file", "../../../deploy/profiling/vmsizing.json",
		"--config-dir", t.TempDir()}, &out, &errOut)
	if code != exitUsage {
		t.Errorf("missing config: code %d", code)
	}
}
