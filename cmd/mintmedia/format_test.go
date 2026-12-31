package main

import (
	"strings"
	"testing"
	"time"

	"github.com/mtn-man/mintmedia/internal/processor"
)

func TestProcessDropCompactLine_Applied(t *testing.T) {
	res := processor.Result{
		Applied: true,
		Plan: processor.Plan{
			MainSourcePath: "/tmp/drop/All.of.Us.Strangers.2023.mkv",
			DestMainPath:   "/Volumes/media/Movies/All of Us Strangers (2023)/All of Us Strangers (2023).mp4",
		},
	}

	got := processDropCompactLine(res, 0)
	want := "SORTED   All.of.Us.Strangers.2023.mkv\n    ->   /Volumes/media/Movies/All of Us Strangers (2023)/All of Us Strangers (2023).mp4"
	if got != want {
		t.Fatalf("processDropCompactLine(applied) = %q, want %q", got, want)
	}
}

func TestProcessDropCompactLine_AppliedWithDuration(t *testing.T) {
	res := processor.Result{
		Applied: true,
		Plan: processor.Plan{
			MainSourcePath: "/tmp/drop/Some.Large.Remux.mkv",
			DestMainPath:   "/Volumes/media/Movies/Some Large Remux/Some Large Remux.mkv",
		},
	}

	got := processDropCompactLine(res, 4*time.Second)
	want := "SORTED   Some.Large.Remux.mkv\n    ->   /Volumes/media/Movies/Some Large Remux/Some Large Remux.mkv  (4s)"
	if got != want {
		t.Fatalf("processDropCompactLine(applied, 4s) = %q, want %q", got, want)
	}
}

func TestProcessDropCompactLine_Skipped(t *testing.T) {
	res := processor.Result{
		Applied: false,
		Reason:  "no main media found in directory",
		Plan: processor.Plan{
			InputPath: "/tmp/drop/Unknown.Release",
		},
	}

	got := processDropCompactLine(res, 0)
	want := "SKIPPED  Unknown.Release -- no main media found in directory"
	if got != want {
		t.Fatalf("processDropCompactLine(skipped) = %q, want %q", got, want)
	}
}

func TestPrintPlan_DuplicateLine(t *testing.T) {
	pl := processor.Plan{
		Category:       processor.CategoryMovie,
		MainSourcePath: "/tmp/drop/Get.Smart.2008.1080p.BluRay.x264-GROUP.mkv",
		DestMainPath:   "/Volumes/media/Movies/Get Smart (2008)/Get Smart (2008).mkv",
		MovieTitle:     "Get Smart (2008)",
		DupVerdict:     processor.DuplicateVerdict{Kind: processor.DuplicateExact},
	}

	out := captureStdout(t, func() { printPlan(pl) })
	if !strings.Contains(out, "Duplicate:    yes") {
		t.Fatalf("expected a Duplicate line in plan output, got:\n%s", out)
	}
}

func TestPrintPlan_DuplicateReviewLine(t *testing.T) {
	pl := processor.Plan{
		Category:       processor.CategoryMovie,
		MainSourcePath: "/tmp/drop/Interstellar.2014.mkv",
		DestMainPath:   "/Volumes/media/Movies/Interstellar (2014)/Interstellar (2014).mkv",
		MovieTitle:     "Interstellar (2014)",
		DupVerdict:     processor.DuplicateVerdict{Kind: processor.DuplicateReviewHold, Path: "/Volumes/media/Movies/Interstellar (2014)/Interstellar (2014) - 1080p.mkv"},
	}

	out := captureStdout(t, func() { printPlan(pl) })
	if !strings.Contains(out, "Duplicate:    held for review") {
		t.Fatalf("expected a held-for-review Duplicate line, got:\n%s", out)
	}
	if !strings.Contains(out, "untagged release; existing tagged copy: /Volumes/media/Movies/Interstellar (2014)/Interstellar (2014) - 1080p.mkv") {
		t.Fatalf("expected the untagged-incoming wording citing the tagged copy, got:\n%s", out)
	}
}

