package main

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// EvalInput holds what the Makefile passes to the evaluate subcommand.
type EvalInput struct {
	Run                string
	Sizing             Sizing
	HoldStart, HoldEnd time.Time
	SeedAccountsSecs   float64
	SeedContentSecs    float64
	SeedContentOK      bool
	ContainersBefore   []ContainerState
	ContainersAfter    []ContainerState
	LoadCPU            []LoadCPU
}

// LoadCPU is the average busy ratio of one load host over the hold.
type LoadCPU struct {
	Host  string  `json:"host"`
	Ratio float64 `json:"ratio"`
}

// TenantValue is one number for one tenant (or one tenant and a name).
type TenantValue struct {
	Tenant string  `json:"tenant"`
	Name   string  `json:"name,omitempty"`
	Value  float64 `json:"value"`
}

// HostFact is the size of one host.
type HostFact struct {
	Tenant      string  `json:"tenant"`
	CPUs        float64 `json:"cpus"`
	MemoryBytes float64 `json:"memoryBytes"`
}

// WorkerJob is one periodic job on one tenant.
type WorkerJob struct {
	Tenant          string  `json:"tenant"`
	Job             string  `json:"job"`
	P95Seconds      float64 `json:"p95Seconds"`
	IntervalSeconds float64 `json:"intervalSeconds"`
	Failures        float64 `json:"failures"`
}

// Measurements are the numbers a verdict rests on.
type Measurements struct {
	Requests          float64       `json:"requests"`
	ConnectionErrors  float64       `json:"connectionErrors"`
	P99Milliseconds   float64       `json:"p99Milliseconds"`
	Iterations        float64       `json:"iterations"`
	DroppedIterations float64       `json:"droppedIterations"`
	ServerRequests    []TenantValue `json:"serverRequests"`
	ServerErrors      []TenantValue `json:"serverErrors"`
	ServerP99Seconds  float64       `json:"serverP99Seconds"`
	KernelOOM         []TenantValue `json:"kernelOom"`
	Workers           []WorkerJob   `json:"workers"`
	Headroom          Headroom      `json:"headroom"`
	Hosts             []HostFact    `json:"hosts"`
}

// Headroom is how much of each resource the hold used.
type Headroom struct {
	CPUAverage        []TenantValue `json:"cpuAverage"`
	CPUPeak           []TenantValue `json:"cpuPeak"`
	MemoryAverage     []TenantValue `json:"memoryAverage"`
	MemoryPeak        []TenantValue `json:"memoryPeak"`
	TopContainerCPU   []TenantValue `json:"topContainerCpu"`
	TopContainerMem   []TenantValue `json:"topContainerMemory"`
	PGConnectionsPeak []TenantValue `json:"pgConnectionsPeak"`
	PGMaxConnections  []TenantValue `json:"pgMaxConnections"`
	DiskBusyAverage   []TenantValue `json:"diskBusyAverage"`
	DiskBusyPeak      []TenantValue `json:"diskBusyPeak"`
	NetworkReceive    []TenantValue `json:"networkReceiveBytesPerSecond"`
	NetworkTransmit   []TenantValue `json:"networkTransmitBytesPerSecond"`
	OpenConnections   []TenantValue `json:"traefikOpenConnectionsPeak"`
	ResponseBytesPerS float64       `json:"responseBytesPerSecond"`
	ResponseBytesPerR float64       `json:"responseBytesPerRequest"`
	Closest           string        `json:"closest"`
}

// gatherer runs the queries of one evaluation.
type gatherer struct {
	q    Querier
	ctx  context.Context
	run  string
	win  string
	at   time.Time
	hold time.Duration
	err  error
}

func (g *gatherer) query(expr string) []Sample {
	if g.err != nil {
		return nil
	}
	out, err := g.q.Query(g.ctx, expr, g.at)
	if err != nil {
		g.err = err
	}
	return out
}

// total sums a query's series; a missing series is zero (a counter that
// never moved has no series).
func (g *gatherer) total(expr string) float64 {
	var sum float64
	for _, s := range g.query(expr) {
		sum += s.Value
	}
	return sum
}

