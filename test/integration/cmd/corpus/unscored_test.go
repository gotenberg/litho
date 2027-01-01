package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReportUnscored(t *testing.T) {
	t.Parallel()
	board := &Scoreboard{Corpora: []*CorpusReport{
		{Name: "litho/html", Features: []*FeatureReport{{Name: "diff", NoGolden: true}, {Name: "targets", Mismatched: 1}}},
		{Name: "litho/pdf", Features: []*FeatureReport{{Name: "text", NoGolden: true}}},
		{Name: "poi/docx", Features: []*FeatureReport{{Name: "diff", LoadError: "stale references"}}},
		{Name: "poi/xlsx", Features: []*FeatureReport{{Name: "diff", Skipped: 4}}},
	}}
	const failed = ": asked for and nothing scored (is it prepared, and does it have the feature?)\n"
	for _, tc := range []struct {
		name     string
		patterns []string
		fails    bool
		want     string
	}{
		{"every corpus", nil, false, ""},
		{"a corpus with a mismatch", []string{"litho/html"}, false, ""},
		{"a source with one scored corpus", []string{"litho"}, false, "litho: nothing scored in litho/pdf\n"},
		{"a glob with one scored corpus", []string{"*/*"}, false, "*/*: nothing scored in litho/pdf, poi/docx, poi/xlsx\n"},
		{"a corpus without goldens beside a scored one", []string{"litho/html", "litho/pdf"}, true, "litho/pdf" + failed},
		{"a source that failed to load or skipped it all", []string{"poi"}, true, "poi" + failed},
		{"a corpus the run dropped", []string{"resvg"}, true, "resvg" + failed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out strings.Builder
			if got := reportUnscored(&out, board, tc.patterns); got != tc.fails {
				t.Errorf("reportUnscored = %t, want %t", got, tc.fails)
			}
			if out.String() != tc.want {
				t.Errorf("wrote %q, want %q", out.String(), tc.want)
			}
		})
	}
}

func TestScoringCommandsFailWhenNothingIsScored(t *testing.T) {
	// A feature no corpus has keeps the runs instant with or without the
	// testdata, as in TestBuildScoreboardRefusesAnInterruptedRun.
	t.Chdir(filepath.Join("..", "..", "..", ".."))
	path := filepath.Join(t.TempDir(), "baseline.json")
	before, err := os.ReadFile(defaultBaselinePath())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, before, 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--corpus=litho", "--feature=no-such-feature", "--report-dir="}

	if rc := runRun(context.Background(), args); rc != 1 {
		t.Errorf("run exited %d, want 1", rc)
	}
	if rc := runCheck(context.Background(), append(args, "--baseline="+path)); rc != 1 {
		t.Errorf("check exited %d, want 1", rc)
	}
	if rc := runBaseline(context.Background(), append(args, "--output="+path)); rc != 1 {
		t.Errorf("baseline exited %d, want 1", rc)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Error("baseline rewrote the file though it scored nothing")
	}
}
