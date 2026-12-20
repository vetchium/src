package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeQuerier answers the first rule whose key occurs in the expression.
type fakeQuerier struct {
	rules   []fakeRule
	queries []string
}

type fakeRule struct {
	key     string
	samples []Sample
}

func (f *fakeQuerier) set(key string, samples ...Sample) {
	f.rules = append([]fakeRule{{key, samples}}, f.rules...)
}

func (f *fakeQuerier) Query(_ context.Context, expr string, _ time.Time) ([]Sample, error) {
	f.queries = append(f.queries, expr)
	for _, r := range f.rules {
		if strings.Contains(expr, r.key) {
			return r.samples, nil
		}
	}
	return nil, nil
}

func val(v float64) Sample { return Sample{Value: v} }

func tv(tenant string, v float64) Sample {
	return Sample{Labels: map[string]string{"tenant": tenant}, Value: v}
}

func named(tenant, name string, v float64) Sample {
	return Sample{Labels: map[string]string{"tenant": tenant, "name": name}, Value: v}
}

func job(tenant, name string, v float64) Sample {
	return Sample{Labels: map[string]string{"tenant": tenant, "job": name}, Value: v}
}

// healthy answers like a sizing that passes.
func healthy() *fakeQuerier {
	f := &fakeQuerier{}
	f.set("k6_http_reqs_total", val(100000))
	f.set(`status="0"`, val(5))
	f.set("k6_iterations_total", val(7000))
	f.set("k6_dropped_iterations_total")
	f.set("k6_http_req_duration_p99", val(0.4))
	f.set(`traefik_service_requests_total{run="r1"}`, tv("sgp", 50000), tv("deu", 50000))
	f.set(`code=~"5.."`, tv("sgp", 2), tv("deu", 1))
	f.set("http_server_request_duration_seconds_bucket", val(0.12))
	f.set("node_vmstat_oom_kill", tv("sgp", 0), tv("deu", 0))
	f.set("workers_job_duration_seconds_bucket", job("sgp", "sweep", 0.5))
	f.set("workers_job_interval_seconds", job("sgp", "sweep", 60))
	f.set("workers_job_duration_seconds_count")
	f.set("count by (tenant, cpu)", tv("sgp", 4), tv("deu", 4), tv("global", 2))
	f.set("node_memory_MemTotal_bytes{run=\"r1\"})", tv("sgp", 8<<30), tv("deu", 8<<30), tv("global", 4<<30))
	f.set("max_over_time((1 - avg", tv("sgp", 0.7), tv("deu", 0.4))
	f.set("avg_over_time((1 - avg", tv("sgp", 0.5), tv("deu", 0.3))
	f.set("max_over_time((1 - max by (tenant) (node_memory_MemAvailable", tv("sgp", 0.6), tv("deu", 0.5))
	f.set("pg_stat_activity_count", tv("sgp", 90), tv("deu", 40))
	f.set("pg_settings_max_connections", tv("sgp", 200), tv("deu", 200))
	f.set("topk(5, sum by (tenant, name) (rate(container_cpu", named("sgp", "hub-api", 1.5))
	f.set("topk(5, max by (tenant, name) (max_over_time(container_memory", named("sgp", "db", 2<<30))
	f.set("traefik_entrypoint_responses_bytes_total", val(1e9))
	f.set("traefik_entrypoint_requests_total", val(100000))
	return f
}

func baseInput() EvalInput {
	s := goodFile().Sizings[0]
	running := []ContainerState{
		{Host: "sgp", Name: "vetchium-profiling-db-1", Status: "running"},
		{Host: "sgp", Name: "vetchium-profiling-migrate-1", Status: "exited"},
	}
	return EvalInput{
		Run: "r1", Sizing: s,
		HoldStart: time.Unix(1000, 0), HoldEnd: time.Unix(1600, 0),
		SeedAccountsSecs: 12, SeedContentSecs: 340, SeedContentOK: true,
		ContainersBefore: running, ContainersAfter: running,
		LoadCPU: []LoadCPU{{"control", 0.4}},
	}
}

func decideWith(t *testing.T, q *fakeQuerier, in EvalInput) (Decision, Measurements) {
	t.Helper()
	m, err := Gather(context.Background(), q, in.Run, in.Sizing.Name, in.HoldStart, in.HoldEnd)
	if err != nil {
		t.Fatal(err)
	}
	return Decide(goodFile().Criteria, in, m), m
}

