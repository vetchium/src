// Command profiling-sizing reads the VM sizings file of the profiling
// environment (PRF-SIZ-001) for the Makefile: it validates the file and the
// selection, prints the environment of one sizing, and evaluates a sizing's
// hold against VictoriaMetrics to write the report.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// Exit codes of evaluate: a verdict, or any other code for a tool error.
const (
	exitUsage        = 2
	exitFail         = 10
	exitInconclusive = 11
	exitError        = 1
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: profiling-sizing check|env|evaluate [flags]")
		return exitUsage
	}
	var code int
	var err error
	switch args[0] {
	case "check":
		code, err = runCheck(args[1:], stdout)
	case "env":
		code, err = runEnv(args[1:], stdout)
	case "evaluate":
		code, err = runEvaluate(args[1:], stdout, newHTTPQuerier)
	default:
		_, _ = fmt.Fprintf(stderr, "unknown subcommand %q\n", args[0])
		return exitUsage
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "profiling-sizing:", err)
	}
	return code
}

func splitList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(s, ",") {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

func newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func runCheck(args []string, stdout io.Writer) (int, error) {
	fs := newFlags("check")
	file := fs.String("file", "", "sizings file")
	sel := fs.String("select", "", "comma-separated sizing names")
	configDir := fs.String("config-dir", "", "directory of <tenant>/config.json")
	if err := fs.Parse(args); err != nil {
		return exitUsage, err
	}
	f, err := LoadFile(*file)
	if err != nil {
		return exitUsage, err
	}
	selected, err := f.Select(splitList(*sel))
	if err != nil {
		return exitUsage, err
	}
	if *configDir != "" {
		if err := f.CheckSeats(*configDir); err != nil {
			return exitUsage, err
		}
	}
	for _, s := range selected {
		_, _ = fmt.Fprintln(stdout, s.Name)
	}
	return 0, nil
}

func runEnv(args []string, stdout io.Writer) (int, error) {
	fs := newFlags("env")
	file := fs.String("file", "", "sizings file")
	sel := fs.String("select", "", "comma-separated sizing names")
	name := fs.String("name", "", "sizing name")
	if err := fs.Parse(args); err != nil {
		return exitUsage, err
	}
	f, err := LoadFile(*file)
	if err != nil {
		return exitUsage, err
	}
	selected, err := f.Select(splitList(*sel))
	if err != nil {
		return exitUsage, err
	}
	lines, err := EnvLines(selected, *name)
	if err != nil {
		return exitUsage, err
	}
	for _, l := range lines {
		_, _ = fmt.Fprintln(stdout, l)
	}
	return 0, nil
}

func runEvaluate(
	args []string, stdout io.Writer, newQuerier func(string) *httpQuerier,
) (int, error) {
	fs := newFlags("evaluate")
	file := fs.String("file", "", "sizings file")
	name := fs.String("name", "", "sizing name")
	run := fs.String("run", "", "profiling run")
	dir := fs.String("report-dir", "", "report directory")
	vm := fs.String("vm-url", "", "VictoriaMetrics base URL")
	holdStart := fs.Int64("hold-start", 0, "hold start, Unix seconds")
	holdEnd := fs.Int64("hold-end", 0, "hold end, Unix seconds")
	seedAccounts := fs.Float64("seed-accounts-seconds", 0, "")
	seedContent := fs.Float64("seed-content-seconds", 0, "")
	seedOK := fs.String("seed-content-ok", "true", "true or false")
	before := fs.String("containers-before", "", "container snapshot")
	after := fs.String("containers-after", "", "container snapshot")
	loadCPU := fs.String("load-cpu", "", "load host CPU file")
	loadHosts := fs.String("load-hosts", "", "space-separated load hosts")
	tag := fs.String("tag", "", "image tag")
	if err := fs.Parse(args); err != nil {
		return exitUsage, err
	}
	if *run == "" || *dir == "" || *vm == "" || *name == "" {
		return exitUsage, fmt.Errorf("--name, --run, --report-dir, and --vm-url are required")
	}
	ok, err := parseBool(*seedOK)
	if err != nil {
		return exitUsage, fmt.Errorf("--seed-content-ok: %w", err)
	}
	f, err := LoadFile(*file)
	if err != nil {
		return exitUsage, err
	}
	var sizing *Sizing
	for i := range f.Sizings {
		if f.Sizings[i].Name == *name {
			sizing = &f.Sizings[i]
		}
	}
	if sizing == nil {
		return exitUsage, fmt.Errorf("unknown sizing %q", *name)
	}
	in := EvalInput{
		Run: *run, Sizing: *sizing,
		HoldStart: unixTime(*holdStart), HoldEnd: unixTime(*holdEnd),
		SeedAccountsSecs: *seedAccounts, SeedContentSecs: *seedContent,
		SeedContentOK: ok,
	}
	if ok {
		if in.ContainersBefore, err = ReadContainers(*before); err != nil {
			return exitError, err
		}
		if in.ContainersAfter, err = ReadContainers(*after); err != nil {
			return exitError, err
		}
		if in.LoadCPU, err = ReadLoadCPU(*loadCPU); err != nil {
			return exitError, err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	res, err := Evaluate(ctx, newQuerier(*vm), f, in, *dir, *tag, strings.Fields(*loadHosts))
	if err != nil {
		return exitError, err
	}
	_, _ = fmt.Fprintf(stdout, "%s: %s", res.Sizing.Name, res.Decision.Verdict)
	if len(res.Decision.Reasons) > 0 {
		_, _ = fmt.Fprintf(stdout, " (%s)", strings.Join(res.Decision.Reasons, "; "))
	}
	_, _ = fmt.Fprintln(stdout)
	switch res.Decision.Verdict {
	case verdictFail:
		return exitFail, nil
	case verdictInconclusive:
		return exitInconclusive, nil
	}
	return 0, nil
}

func parseBool(s string) (bool, error) {
	switch s {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, fmt.Errorf("want true or false, got %q", s)
}

// Evaluate gathers the measurements, decides, and updates the report.
func Evaluate(
	ctx context.Context, q Querier, f *File, in EvalInput,
	dir, tag string, loadHosts []string,
) (SizingResult, error) {
	report, err := LoadReport(dir, in.Run)
	if err != nil {
		return SizingResult{}, err
	}
	res := SizingResult{
		Sizing:       in.Sizing,
		LoadCPU:      in.LoadCPU,
		HoldStart:    in.HoldStart.Unix(),
		HoldEnd:      in.HoldEnd.Unix(),
		SeedAccounts: in.SeedAccountsSecs,
		SeedContent:  in.SeedContentSecs,
	}
	if in.SeedContentOK {
		if !in.HoldEnd.After(in.HoldStart) {
			return res, fmt.Errorf("--hold-end must be after --hold-start")
		}
		res.Measurements, err = Gather(ctx, q, in.Run, in.Sizing.Name,
			in.HoldStart, in.HoldEnd)
		if err != nil {
			return res, err
		}
		if err := CheckComplete(f.Criteria, in, res.Measurements); err != nil {
			return res, err
		}
		report.Hosts = res.Measurements.Hosts
	}
	res.Decision = Decide(f.Criteria, in, res.Measurements)
	if tag == "" {
		tag = tagFromRunEnv(dir)
	}
	if tag != "" {
		report.Tag = tag
	}
	report.LoadHosts = loadHosts
	report.Add(res, f.Sizings)
	return res, report.Write(dir)
}