// TestPrintPlan_DuplicateReviewLine_TaggedIncoming covers the other hold
// direction: a resolution-tagged incoming file against an untagged library
// copy must not be described as the untagged side.
func TestPrintPlan_DuplicateReviewLine_TaggedIncoming(t *testing.T) {
	pl := processor.Plan{
		Category:       processor.CategoryMovie,
		MainSourcePath: "/tmp/drop/Interstellar.2014.1080p.mkv",
		DestMainPath:   "/Volumes/media/Movies/Interstellar (2014)/Interstellar (2014) - 1080p.mkv",
		MovieTitle:     "Interstellar (2014)",
		Resolution:     "1080p",
		DupVerdict:     processor.DuplicateVerdict{Kind: processor.DuplicateReviewHold, Path: "/Volumes/media/Movies/Interstellar (2014)/Interstellar (2014).mkv"},
	}

	out := captureStdout(t, func() { printPlan(pl) })
	if !strings.Contains(out, "held for review (1080p release; existing untagged copy: /Volumes/media/Movies/Interstellar (2014)/Interstellar (2014).mkv)") {
		t.Fatalf("expected the tagged-incoming wording citing the untagged copy, got:\n%s", out)
	}
}

func TestPrintPlan_NoDuplicateLineWhenNotDuplicate(t *testing.T) {
	pl := processor.Plan{
		Category:       processor.CategoryMovie,
		MainSourcePath: "/tmp/drop/Get.Smart.2008.1080p.BluRay.x264-GROUP.mkv",
		DestMainPath:   "/Volumes/media/Movies/Get Smart (2008)/Get Smart (2008).mkv",
		MovieTitle:     "Get Smart (2008)",
	}

	out := captureStdout(t, func() { printPlan(pl) })
	if strings.Contains(out, "Duplicate:") {
		t.Fatalf("expected no Duplicate line in plan output, got:\n%s", out)
	}
}

func TestPrintPlan_AlongsideLine(t *testing.T) {
	pl := processor.Plan{
		Category:       processor.CategoryMovie,
		MainSourcePath: "/tmp/drop/Interstellar.2014.2160p.BluRay.mkv",
		DestMainPath:   "/Volumes/media/Movies/Interstellar (2014)/Interstellar (2014) - 2160p.mkv",
		DestRadix:      "Interstellar (2014) - 2160p",
		MovieTitle:     "Interstellar (2014)",
		Resolution:     "2160p",
		DupVerdict:     processor.DuplicateVerdict{Kind: processor.DuplicateSortAlong, Path: "/Volumes/media/Movies/Interstellar (2014)/Interstellar (2014) - 1080p.mkv"},
	}

	out := captureStdout(t, func() { printPlan(pl) })
	if !strings.Contains(out, "Alongside:    /Volumes/media/Movies/Interstellar (2014)/Interstellar (2014) - 1080p.mkv (existing, kept)") {
		t.Fatalf("expected an Alongside line citing the existing copy, got:\n%s", out)
	}
	if strings.Contains(out, "Duplicate:") {
		t.Fatalf("a sort-alongside plan is not a duplicate; got a Duplicate line:\n%s", out)
	}
}

func TestPrintPlan_NoAlongsideLineWhenEmpty(t *testing.T) {
	pl := processor.Plan{
		Category:       processor.CategoryMovie,
		MainSourcePath: "/tmp/drop/Interstellar.2014.2160p.BluRay.mkv",
		DestMainPath:   "/Volumes/media/Movies/Interstellar (2014)/Interstellar (2014) - 2160p.mkv",
		MovieTitle:     "Interstellar (2014)",
	}

	out := captureStdout(t, func() { printPlan(pl) })
	if strings.Contains(out, "Alongside:") {
		t.Fatalf("expected no Alongside line, got:\n%s", out)
	}
}

func TestPrintPlan_ResolutionLine(t *testing.T) {
	pl := processor.Plan{
		Category:       processor.CategoryMovie,
		MainSourcePath: "/tmp/drop/Interstellar.2014.1080p.BluRay.mkv",
		DestMainPath:   "/Volumes/media/Movies/Interstellar (2014)/Interstellar (2014) - 1080p.mkv",
		DestRadix:      "Interstellar (2014) - 1080p",
		MovieTitle:     "Interstellar (2014)",
		Resolution:     "1080p",
	}

	out := captureStdout(t, func() { printPlan(pl) })
	if !strings.Contains(out, "Resolution:   1080p") {
		t.Fatalf("expected a Resolution line in plan output, got:\n%s", out)
	}
}