func TestDecide(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		tweak   func(q *fakeQuerier, in *EvalInput)
		verdict string
		reason  string
	}{
		{"pass", func(q *fakeQuerier, in *EvalInput) {}, verdictPass, ""},
		{"server errors overall", func(q *fakeQuerier, in *EvalInput) {
			q.set(`code=~"5.."`, tv("sgp", 150), tv("deu", 10))
		}, verdictFail, "server error ratio 0.160% is above 0.100%"},
		{"server errors one tenant", func(q *fakeQuerier, in *EvalInput) {
			q.set(`code=~"5.."`, tv("sgp", 90), tv("deu", 0))
			q.set(`traefik_service_requests_total{run="r1"}`, tv("sgp", 60000), tv("deu", 140000))
		}, verdictFail, "of sgp is above"},
		{"connection errors", func(q *fakeQuerier, in *EvalInput) {
			q.set(`status="0"`, val(500))
		}, verdictFail, "connection error ratio 0.500%"},
		{"p99 too high", func(q *fakeQuerier, in *EvalInput) {
			q.set("k6_http_req_duration_p99", val(1.5))
		}, verdictFail, "p99 latency 1500 ms is above 1000 ms"},
		{"container restarted", func(q *fakeQuerier, in *EvalInput) {
			in.ContainersAfter = []ContainerState{
				{Host: "sgp", Name: "vetchium-profiling-db-1", Status: "running", Restarts: 1},
			}
		}, verdictFail, "restarted 1 times"},
		{"container oom killed", func(q *fakeQuerier, in *EvalInput) {
			in.ContainersAfter = []ContainerState{
				{Host: "sgp", Name: "vetchium-profiling-db-1", Status: "running", OOM: true},
			}
		}, verdictFail, "was OOM killed"},
		{"container exited", func(q *fakeQuerier, in *EvalInput) {
			in.ContainersAfter = []ContainerState{
				{Host: "sgp", Name: "vetchium-profiling-db-1", Status: "exited"},
			}
		}, verdictFail, "is exited"},
		{"kernel oom", func(q *fakeQuerier, in *EvalInput) {
			q.set("node_vmstat_oom_kill", tv("deu", 1))
		}, verdictFail, "kernel OOM-killed 1"},
		{"worker failed", func(q *fakeQuerier, in *EvalInput) {
			q.set("workers_job_duration_seconds_count", job("deu", "sweep", 2))
		}, verdictFail, "worker job deu sweep failed 2 times"},
		{"worker too slow", func(q *fakeQuerier, in *EvalInput) {
			q.set("workers_job_duration_seconds_bucket", job("sgp", "sweep", 61))
		}, verdictFail, "p95 run time 61.00 s exceeds its interval 60 s"},
		{"content failure", func(q *fakeQuerier, in *EvalInput) {
			in.SeedContentOK = false
		}, verdictFail, contentFailure},
		{"dropped iterations", func(q *fakeQuerier, in *EvalInput) {
			q.set("k6_dropped_iterations_total", val(700))
		}, verdictInconclusive, "dropped 9.091%"},
		{"load host cpu", func(q *fakeQuerier, in *EvalInput) {
			in.LoadCPU = []LoadCPU{{"control", 0.4}, {"h2", 0.9}}
		}, verdictInconclusive, "load host h2 averaged 90.000% CPU"},
		{"inconclusive hides slow p99", func(q *fakeQuerier, in *EvalInput) {
			q.set("k6_dropped_iterations_total", val(700))
			q.set("k6_http_req_duration_p99", val(5))
		}, verdictInconclusive, "add hosts to LOAD_HOSTS"},
		{"server failure beats inconclusive", func(q *fakeQuerier, in *EvalInput) {
			q.set("k6_dropped_iterations_total", val(700))
			q.set("node_vmstat_oom_kill", tv("deu", 1))
		}, verdictFail, "kernel OOM-killed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			q, in := healthy(), baseInput()
			tc.tweak(q, &in)
			d, _ := decideWith(t, q, in)
			if d.Verdict != tc.verdict {
				t.Fatalf("verdict = %s (%v), want %s", d.Verdict, d.Reasons, tc.verdict)
			}
			if !strings.Contains(strings.Join(d.Reasons, "\n"), tc.reason) {
				t.Fatalf("reasons = %v, want %q", d.Reasons, tc.reason)
			}
			if tc.verdict == verdictPass && len(d.Reasons) != 0 {
				t.Fatalf("pass has reasons %v", d.Reasons)
			}
		})
	}
}

