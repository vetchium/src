package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"

	"backend/internal/countrytable"
	"backend/internal/db"
	"backend/internal/globalcoordinator"
	"backend/internal/globaldirectory"
)

const countryShardsCommand = "country-shards"

// runCountryShards is the operator command of CS-TAB-003. It exits 2 for a
// wrong command line and 1 for any failure or difference.
func runCountryShards(args []string, stdout, stderr io.Writer) int {
	const usage = "usage: global-coordinator country-shards apply|check -table <file>"
	if len(args) == 0 || (args[0] != "apply" && args[0] != "check") {
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}
	flags := flag.NewFlagSet(countryShardsCommand, flag.ContinueOnError)
	flags.SetOutput(stderr)
	path := flags.String("table", "", "country table file")
	if err := flags.Parse(args[1:]); err != nil || *path == "" || flags.NArg() > 0 {
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}
	if err := countryShards(context.Background(), args[0], *path, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, "country-shards "+args[0]+":", err)
		return 1
	}
	return 0
}

func countryShards(
	ctx context.Context, action, path string, stdout io.Writer,
) error {
	table, err := countrytable.Load(path)
	if err != nil {
		return err
	}
	config, err := globalcoordinator.LoadConfig()
	if err != nil {
		return err
	}
	databaseURL, err := config.Database.URL()
	if err != nil {
		return err
	}
	pool, err := db.Connect(ctx, databaseURL, 1, slog.New(slog.DiscardHandler))
	if err != nil {
		return err
	}
	defer pool.Close()
	service := globaldirectory.New(pool, config.IdentityDigestKeyID)

	if action == "apply" {
		added, err := service.ApplyCountryShards(ctx, table)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "added %d country_shard rows\n", added)
		return err
	}
	diff, err := service.CheckCountryShards(ctx, table)
	if err != nil {
		return err
	}
	for _, pair := range diff.Missing {
		_, _ = fmt.Fprintf(stdout, "missing from the directory: %s in %s\n",
			pair.Country, pair.TenantID)
	}
	for _, pair := range diff.Extra {
		_, _ = fmt.Fprintf(stdout, "not in the country table: %s in %s\n",
			pair.Country, pair.TenantID)
	}
	if len(diff.Missing)+len(diff.Extra) > 0 {
		return fmt.Errorf("the directory and the country table differ")
	}
	_, err = fmt.Fprintln(stdout, "the directory matches the country table")
	return err
}