func TestPrintPlan_NoResolutionLineWhenEmpty(t *testing.T) {
	pl := processor.Plan{
		Category:       processor.CategoryMovie,
		MainSourcePath: "/tmp/drop/Interstellar.2014.BluRay.mkv",
		DestMainPath:   "/Volumes/media/Movies/Interstellar (2014)/Interstellar (2014).mkv",
		DestRadix:      "Interstellar (2014)",
		MovieTitle:     "Interstellar (2014)",
	}

	out := captureStdout(t, func() { printPlan(pl) })
	if strings.Contains(out, "Resolution:") {
		t.Fatalf("expected no Resolution line in plan output, got:\n%s", out)
	}
}

func TestProcessDropSummaryLine(t *testing.T) {
	tests := []struct {
		name string
		sum  ProcessDropSummary
		want string
	}{
		{
			name: "all fields",
			sum: ProcessDropSummary{
				Applied: 7,
				Skipped: 2,
				Errors:  1,
				Elapsed: 3*time.Minute + 14*time.Second + 250*time.Millisecond,
			},
			want: "INFO     10 files -- 7 sorted, 2 skipped, 1 error (3m14s)",
		},
		{
			name: "clean run",
			sum: ProcessDropSummary{
				Applied: 3,
				Elapsed: 62 * time.Second,
			},
			want: "INFO     3 files -- 3 sorted (1m2s)",
		},
		{
			name: "single file",
			sum: ProcessDropSummary{
				Applied: 1,
				Elapsed: 5 * time.Second,
			},
			want: "INFO     1 file -- 1 sorted (5s)",
		},
		{
			name: "multiple errors",
			sum: ProcessDropSummary{
				Applied: 2,
				Errors:  2,
				Elapsed: 10 * time.Second,
			},
			want: "INFO     4 files -- 2 sorted, 2 errors (10s)",
		},
		{
			name: "one needs review",
			sum: ProcessDropSummary{
				Applied:     3,
				NeedsReview: 1,
				Elapsed:     4 * time.Second,
			},
			want: "INFO     4 files -- 3 sorted, 1 needs review (4s)",
		},
		{
			name: "skipped and needs review are separate",
			sum: ProcessDropSummary{
				Applied:     10,
				Skipped:     2,
				NeedsReview: 3,
				Elapsed:     3 * time.Second,
			},
			want: "INFO     15 files -- 10 sorted, 2 skipped, 3 need review (3s)",
		},
		{
			name: "season pack",
			sum: ProcessDropSummary{
				Applied: 8,
				Elapsed: 6*time.Minute + 2*time.Second,
			},
			want: "INFO     8 files -- 8 sorted (6m2s)",
		},
		{
			name: "sub-second duration still shown",
			sum: ProcessDropSummary{
				Applied: 1,
				Elapsed: 400 * time.Millisecond,
			},
			want: "INFO     1 file -- 1 sorted (0.4s)",
		},
		{
			name: "very fast duration shown with millisecond precision",
			sum: ProcessDropSummary{
				Applied: 76,
				Elapsed: 43 * time.Millisecond,
			},
			want: "INFO     76 files -- 76 sorted (0.043s)",
		},
		{
			name: "folder needing review is not counted as a file",
			sum: ProcessDropSummary{
				Applied:           1,
				FoldersNeedReview: 1,
				Elapsed:           200 * time.Millisecond,
			},
			want: "INFO     1 file -- 1 sorted, 1 folder needs review (0.2s)",
		},
		{
			name: "files and folders needing review are listed separately",
			sum: ProcessDropSummary{
				Applied:           2,
				NeedsReview:       1,
				FoldersNeedReview: 2,
				Elapsed:           time.Second,
			},
			want: "INFO     3 files -- 2 sorted, 1 needs review, 2 folders need review (1s)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := processDropSummaryLine(tt.sum)
			if got != tt.want {
				t.Fatalf("processDropSummaryLine() = %q, want %q", got, tt.want)
			}
		})
	}
}