func TestGatherQueriesFilterByRunAndSizing(t *testing.T) {
	t.Parallel()
	q := healthy()
	in := baseInput()
	if _, err := Gather(context.Background(), q, in.Run, "xs", in.HoldStart, in.HoldEnd); err != nil {
		t.Fatal(err)
	}
	for _, e := range q.queries {
		if !strings.Contains(e, `run="r1"`) {
			t.Errorf("query without run filter: %s", e)
		}
		if strings.Contains(e, "k6_") && !strings.Contains(e, `sizing="xs"`) {
			t.Errorf("k6 query without sizing filter: %s", e)
		}
		if strings.Contains(e, "increase(") && !strings.Contains(e, "[600s]") {
			t.Errorf("increase without the hold window: %s", e)
		}
	}
}

func TestMeasurementsAndClosest(t *testing.T) {
	t.Parallel()
	_, m := decideWith(t, healthy(), baseInput())
	if m.Requests != 100000 || m.P99Milliseconds != 400 {
		t.Errorf("requests %v p99 %v", m.Requests, m.P99Milliseconds)
	}
	if len(m.Hosts) != 3 || m.Hosts[0].Tenant != "deu" && m.Hosts[0].Tenant != "global" && m.Hosts[0].Tenant != "sgp" {
		t.Errorf("hosts = %+v", m.Hosts)
	}
	// sgp CPU peak 70% beats memory 60% and connections 45%.
	if want := "sgp CPU peak, 70% of its limit"; m.Headroom.Closest != want {
		t.Errorf("closest = %q, want %q", m.Headroom.Closest, want)
	}
	if m.Headroom.ResponseBytesPerR != 10000 {
		t.Errorf("response bytes per request = %v", m.Headroom.ResponseBytesPerR)
	}
}

func TestContainerProblems(t *testing.T) {
	t.Parallel()
	before := []ContainerState{
		{"sgp", "a", "running", 0, false},
		{"sgp", "gone", "running", 0, false},
		{"sgp", "vetchium-profiling-global-migrate-1", "exited", 0, false},
	}
	after := []ContainerState{
		{"sgp", "a", "running", 0, false},
		{"deu", "new", "running", 2, false},
		{"sgp", "vetchium-profiling-global-migrate-1", "exited", 0, false},
	}
	got := strings.Join(ContainerProblems(before, after), "|")
	if got != "deu new restarted 2 times|sgp gone is gone" {
		t.Errorf("problems = %q", got)
	}
}

func TestReadFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "c.txt")
	must(t, os.WriteFile(p, []byte("sgp /vetchium-profiling-db-1 running 3 true\n\n"), 0o644))
	cs, err := ReadContainers(p)
	if err != nil || len(cs) != 1 || cs[0] != (ContainerState{"sgp", "vetchium-profiling-db-1", "running", 3, true}) {
		t.Errorf("containers = %+v, %v", cs, err)
	}
	must(t, os.WriteFile(p, []byte("sgp db running x true\n"), 0o644))
	if _, err := ReadContainers(p); err == nil {
		t.Error("bad restart count must fail")
	}
	must(t, os.WriteFile(p, []byte("control 0.42\nh2 0.9\n"), 0o644))
	cpu, err := ReadLoadCPU(p)
	if err != nil || len(cpu) != 2 || cpu[1].Ratio != 0.9 {
		t.Errorf("cpu = %+v, %v", cpu, err)
	}
	must(t, os.WriteFile(p, []byte("control\n"), 0o644))
	if _, err := ReadLoadCPU(p); err == nil {
		t.Error("short line must fail")
	}
}

func TestParseQueryResponse(t *testing.T) {
	t.Parallel()
	body := `{"status":"success","data":{"resultType":"vector","result":[
{"metric":{"tenant":"sgp"},"value":[1,"0.5"]},{"metric":{},"value":[1,"NaN"]}]}}`
	got, err := parseQueryResponse([]byte(body))
	if err != nil || len(got) != 1 || got[0].Value != 0.5 || got[0].Labels["tenant"] != "sgp" {
		t.Errorf("got %+v, %v", got, err)
	}
	if _, err := parseQueryResponse([]byte(`{"status":"error","error":"bad"}`)); err == nil {
		t.Error("error status must fail")
	}
}

