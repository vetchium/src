package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const grafanaBase = "http://127.0.0.1:28090/d/"

// dashboards are the uids of the profiling dashboards under
// deploy/profiling/monitoring/grafana/dashboards.
var dashboards = []struct{ uid, title string }{
	{"profiling-k6", "k6"},
	{"profiling-hosts", "Hosts and containers"},
	{"profiling-postgres", "PostgreSQL"},
	{"profiling-gateway", "Gateway and workers"},
}

// SizingResult is one sizing's section of the report.
type SizingResult struct {
	Sizing       Sizing       `json:"sizing"`
	Decision     Decision     `json:"decision"`
	Measurements Measurements `json:"measurements"`
	LoadCPU      []LoadCPU    `json:"loadCpu"`
	HoldStart    int64        `json:"holdStart"`
	HoldEnd      int64        `json:"holdEnd"`
	SeedAccounts float64      `json:"seedAccountsSeconds"`
	SeedContent  float64      `json:"seedContentSeconds"`
}

// Report holds every sizing evaluated so far in one run.
type Report struct {
	Run       string         `json:"run"`
	Tag       string         `json:"tag,omitempty"`
	LoadHosts []string       `json:"loadHosts"`
	Hosts     []HostFact     `json:"hosts"`
	Results   []SizingResult `json:"results"`
}

// LoadReport reads report.json, or returns an empty report for the run.
func LoadReport(dir, run string) (*Report, error) {
	data, err := os.ReadFile(filepath.Join(dir, "report.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return &Report{Run: run}, nil
	}
	if err != nil {
		return nil, err
	}
	var r Report
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("%s/report.json: %w", dir, err)
	}
	if r.Run != run {
		return nil, fmt.Errorf("%s/report.json belongs to run %q, not %q",
			dir, r.Run, run)
	}
	return &r, nil
}

// Add stores a result, replacing an earlier one for the same sizing, and
// keeps the results in the order of the sizings file.
func (r *Report) Add(res SizingResult, order []Sizing) {
	kept := r.Results[:0]
	for _, x := range r.Results {
		if x.Sizing.Name != res.Sizing.Name {
			kept = append(kept, x)
		}
	}
	r.Results = append(kept, res)
	pos := map[string]int{}
	for i, s := range order {
		pos[s.Name] = i
	}
	sort.SliceStable(r.Results, func(i, j int) bool {
		return pos[r.Results[i].Sizing.Name] < pos[r.Results[j].Sizing.Name]
	})
}

// Highest is the last sizing that passed, or "".
func (r *Report) Highest() string {
	name := ""
	for _, x := range r.Results {
		if x.Decision.Verdict == verdictPass {
			name = x.Sizing.Name
		}
	}
	return name
}

// Write saves report.json and regenerates report.md.
func (r *Report) Write(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "report.json"),
		append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "report.md"),
		[]byte(r.Markdown()), 0o644)
}

func gib(b float64) string { return fmt.Sprintf("%.1f GiB", b/(1<<30)) }
func mib(b float64) string { return fmt.Sprintf("%.0f MiB", b/(1<<20)) }

// Markdown renders the whole report.
func (r *Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Profiling report: %s\n\n", r.Run)
	if r.Tag != "" {
		fmt.Fprintf(&b, "- Image tag: %s\n", r.Tag)
	}
	for _, h := range r.Hosts {
		fmt.Fprintf(&b, "- Host %s: %.0f CPUs, %s memory\n",
			h.Tenant, h.CPUs, gib(h.MemoryBytes))
	}
	if len(r.LoadHosts) == 0 {
		b.WriteString("- Load hosts: control host\n")
	} else {
		fmt.Fprintf(&b, "- Load hosts: %s\n", strings.Join(r.LoadHosts, ", "))
	}
	if h := r.Highest(); h != "" {
		fmt.Fprintf(&b, "- Highest sizing carried: %s\n", h)
	} else {
		b.WriteString("- Highest sizing carried: none\n")
	}
	for _, res := range r.Results {
		b.WriteString("\n")
		res.markdown(&b)
	}
	return b.String()
}

