package main

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Verdicts of PRF-SIZ-005.
const (
	verdictPass         = "pass"
	verdictFail         = "fail"
	verdictInconclusive = "inconclusive"
)

const contentFailure = "failed while creating content"

// ContainerState is one line of a container snapshot file.
type ContainerState struct {
	Host     string `json:"host"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Restarts int    `json:"restarts"`
	OOM      bool   `json:"oomKilled"`
}

// oneShot matches the containers that run once and exit: the migrate
// services of region.json and global.json (restart "no").
var oneShot = regexp.MustCompile(`(^|-)migrate(-[0-9]+)?$`)

func (c ContainerState) isOneShot() bool { return oneShot.MatchString(c.Name) }

// ReadContainers parses a snapshot file.
func ReadContainers(path string) ([]ContainerState, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []ContainerState
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 5 {
			return nil, fmt.Errorf("%s:%d: want 5 fields, got %d", path, n, len(fields))
		}
		restarts, err := strconv.Atoi(fields[3])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: restart count: %w", path, n, err)
		}
		oom, err := strconv.ParseBool(fields[4])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: oomKilled: %w", path, n, err)
		}
		out = append(out, ContainerState{
			Host: fields[0], Name: strings.TrimPrefix(fields[1], "/"),
			Status: fields[2], Restarts: restarts, OOM: oom,
		})
	}
	return out, sc.Err()
}

// ReadLoadCPU parses a load CPU file.
func ReadLoadCPU(path string) ([]LoadCPU, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []LoadCPU
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("%s:%d: want 2 fields, got %d", path, n, len(fields))
		}
		ratio, err := strconv.ParseFloat(fields[1], 64)
		if err != nil || ratio < 0 {
			return nil, fmt.Errorf("%s:%d: busy ratio %q", path, n, fields[1])
		}
		out = append(out, LoadCPU{Host: fields[0], Ratio: ratio})
	}
	return out, sc.Err()
}

// ContainerProblems lists every container that restarted, was OOM killed,
// or is not running since the snapshot before the hold.
func ContainerProblems(before, after []ContainerState) []string {
	prev := map[[2]string]ContainerState{}
	for _, c := range before {
		prev[[2]string{c.Host, c.Name}] = c
	}
	seen := map[[2]string]bool{}
	var out []string
	for _, c := range after {
		key := [2]string{c.Host, c.Name}
		seen[key] = true
		if c.isOneShot() {
			continue
		}
		label := c.Host + " " + c.Name
		if c.Status != "running" {
			out = append(out, fmt.Sprintf("%s is %s", label, c.Status))
		}
		if c.OOM {
			out = append(out, label+" was OOM killed")
		}
		if b, ok := prev[key]; ok && c.Restarts > b.Restarts {
			out = append(out, fmt.Sprintf("%s restarted %d times",
				label, c.Restarts-b.Restarts))
		} else if !ok && c.Restarts > 0 {
			out = append(out, fmt.Sprintf("%s restarted %d times", label, c.Restarts))
		}
	}
	for _, c := range before {
		key := [2]string{c.Host, c.Name}
		if !seen[key] && !c.isOneShot() {
			out = append(out, c.Host+" "+c.Name+" is gone")
		}
	}
	return out
}

// CriterionResult is one criterion with its measured value and limit.
type CriterionResult struct {
	Name     string `json:"name"`
	Measured string `json:"measured"`
	Limit    string `json:"limit"`
	Met      bool   `json:"met"`
}

// Decision is the verdict of one sizing.
type Decision struct {
	Verdict    string            `json:"verdict"`
	Reasons    []string          `json:"reasons"`
	Criteria   []CriterionResult `json:"criteria"`
	Containers []string          `json:"containerProblems,omitempty"`
}

func ratio(part, whole float64) float64 {
	if whole <= 0 {
		return 0
	}
	return part / whole
}

func sumValues(v []TenantValue) float64 {
	var s float64
	for _, x := range v {
		s += x.Value
	}
	return s
}

func pct(r float64) string { return strconv.FormatFloat(100*r, 'f', 3, 64) + "%" }

// hosts are the profiling hosts that run node-exporter and Docker.
var hosts = []string{"global", "sgp", "deu"}

// CheckComplete returns an error that names every series or file the
// verdict needs and lacks, because a missing series must never pass a
// sizing (PRF-SIZ-004).
func CheckComplete(c Criteria, in EvalInput, m Measurements) error {
	var missing []string
	miss := func(format string, args ...any) {
		missing = append(missing, fmt.Sprintf(format, args...))
	}
	if m.Requests == 0 {
		miss("no k6 requests for run %q and sizing %q in the hold: k6 metrics are missing",
			in.Run, in.Sizing.Name)
	}
	holdSecs := in.HoldEnd.Sub(in.HoldStart).Seconds()
	scheduled := float64(in.Sizing.Rate) * holdSecs
	if reported := m.Iterations + m.DroppedIterations; reported < (1-c.MaxDroppedIterationRatio)*scheduled {
		miss("k6 reported %.0f iterations and dropped iterations in the hold, "+
			"below %s of the %.0f that %d per second for %.0f s schedules: k6 metrics were lost",
			reported, pct(1-c.MaxDroppedIterationRatio), scheduled, in.Sizing.Rate, holdSecs)
	}
	for _, t := range tenants {
		if v, ok := lookup(m.ServerRequests, t); !ok || v <= 0 {
			miss("no Traefik requests (traefik_service_requests_total) for %s", t)
		}
	}
	if !m.gatewayFound {
		miss("no Traefik latency for the web entrypoint " +
			"(traefik_entrypoint_request_duration_seconds_bucket)")
	}
	for _, h := range hosts {
		if _, ok := lookup(m.KernelOOM, h); !ok {
			miss("no node_vmstat_oom_kill for host %s", h)
		}
	}
	for _, t := range tenants {
		found := false
		for _, j := range m.Workers {
			found = found || (j.Tenant == t && j.IntervalSeconds > 0)
		}
		if !found {
			miss("no workers_job_interval_seconds for %s: the images predate the "+
				"workers job metrics; deploy a TAG built from this checkout or a later one", t)
		}
	}
	for _, snap := range []struct {
		when string
		list []ContainerState
	}{
		{"before the sizing", in.ContainersBefore},
		{"after the hold", in.ContainersAfter},
	} {
		for _, h := range hosts {
			found := false
			for _, c := range snap.list {
				found = found || c.Host == h
			}
			if !found {
				miss("the container snapshot %s has no line for host %s", snap.when, h)
			}
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("the evaluation lacks data and decides no verdict:\n- %s",
		strings.Join(missing, "\n- "))
}

// Decide applies PRF-SIZ-005. Server-side failures (errors and unexpected
// answers, gateway latency, containers, kernel OOM, workers) fail the
// sizing. A saturated load host corrupts the client-side figures only, so
// then the verdict is inconclusive unless a server-side failure already
// shows. Otherwise connection errors or dropped iterations fail it: k6 drops
// an iteration when every VU waits for a slow answer.
func Decide(c Criteria, in EvalInput, m Measurements) Decision {
	var d Decision
	if !in.SeedContentOK {
		d.Verdict = verdictFail
		d.Reasons = []string{contentFailure}
		return d
	}
	add := func(name, measured, limit string, met bool) {
		d.Criteria = append(d.Criteria, CriterionResult{name, measured, limit, met})
	}
	var serverFail, clientFail, loadLimited []string

	// Server error ratio, overall and per tenant.
	overall := ratio(sumValues(m.ServerErrors), sumValues(m.ServerRequests))
	add("Server error ratio (5xx, Traefik), all tenants", pct(overall),
		"at most "+pct(c.MaxServerErrorRatio), overall <= c.MaxServerErrorRatio)
	if overall > c.MaxServerErrorRatio {
		serverFail = append(serverFail, fmt.Sprintf(
			"server error ratio %s is above %s", pct(overall), pct(c.MaxServerErrorRatio)))
	}
	for _, req := range m.ServerRequests {
		var errs float64
		for _, e := range m.ServerErrors {
			if e.Tenant == req.Tenant {
				errs = e.Value
			}
		}
		r := ratio(errs, req.Value)
		met := r <= c.MaxServerErrorRatio
		add("Server error ratio (5xx, Traefik), "+req.Tenant, pct(r),
			"at most "+pct(c.MaxServerErrorRatio), met)
		if !met && overall <= c.MaxServerErrorRatio {
			serverFail = append(serverFail, fmt.Sprintf(
				"server error ratio %s of %s is above %s",
				pct(r), req.Tenant, pct(c.MaxServerErrorRatio)))
		}
	}

	unexpected := ratio(m.UnexpectedResponses, m.Requests)
	add("Unexpected answer ratio (k6, a status the call does not accept)",
		pct(unexpected), "at most "+pct(c.MaxUnexpectedResponseRatio),
		unexpected <= c.MaxUnexpectedResponseRatio)
	if unexpected > c.MaxUnexpectedResponseRatio {
		serverFail = append(serverFail, fmt.Sprintf(
			"unexpected answer ratio %s is above %s",
			pct(unexpected), pct(c.MaxUnexpectedResponseRatio)))
	}

	p99 := 1000 * m.GatewayP99Seconds
	add("p99 latency at the gateway (Traefik web entrypoint)",
		fmt.Sprintf("%.0f ms", p99),
		fmt.Sprintf("at most %.0f ms", c.MaxP99Milliseconds),
		p99 <= c.MaxP99Milliseconds)
	if p99 > c.MaxP99Milliseconds {
		serverFail = append(serverFail, fmt.Sprintf(
			"p99 latency at the gateway %.0f ms is above %.0f ms",
			p99, c.MaxP99Milliseconds))
	}

	d.Containers = ContainerProblems(in.ContainersBefore, in.ContainersAfter)
	add("Containers restarted, OOM killed, or not running",
		strconv.Itoa(len(d.Containers)), "none", len(d.Containers) == 0)
	serverFail = append(serverFail, d.Containers...)

	oom := sumValues(m.KernelOOM)
	add("Kernel OOM kills", strconv.FormatFloat(oom, 'f', 0, 64), "none", oom < 0.5)
	if oom >= 0.5 {
		serverFail = append(serverFail, fmt.Sprintf(
			"the kernel OOM-killed %.0f process(es)", oom))
	}

	holdSecs := in.HoldEnd.Sub(in.HoldStart).Seconds()
	var jobFail []string
	for _, j := range m.Workers {
		name := j.Tenant + " " + j.Job
		if j.Failures >= 0.5 {
			jobFail = append(jobFail, fmt.Sprintf("worker job %s failed %.0f times", name, j.Failures))
		}
		if j.IntervalSeconds > 0 && j.P95Seconds > j.IntervalSeconds {
			jobFail = append(jobFail, fmt.Sprintf(
				"worker job %s p95 run time %.2f s exceeds its interval %.0f s",
				name, j.P95Seconds, j.IntervalSeconds))
		}
		// A run longer than the hold records nothing in it.
		if j.IntervalSeconds > 0 && j.IntervalSeconds < holdSecs && j.Runs < 0.5 {
			jobFail = append(jobFail, fmt.Sprintf(
				"worker job %s completed no run in the %.0f s hold, though its interval is %.0f s",
				name, holdSecs, j.IntervalSeconds))
		}
	}
	add("Worker jobs that failed, ran longer than their interval (p95), or completed no run",
		strconv.Itoa(len(jobFail)), "none", len(jobFail) == 0)
	serverFail = append(serverFail, jobFail...)

	for _, l := range in.LoadCPU {
		met := l.Ratio <= c.MaxLoadHostCPURatio
		add("Load host CPU, "+l.Host, pct(l.Ratio),
			"at most "+pct(c.MaxLoadHostCPURatio), met)
		if !met {
			loadLimited = append(loadLimited, fmt.Sprintf(
				"load host %s averaged %s CPU, above %s",
				l.Host, pct(l.Ratio), pct(c.MaxLoadHostCPURatio)))
		}
	}

	conn := ratio(m.ConnectionErrors, m.Requests)
	add("Connection error ratio (k6 status 0)", pct(conn),
		"at most "+pct(c.MaxConnectionErrorRatio), conn <= c.MaxConnectionErrorRatio)
	if conn > c.MaxConnectionErrorRatio {
		clientFail = append(clientFail, fmt.Sprintf(
			"connection error ratio %s is above %s", pct(conn), pct(c.MaxConnectionErrorRatio)))
	}
	dropped := ratio(m.DroppedIterations, m.Iterations+m.DroppedIterations)
	add("Dropped iterations (k6)", pct(dropped),
		"at most "+pct(c.MaxDroppedIterationRatio), dropped <= c.MaxDroppedIterationRatio)
	if dropped > c.MaxDroppedIterationRatio {
		clientFail = append(clientFail, fmt.Sprintf(
			"k6 dropped %s of the iterations, above %s: the servers answered "+
				"too slowly for k6 to keep the rate",
			pct(dropped), pct(c.MaxDroppedIterationRatio)))
	}

	switch {
	case len(serverFail) > 0:
		d.Verdict = verdictFail
		d.Reasons = append(serverFail, clientFail...)
	case len(loadLimited) > 0:
		d.Verdict = verdictInconclusive
		d.Reasons = append(loadLimited,
			"the load generators limited the result: add hosts to LOAD_HOSTS and run again")
	case len(clientFail) > 0:
		d.Verdict = verdictFail
		d.Reasons = clientFail
	default:
		d.Verdict = verdictPass
	}
	return d
}