func TestHTTPQuerier(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.URL.Path != "/api/v1/query" || r.Form.Get("query") != "up" || r.Form.Get("time") != "1600" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1600,"1"]}]}}`))
	}))
	defer srv.Close()
	q := newHTTPQuerier(srv.URL + "/")
	got, err := q.Query(context.Background(), "up", time.Unix(1600, 0))
	if err != nil || len(got) != 1 || got[0].Value != 1 {
		t.Errorf("got %+v, %v", got, err)
	}
	if _, err := q.Query(context.Background(), "down", time.Unix(1600, 0)); err == nil {
		t.Error("HTTP 400 must fail")
	}
}

func TestEvaluateWritesReport(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "run.env"), []byte("PROFILING_RUN=r1\nTAG=v9\n"), 0o644))
	f := goodFile()
	in := baseInput()
	res, err := Evaluate(context.Background(), healthy(), &f, in, dir, "", []string{"h2"})
	if err != nil || res.Decision.Verdict != verdictPass {
		t.Fatalf("xs: %+v, %v", res.Decision, err)
	}
	// A second sizing that fails goes into the same report; evaluating xs
	// again replaces its section.
	in2 := baseInput()
	in2.Sizing = f.Sizings[1]
	q := healthy()
	q.set("node_vmstat_oom_kill", tv("sgp", 1))
	if _, err := Evaluate(context.Background(), q, &f, in2, dir, "", []string{"h2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Evaluate(context.Background(), healthy(), &f, in, dir, "", []string{"h2"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "report.json"))
	var r Report
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Results) != 2 || r.Results[0].Sizing.Name != "xs" || r.Results[1].Decision.Verdict != verdictFail {
		t.Fatalf("results = %+v", r.Results)
	}
	md, _ := os.ReadFile(filepath.Join(dir, "report.md"))
	text := string(md)
	for _, want := range []string{
		"# Profiling report: r1", "- Image tag: v9", "- Load hosts: h2",
		"- Highest sizing carried: xs", "## Sizing xs: pass", "## Sizing s: fail",
		"the kernel OOM-killed 1 process(es)", "Seeding: accounts 12 s, content 340 s",
		"| Server error ratio (5xx, Traefik), all tenants |", "Closest to its limit: sgp CPU peak",
		"http://127.0.0.1:28090/d/profiling-k6?from=1000000&to=1600000",
		"/d/profiling-gateway?", "/d/profiling-hosts?", "/d/profiling-postgres?",
		"- Host sgp: 4 CPUs, 8.0 GiB memory",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("report.md lacks %q", want)
		}
	}
	if _, err := Evaluate(context.Background(), healthy(), &f, EvalInput{Run: "other"}, dir, "", nil); err == nil {
		t.Error("a report of another run must be refused")
	}
}

func TestEvaluateContentFailureSkipsMetrics(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	f := goodFile()
	in := baseInput()
	in.SeedContentOK = false
	q := &fakeQuerier{}
	res, err := Evaluate(context.Background(), q, &f, in, dir, "", nil)
	if err != nil || res.Decision.Verdict != verdictFail || len(q.queries) != 0 {
		t.Fatalf("res %+v err %v queries %d", res.Decision, err, len(q.queries))
	}
	md, _ := os.ReadFile(filepath.Join(dir, "report.md"))
	if !strings.Contains(string(md), "Highest sizing carried: none") ||
		!strings.Contains(string(md), contentFailure) {
		t.Errorf("report.md = %s", md)
	}
}

func TestEvaluateWithoutK6DataIsToolError(t *testing.T) {
	t.Parallel()
	f := goodFile()
	_, err := Evaluate(context.Background(), &fakeQuerier{}, &f, baseInput(), t.TempDir(), "", nil)
	if err == nil || !strings.Contains(err.Error(), "k6 metrics are missing") {
		t.Errorf("err = %v", err)
	}
}

func TestRunEvaluateExitCodes(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	var out strings.Builder
	// Empty answers mean missing k6 data: a tool error, not a verdict.
	code, err := runEvaluate([]string{
		"--file", "../../../deploy/profiling/vmsizing.json", "--name", "xs",
		"--run", "r1", "--report-dir", dir, "--vm-url", srv.URL,
		"--hold-start", "1000", "--hold-end", "1600",
		"--containers-before", filepath.Join(dir, "b"), "--containers-after", filepath.Join(dir, "a"),
		"--load-cpu", filepath.Join(dir, "c"),
	}, &out, newHTTPQuerier)
	if code != exitError || err == nil {
		t.Errorf("code %d err %v", code, err)
	}
	// A content failure needs no metrics and exits 10.
	out.Reset()
	code, err = runEvaluate([]string{
		"--file", "../../../deploy/profiling/vmsizing.json", "--name", "xs",
		"--run", "r1", "--report-dir", dir, "--vm-url", srv.URL,
		"--seed-content-ok", "false",
	}, &out, newHTTPQuerier)
	if code != exitFail || err != nil || !strings.Contains(out.String(), "xs: fail (failed while creating content)") {
		t.Errorf("code %d err %v out %q", code, err, out.String())
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