// byTenant returns one value for each series, keyed by the labels named.
func (g *gatherer) byTenant(expr, nameLabel string) []TenantValue {
	var out []TenantValue
	for _, s := range g.query(expr) {
		out = append(out, TenantValue{
			Tenant: s.Labels["tenant"],
			Name:   s.Labels[nameLabel],
			Value:  s.Value,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Tenant != out[j].Tenant {
			return out[i].Tenant < out[j].Tenant
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Gather queries VictoriaMetrics for one sizing's hold. Series are filtered
// by run; k6 series also by sizing. Peaks use subqueries sampled every 30s.
func Gather(
	ctx context.Context, q Querier, run string, sizing string,
	start, end time.Time,
) (Measurements, error) {
	hold := end.Sub(start)
	secs := int(hold.Seconds())
	if secs < 1 {
		return Measurements{}, fmt.Errorf("hold end must follow hold start")
	}
	g := &gatherer{
		q: q, ctx: ctx, run: run, at: end, hold: hold,
		win: fmt.Sprintf("%ds", secs),
	}
	w := g.win
	sub := fmt.Sprintf("[%ds:30s]", secs)
	r := fmt.Sprintf(`run=%q`, run)
	k := fmt.Sprintf(`run=%q,sizing=%q`, run, sizing)
	var m Measurements

	m.Requests = g.total(fmt.Sprintf(
		`sum(increase(k6_http_reqs_total{%s}[%s]))`, k, w))
	m.ConnectionErrors = g.total(fmt.Sprintf(
		`sum(increase(k6_http_reqs_total{%s,status="0"}[%s]))`, k, w))
	m.Iterations = g.total(fmt.Sprintf(
		`sum(increase(k6_iterations_total{%s}[%s]))`, k, w))
	m.DroppedIterations = g.total(fmt.Sprintf(
		`sum(increase(k6_dropped_iterations_total{%s}[%s]))`, k, w))
	// k6 reports its trend percentiles in seconds as running gauges over the
	// whole test, so the peak during the hold is the figure to judge.
	m.P99Milliseconds = 1000 * g.total(fmt.Sprintf(
		`max(max_over_time(k6_http_req_duration_p99{%s}[%s]))`, k, w))

	m.ServerRequests = g.byTenant(fmt.Sprintf(
		`sum by (tenant) (increase(traefik_service_requests_total{%s}[%s]))`,
		r, w), "")
	m.ServerErrors = g.byTenant(fmt.Sprintf(
		`sum by (tenant) (increase(traefik_service_requests_total{%s,code=~"5.."}[%s]))`,
		r, w), "")
	m.ServerP99Seconds = g.total(fmt.Sprintf(
		`histogram_quantile(0.99, sum by (le) (increase(http_server_request_duration_seconds_bucket{%s}[%s])))`,
		r, w))
	m.KernelOOM = g.byTenant(fmt.Sprintf(
		`sum by (tenant) (increase(node_vmstat_oom_kill{%s}[%s]))`, r, w), "")

	m.Workers = g.workers(r, w)

	cpus := g.byTenant(fmt.Sprintf(
		`count by (tenant) (count by (tenant, cpu) (node_cpu_seconds_total{%s,mode="idle"}))`, r), "")
	mem := g.byTenant(fmt.Sprintf(`max by (tenant) (node_memory_MemTotal_bytes{%s})`, r), "")
	for _, c := range cpus {
		h := HostFact{Tenant: c.Tenant, CPUs: c.Value}
		for _, x := range mem {
			if x.Tenant == c.Tenant {
				h.MemoryBytes = x.Value
			}
		}
		m.Hosts = append(m.Hosts, h)
	}

	h := &m.Headroom
	busy := fmt.Sprintf(`1 - avg by (tenant) (rate(node_cpu_seconds_total{%s,mode="idle"}[1m]))`, r)
	h.CPUAverage = g.byTenant(fmt.Sprintf(
		`avg_over_time((%s)%s)`, busy, sub), "")
	h.CPUPeak = g.byTenant(fmt.Sprintf(
		`max_over_time((%s)%s)`, busy, sub), "")
	used := fmt.Sprintf(
		`1 - max by (tenant) (node_memory_MemAvailable_bytes{%[1]s}) / max by (tenant) (node_memory_MemTotal_bytes{%[1]s})`, r)
	h.MemoryAverage = g.byTenant(fmt.Sprintf(
		`avg_over_time((%s)%s)`, used, sub), "")
	h.MemoryPeak = g.byTenant(fmt.Sprintf(
		`max_over_time((%s)%s)`, used, sub), "")
	h.TopContainerCPU = g.byTenant(fmt.Sprintf(
		`topk(5, sum by (tenant, name) (rate(container_cpu_usage_seconds_total{%s,name!=""}[%s])))`,
		r, w), "name")
	h.TopContainerMem = g.byTenant(fmt.Sprintf(
		`topk(5, max by (tenant, name) (max_over_time(container_memory_working_set_bytes{%s,name!=""}[%s])))`,
		r, w), "name")
	h.PGConnectionsPeak = g.byTenant(fmt.Sprintf(
		`max_over_time((sum by (tenant) (pg_stat_activity_count{%s}))%s)`,
		r, sub), "")
	h.PGMaxConnections = g.byTenant(fmt.Sprintf(
		`max by (tenant) (pg_settings_max_connections{%s})`, r), "")
	disk := fmt.Sprintf(`max by (tenant) (rate(node_disk_io_time_seconds_total{%s}[1m]))`, r)
	h.DiskBusyAverage = g.byTenant(fmt.Sprintf(`avg_over_time((%s)%s)`, disk, sub), "")
	h.DiskBusyPeak = g.byTenant(fmt.Sprintf(`max_over_time((%s)%s)`, disk, sub), "")
	nic := `device!~"lo|veth.*|br-.*|docker.*"`
	h.NetworkReceive = g.byTenant(fmt.Sprintf(
		`sum by (tenant) (rate(node_network_receive_bytes_total{%s,%s}[%s]))`, r, nic, w), "")
	h.NetworkTransmit = g.byTenant(fmt.Sprintf(
		`sum by (tenant) (rate(node_network_transmit_bytes_total{%s,%s}[%s]))`, r, nic, w), "")
	h.OpenConnections = g.byTenant(fmt.Sprintf(
		`max_over_time((sum by (tenant) (traefik_open_connections{%s}))%s)`, r, sub), "")
	responseBytes := g.total(fmt.Sprintf(
		`sum(increase(traefik_entrypoint_responses_bytes_total{%s}[%s]))`, r, w))
	entryRequests := g.total(fmt.Sprintf(
		`sum(increase(traefik_entrypoint_requests_total{%s}[%s]))`, r, w))
	h.ResponseBytesPerS = responseBytes / hold.Seconds()
	if entryRequests > 0 {
		h.ResponseBytesPerR = responseBytes / entryRequests
	}
	h.Closest = closestToLimit(&m)
	return m, g.err
}

func (g *gatherer) workers(r, w string) []WorkerJob {
	p95 := g.byTenant(fmt.Sprintf(
		`histogram_quantile(0.95, sum by (le, tenant, job) (increase(workers_job_duration_seconds_bucket{%s}[%s])))`,
		r, w), "job")
	interval := g.byTenant(fmt.Sprintf(
		`max by (tenant, job) (workers_job_interval_seconds{%s})`, r), "job")
	fails := g.byTenant(fmt.Sprintf(
		`sum by (tenant, job) (increase(workers_job_duration_seconds_count{%s,result="error"}[%s]))`,
		r, w), "job")
	jobs := map[[2]string]*WorkerJob{}
	get := func(v TenantValue) *WorkerJob {
		key := [2]string{v.Tenant, v.Name}
		if jobs[key] == nil {
			jobs[key] = &WorkerJob{Tenant: v.Tenant, Job: v.Name}
		}
		return jobs[key]
	}
	for _, v := range p95 {
		get(v).P95Seconds = v.Value
	}
	for _, v := range interval {
		get(v).IntervalSeconds = v.Value
	}
	for _, v := range fails {
		get(v).Failures = v.Value
	}
	var out []WorkerJob
	for _, j := range jobs {
		out = append(out, *j)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Tenant != out[j].Tenant {
			return out[i].Tenant < out[j].Tenant
		}
		return out[i].Job < out[j].Job
	})
	return out
}

// closestToLimit names the resource with the highest used share of its
// limit, such as "sgp CPU peak 71%".
func closestToLimit(m *Measurements) string {
	best, bestRatio := "", -1.0
	consider := func(label string, ratio float64) {
		if ratio > bestRatio {
			best, bestRatio = label, ratio
		}
	}
	h := m.Headroom
	for _, v := range h.CPUPeak {
		consider(v.Tenant+" CPU peak", v.Value)
	}
	for _, v := range h.MemoryPeak {
		consider(v.Tenant+" memory peak", v.Value)
	}
	for _, v := range h.DiskBusyPeak {
		consider(v.Tenant+" disk busy peak", v.Value)
	}
	for _, c := range h.PGConnectionsPeak {
		for _, mx := range h.PGMaxConnections {
			if mx.Tenant == c.Tenant && mx.Value > 0 {
				consider(c.Tenant+" PostgreSQL connections peak", c.Value/mx.Value)
			}
		}
	}
	if bestRatio < 0 {
		return ""
	}
	return fmt.Sprintf("%s, %.0f%% of its limit", best, 100*bestRatio)
}