func (res SizingResult) markdown(b *strings.Builder) {
	s, d, m := res.Sizing, res.Decision, res.Measurements
	fmt.Fprintf(b, "## Sizing %s: %s\n\n", s.Name, d.Verdict)
	if len(d.Reasons) > 0 {
		for _, reason := range d.Reasons {
			fmt.Fprintf(b, "- %s\n", reason)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(b, "Each region holds %d Hub users and %d Orgs of %d users. "+
		"The load was %d iterations per second in total, %s warmup and "+
		"%s hold.\n\n", s.HubUsers, s.Orgs, s.OrgUsers, s.Rate, s.Warmup, s.Hold)
	fmt.Fprintf(b, "Seeding: accounts %.0f s, content %.0f s.\n\n",
		res.SeedAccounts, res.SeedContent)
	if len(d.Criteria) == 0 {
		return
	}
	b.WriteString("| Criterion | Measured | Limit | Met |\n| --- | --- | --- | --- |\n")
	for _, c := range d.Criteria {
		met := "yes"
		if !c.Met {
			met = "no"
		}
		fmt.Fprintf(b, "| %s | %s | %s | %s |\n", c.Name, c.Measured, c.Limit, met)
	}
	fmt.Fprintf(b, "\nServer-side p99 latency (Go services): %.0f ms. "+
		"Slowest operation p99 (k6, whole run): %.0f ms.\n",
		1000*m.ServerP99Seconds, m.SlowestOperationP99Ms)
	fmt.Fprintf(b, "\nk6 sent %.0f requests and %.0f iterations, and dropped "+
		"%.0f. Peak k6 VUs: %.0f active of %.0f initialized.\n",
		m.Requests, m.Iterations, m.DroppedIterations, m.VUsPeak, m.VUsMaxPeak)
	if len(m.Workers) > 0 {
		b.WriteString("\n### Worker jobs\n\n| Tenant | Job | p95 run time | Interval | Runs | Failures |\n| --- | --- | --- | --- | --- | --- |\n")
		for _, j := range m.Workers {
			fmt.Fprintf(b, "| %s | %s | %.2f s | %.0f s | %.0f | %.0f |\n",
				j.Tenant, j.Job, j.P95Seconds, j.IntervalSeconds, j.Runs, j.Failures)
		}
	}
	res.headroom(b)
	from, to := res.HoldStart*1000, res.HoldEnd*1000
	b.WriteString("\n### Grafana\n\n")
	for _, dash := range dashboards {
		fmt.Fprintf(b, "- [%s](%s%s?from=%d&to=%d)\n",
			dash.title, grafanaBase, dash.uid, from, to)
	}
}

func (res SizingResult) headroom(b *strings.Builder) {
	h := res.Measurements.Headroom
	b.WriteString("\n### Headroom during the hold\n\n")
	if h.Closest != "" {
		fmt.Fprintf(b, "Closest to its limit: %s.\n\n", h.Closest)
	}
	b.WriteString("| Host | CPU average | CPU peak | Memory average | Memory peak | Disk busy average | Disk busy peak | Filesystem free | PostgreSQL connections peak | Traefik open connections peak | Network in | Network out |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
	tenants := map[string]bool{}
	for _, list := range [][]TenantValue{h.CPUAverage, h.CPUPeak, h.MemoryPeak, h.DiskBusyPeak, h.PGConnectionsPeak} {
		for _, v := range list {
			tenants[v.Tenant] = true
		}
	}
	names := make([]string, 0, len(tenants))
	for t := range tenants {
		names = append(names, t)
	}
	sort.Strings(names)
	for _, t := range names {
		pgMax, hasMax := lookup(h.PGMaxConnections, t)
		pg := "n/a"
		if v, ok := lookup(h.PGConnectionsPeak, t); ok {
			pg = fmt.Sprintf("%.0f", v)
			if hasMax {
				pg += fmt.Sprintf(" of %.0f", pgMax)
			}
		}
		fsFree := "n/a"
		if v, ok := lookup(h.FilesystemFree, t); ok {
			fsFree = gib(v)
			if u, ok := lookup(h.FilesystemUsed, t); ok {
				fsFree += fmt.Sprintf(" (%.0f%% used)", 100*u)
			}
		}
		fmt.Fprintf(b, "| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |\n",
			t,
			fmtPct(h.CPUAverage, t), fmtPct(h.CPUPeak, t),
			fmtPct(h.MemoryAverage, t), fmtPct(h.MemoryPeak, t),
			fmtPct(h.DiskBusyAverage, t), fmtPct(h.DiskBusyPeak, t),
			fsFree, pg, fmtNum(h.OpenConnections, t, "%.0f"),
			fmtRate(h.NetworkReceive, t), fmtRate(h.NetworkTransmit, t))
	}
	res.topContainers(b)
	perMonth := h.ResponseBytesPerS * 30 * 24 * 3600 / (1 << 30)
	fmt.Fprintf(b, "\nTraefik sent %.0f bytes for each request, %s. "+
		"At this rate the two tenants send %.0f GiB in 30 days; multiply it by "+
		"the provider's price for each GiB to estimate the egress cost.\n",
		h.ResponseBytesPerR, byteRate(h.ResponseBytesPerS), perMonth)
}

// topContainers lists each host's busiest containers by CPU, then those
// among the largest by memory that the CPU list lacks.
func (res SizingResult) topContainers(b *strings.Builder) {
	h := res.Measurements.Headroom
	type row struct {
		host, name string
		cpu, mem   float64
		hasCPU     bool
		hasMem     bool
	}
	rows := map[[2]string]*row{}
	get := func(v TenantValue) *row {
		key := [2]string{v.Tenant, v.Name}
		if rows[key] == nil {
			rows[key] = &row{host: v.Tenant, name: v.Name}
		}
		return rows[key]
	}
	for _, v := range h.TopContainerCPU {
		r := get(v)
		r.cpu, r.hasCPU = v.Value, true
	}
	for _, v := range h.TopContainerMem {
		r := get(v)
		r.mem, r.hasMem = v.Value, true
	}
	list := make([]*row, 0, len(rows))
	for _, r := range rows {
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool {
		a, c := list[i], list[j]
		if a.host != c.host {
			return a.host < c.host
		}
		if a.cpu != c.cpu {
			return a.cpu > c.cpu
		}
		if a.mem != c.mem {
			return a.mem > c.mem
		}
		return a.name < c.name
	})
	b.WriteString("\n#### Top containers of each host\n\n")
	if len(list) == 0 {
		b.WriteString("cAdvisor reported no container in the hold.\n")
		return
	}
	b.WriteString("| Host | Container | CPU (cores) | Memory peak |\n| --- | --- | --- | --- |\n")
	for _, r := range list {
		cpu, mem := "n/a", "n/a"
		if r.hasCPU {
			cpu = fmt.Sprintf("%.2f", r.cpu)
		}
		if r.hasMem {
			mem = mib(r.mem)
		}
		fmt.Fprintf(b, "| %s | %s | %s | %s |\n", r.host, r.name, cpu, mem)
	}
}

func lookup(v []TenantValue, tenant string) (float64, bool) {
	for _, x := range v {
		if x.Tenant == tenant {
			return x.Value, true
		}
	}
	return 0, false
}

func fmtNum(v []TenantValue, tenant, format string) string {
	if x, ok := lookup(v, tenant); ok {
		return fmt.Sprintf(format, x)
	}
	return "n/a"
}

func fmtPct(v []TenantValue, tenant string) string {
	if x, ok := lookup(v, tenant); ok {
		return fmt.Sprintf("%.0f%%", 100*x)
	}
	return "n/a"
}

func fmtRate(v []TenantValue, tenant string) string {
	if x, ok := lookup(v, tenant); ok {
		return byteRate(x)
	}
	return "n/a"
}

// byteRate prints bytes per second in KiB/s below 1 MiB/s, so a small rate
// does not round to zero.
func byteRate(b float64) string {
	if b < 1<<20 {
		return fmt.Sprintf("%.1f KiB/s", b/(1<<10))
	}
	return fmt.Sprintf("%.1f MiB/s", b/(1<<20))
}

// unixTime converts a Unix second count to a time.
func unixTime(sec int64) time.Time { return time.Unix(sec, 0).UTC() }

// tagFromRunEnv reads TAG from the run.env file of a deploy, or "".
func tagFromRunEnv(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, "run.env"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "TAG="); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
