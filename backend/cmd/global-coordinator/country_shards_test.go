package main

import (
	"io"
	"testing"
)

func TestRunCountryShardsRefusesAWrongCommandLine(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"delete", "-table", "t.json"},
		{"apply"},
		{"check", "-table", "t.json", "extra"},
		{"apply", "-unknown"},
	} {
		if code := runCountryShards(args, io.Discard, io.Discard); code != 2 {
			t.Errorf("%q exited %d, want 2", args, code)
		}
	}
	if code := runCountryShards(
		[]string{"check", "-table", "missing.json"}, io.Discard, io.Discard,
	); code != 1 {
		t.Errorf("an unreadable table exited %d, want 1", code)
	}
}
