package processor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mtn-man/mintmedia/internal/logging"
)

func TestPlan_TableDriven(t *testing.T) {

	type tc struct {
		name      string
		setup     func(t *testing.T, p *processorImpl) (inputPath string)
		check     func(t *testing.T, p *processorImpl, inputPath string, pl Plan, err error)
		checkMany func(t *testing.T, p *processorImpl, inputPath string, plans []Plan, err error)
	}

	cases := []tc{
		{
			name: "ShowFile_Sherlock_S04E00_AllowsEpisodeZero",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Sherlock.S04E00.The.Abominable.Bride.2016.1080p.x265.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "Sherlock" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Sherlock")
				}
				if pl.Season != 4 || pl.Episode != 0 {
					t.Fatalf("Season/Episode = %d/%d, want 4/0", pl.Season, pl.Episode)
				}
				if pl.DestRadix != "Sherlock - S04E00" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Sherlock - S04E00")
				}
			},
		},
		{
			// A period between season and episode, no zero-padding -- a real
			// release-naming variant reSeasonEpisode didn't tolerate before
			// (only a space). Motivating example: "The Magicians" episodes
			// shaped exactly like this.
			name: "ShowFile_DotDelimitedSeasonEpisode_NoZeroPad",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "The Magicians - S5.E1 - Do Something Crazy.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "The Magicians" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "The Magicians")
				}
				if pl.Season != 5 || pl.Episode != 1 {
					t.Fatalf("Season/Episode = %d/%d, want 5/1", pl.Season, pl.Episode)
				}
				if pl.DestRadix != "The Magicians - S05E01" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "The Magicians - S05E01")
				}
			},
		},
		{
			name: "ShowFile_StrangerThings_S05E08_WithSubtitle",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Stranger.Things.S05E08.1080p.HEVC.x265-MeGusta[EZTVx.to].mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")

				// Associated subtitle with language tag
				sub := filepath.Join(p.cfg.DropFolder, "Stranger.Things.S05E08.1080p.HEVC.x265-MeGusta[EZTVx.to].en.srt")
				writeFile(t, sub, "sub")

				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}

				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "Stranger Things" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Stranger Things")
				}
				if pl.Season != 5 || pl.Episode != 8 {
					t.Fatalf("Season/Episode = %d/%d, want 5/8", pl.Season, pl.Episode)
				}

				wantRadix := "Stranger Things - S05E08"
				if pl.DestRadix != wantRadix {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, wantRadix)
				}

				if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "Stranger Things")) {
					t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, p.cfg.ShowsDir)
				}
				if !strings.HasSuffix(pl.DestDir, "Season 05") {
					t.Fatalf("DestDir = %q, want suffix %q", pl.DestDir, "Season 05")
				}
				if !strings.HasSuffix(pl.DestMainPath, wantRadix+".mkv") {
					t.Fatalf("DestMainPath = %q, want suffix %q", pl.DestMainPath, wantRadix+".mkv")
				}

				// Associated mapping should include the subtitle, renamed to radix.en.srt
				sub := filepath.Join(p.cfg.DropFolder, "Stranger.Things.S05E08.1080p.HEVC.x265-MeGusta[EZTVx.to].en.srt")
				found := false
				for _, mv := range pl.Associated {
					if mv.Kind != "associated" {
						continue
					}
					if mv.Source == sub {
						found = true
						if !strings.HasSuffix(mv.Dest, wantRadix+".en.srt") {
							t.Fatalf("Associated dest = %q, want suffix %q", mv.Dest, wantRadix+".en.srt")
						}
					}
				}
				if !found {
					t.Fatalf("expected associated move for %q", sub)
				}
			},
		},
		{
			name: "ShowFolder_SeasonPack_ProcessesSubfolders",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "Sherlock.Season.1-4.S01-S04.1080p.10bit.BluRay.5.1.x265.HEVC-MZABI")
				season01 := filepath.Join(root, "Season 01")
				season04 := filepath.Join(root, "Season 04")
				writeFile(t, filepath.Join(season01, "Sherlock.S01E01.1080p.x265.mkv"), "dummy")
				writeFile(t, filepath.Join(season04, "Sherlock.S04E00.1080p.x265.mkv"), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, inputPath string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 2 {
					t.Fatalf("expected 2 plans, got %d", len(plans))
				}

				want := map[string]struct{}{
					filepath.Join(inputPath, "Season 01", "Sherlock.S01E01.1080p.x265.mkv"): {},
					filepath.Join(inputPath, "Season 04", "Sherlock.S04E00.1080p.x265.mkv"): {},
				}

				for _, pl := range plans {
					if pl.Category != CategoryShow {
						t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
					}
					if pl.ShowName != "Sherlock" {
						t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Sherlock")
					}
					if _, ok := want[pl.MainSourcePath]; !ok {
						t.Fatalf("unexpected plan for %q", pl.MainSourcePath)
					}
				}
			},
		},
		{
			name: "ShowFolder_SeasonPack_HintFallback_NoShowInFilename",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "Sherlock.Season.1-4.S01-S04")
				writeFile(t, filepath.Join(root, "S01E01.mkv"), "dummy")
				writeFile(t, filepath.Join(root, "S01E02.mkv"), "dummy")
				return root
			},
			checkMany: func(t *testing.T, p *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 2 {
					t.Fatalf("expected 2 plans, got %d", len(plans))
				}
				for _, pl := range plans {
					if pl.Category != CategoryShow {
						t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
					}
					if pl.ShowName != "Sherlock" {
						t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Sherlock")
					}
					if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "Sherlock")) {
						t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, p.cfg.ShowsDir)
					}
				}
			},
		},
		{
			name: "ShowFolder_SeasonWordWithEpisodeWord_CategorizesAndParsesAsShow",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(
					p.cfg.DropFolder,
					"Planet Earth II (2016) - Season 1 - (1080p DS4K BluRay x265 10-bit HDR AAC 5.1) [WeSLeY]",
				)
				mainName := "Planet Earth II (2016) - Episode 1 - Islands (1080p DS4K BluRay x265 10-bit HDR AAC 5.1) [WeSLeY].mkv"
				writeFile(t, filepath.Join(root, mainName), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 1 {
					t.Fatalf("expected 1 plan, got %d", len(plans))
				}

				pl := plans[0]
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "Planet Earth II" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Planet Earth II")
				}
				if pl.ShowYear != "2016" {
					t.Fatalf("ShowYear = %q, want %q", pl.ShowYear, "2016")
				}
				if pl.Season != 1 || pl.Episode != 1 {
					t.Fatalf("Season/Episode = %d/%d, want 1/1", pl.Season, pl.Episode)
				}
				if pl.DestRadix != "Planet Earth II (2016) - S01E01" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Planet Earth II (2016) - S01E01")
				}
				if !strings.HasSuffix(pl.DestDir, "Season 01") {
					t.Fatalf("DestDir = %q, want suffix %q", pl.DestDir, "Season 01")
				}
			},
		},
		{
			name: "ShowFolder_SingleSeason_NxNN_UnderscoreDelimited",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "X-Men TAS [HQ] Season 1 [vpc]")
				mainName := "x-men_-_1x01_-_night_of_the_sentinels_-_part_1_[vpc].avi"
				writeFile(t, filepath.Join(root, mainName), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 1 {
					t.Fatalf("expected 1 plan, got %d", len(plans))
				}

				pl := plans[0]
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				// The NxNN token alone carries both season and episode, so
				// parseShowFromName succeeds directly on the filename (which
				// only says "x-men", not "TAS") without ever needing the
				// folder hint -- this matches how these files are actually
				// named in the wild.
				if pl.ShowName != "X-Men" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "X-Men")
				}
				if pl.Season != 1 || pl.Episode != 1 {
					t.Fatalf("Season/Episode = %d/%d, want 1/1", pl.Season, pl.Episode)
				}
			},
		},
		{
			name: "ShowFolder_SingleSeason_BareDigitSEE",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "X-Men TAS [HQ] Season 2 [dummy]")
				mainName := "X-Men TAS 201 'Til Death Do Us Part 1of2 [dummy].avi"
				writeFile(t, filepath.Join(root, mainName), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 1 {
					t.Fatalf("expected 1 plan, got %d", len(plans))
				}

				pl := plans[0]
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "X-Men Tas" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "X-Men Tas")
				}
				if pl.Season != 2 || pl.Episode != 1 {
					t.Fatalf("Season/Episode = %d/%d, want 2/1", pl.Season, pl.Episode)
				}
			},
		},
		{
			name: "ShowFolder_SingleSeason_BareDigitSEE_UnderscoreDelimited",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				// Same old-school underscore-delimited naming convention as
				// the NxNN case above, but using bare concatenated digits
				// instead. reBareSeasonEpisode originally used \b, which
				// (like reSeasonEpisodeX before it was fixed) silently fails
				// to match across underscore delimiters, since underscore is
				// a \w character.
				root := filepath.Join(p.cfg.DropFolder, "Show Season 2 [dummy]")
				mainName := "show_-_201_-_title.avi"
				writeFile(t, filepath.Join(root, mainName), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 1 {
					t.Fatalf("expected 1 plan, got %d", len(plans))
				}

				pl := plans[0]
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.Season != 2 || pl.Episode != 1 {
					t.Fatalf("Season/Episode = %d/%d, want 2/1", pl.Season, pl.Episode)
				}
			},
		},
		{
			name: "ShowFolder_SingleSeason_BareDigitSEE_TwoDigitEpisode",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "X-Men TAS [HQ] Season 5 [dummy]")
				mainName := "X-Men TAS 514 Graduation Day [dummy].avi"
				writeFile(t, filepath.Join(root, mainName), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 1 {
					t.Fatalf("expected 1 plan, got %d", len(plans))
				}

				pl := plans[0]
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.Season != 5 || pl.Episode != 14 {
					t.Fatalf("Season/Episode = %d/%d, want 5/14", pl.Season, pl.Episode)
				}
			},
		},
		{
			name: "ShowFolder_MixedNumberingAcrossSeasons_ReconcilesToOneShowName",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "X-Men TAS [HQ] Season 1-5")
				writeFile(t, filepath.Join(root, "X-Men TAS [HQ] Season 1 [vpc]", "x-men_-_1x01_-_night_of_the_sentinels_-_part_1_[vpc].avi"), "dummy")
				writeFile(t, filepath.Join(root, "X-Men TAS [HQ] Season 2 [dummy]", "X-Men TAS 201 'Til Death Do Us Part 1of2 [dummy].avi"), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 2 {
					t.Fatalf("expected 2 plans, got %d", len(plans))
				}

				// Season 1's filename is self-sufficient (the "1x01" token
				// carries both season and episode on its own), while Season
				// 2's bare "201" can only resolve via the folder hint. Left
				// unreconciled, these would parse to two different show
				// names ("X-Men" vs "X-Men Tas") and split one show across
				// two folders. Both must land under the same show name.
				names := make(map[string]int)
				for _, pl := range plans {
					if pl.Category != CategoryShow {
						t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
					}
					names[pl.ShowName]++
				}
				if len(names) != 1 {
					t.Fatalf("expected all plans to share one ShowName, got %v", names)
				}
			},
		},
		{
			name: "ShowFolder_YearOnOneSiblingOnly_ReconciledAcrossBatch",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "Firefly Season 1-2")
				writeFile(t, filepath.Join(root, "Firefly Season 1", "Firefly.2002.1x01.Title.mkv"), "dummy")
				writeFile(t, filepath.Join(root, "Firefly Season 2", "Firefly 201 Other Title.avi"), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 2 {
					t.Fatalf("expected 2 plans, got %d", len(plans))
				}

				// Both files already agree on ShowName ("Firefly"), but only
				// the first's filename carries a year. A year is more
				// information than no year, so both must resolve to the same
				// year and land in the same destination folder -- otherwise
				// "Firefly (2002)/" and "Firefly/" would silently split one
				// show across two folders despite sharing a ShowName.
				dests := make(map[string]int)
				for _, pl := range plans {
					if pl.ShowYear != "2002" {
						t.Fatalf("ShowYear = %q, want %q", pl.ShowYear, "2002")
					}
					dests[filepath.Dir(pl.DestDir)]++
				}
				if len(dests) != 1 {
					t.Fatalf("expected both plans under one show folder, got %v", dests)
				}
			},
		},
		{
			name: "ShowFolder_GenuinelyConflictingYears_LeftUnreconciled",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "Show Season 1-2")
				writeFile(t, filepath.Join(root, "Show Season 1", "Show.1999.1x01.Title.mkv"), "dummy")
				writeFile(t, filepath.Join(root, "Show Season 2", "Show.2005.2x01.Title.mkv"), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 2 {
					t.Fatalf("expected 2 plans, got %d", len(plans))
				}

				// Two siblings each carry their own distinct, real year --
				// a genuine ambiguity with no objectively "right" answer, so
				// each file's own parse must be left alone rather than
				// forcibly guessed at.
				years := make(map[string]int)
				for _, pl := range plans {
					years[pl.ShowYear]++
				}
				if len(years) != 2 || years["1999"] != 1 || years["2005"] != 1 {
					t.Fatalf("expected years 1999 and 2005 preserved independently, got %v", years)
				}
			},
		},
		{
			name: "ShowFolder_BareDigitSEE_StrayEarlierNumberNotBlocking",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "Show Season 2 [dummy]")
				mainName := "Show - Anniversary 300 Cut - 201 Title [dummy].avi"
				writeFile(t, filepath.Join(root, mainName), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 1 {
					t.Fatalf("expected 1 plan, got %d", len(plans))
				}

				// The stray "300" earlier in the filename doesn't match the
				// folder's trusted season (2), so it must not block the
				// real "201" token later in the name from being found.
				pl := plans[0]
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.Season != 2 || pl.Episode != 1 {
					t.Fatalf("Season/Episode = %d/%d, want 2/1", pl.Season, pl.Episode)
				}
			},
		},
		{
			name: "ShowFolder_BareDigitSEE_AmbiguousCandidates_Skipped",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "Show Season 2 [dummy]")
				mainName := "Show 201 vs 245 Title [dummy].avi"
				writeFile(t, filepath.Join(root, mainName), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				// Two candidate tokens ("201" and "245") both match the
				// folder's trusted season (2) -- which one is the real
				// episode code is genuinely ambiguous, so the file must be
				// skipped and reported rather than guessed at.
				var ppe *PartialPlanError
				if !errors.As(err, &ppe) {
					t.Fatalf("expected PartialPlanError, got %v (plans=%v)", err, plans)
				}
				if len(ppe.Issues) != 1 {
					t.Fatalf("expected 1 skipped issue, got %d", len(ppe.Issues))
				}
			},
		},
		{
			name: "ShowFolder_MovieInsideSeasonFolder_SkippedNotMisfiled",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				// A movie file happens to sit inside a folder literally
				// named "Season N" (e.g. a bonus-feature folder). The
				// folder's singular-season hint forces this file to be
				// planned as a show, but it doesn't parse as an episode by
				// any method -- it must be skipped and reported for human
				// review, not silently misfiled as a garbage "movie" or
				// "show".
				root := filepath.Join(p.cfg.DropFolder, "Bonus Season 2 Movie")
				mainName := "101 Dalmations 1961 720p BluRay.mkv"
				writeFile(t, filepath.Join(root, mainName), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				var ppe *PartialPlanError
				if !errors.As(err, &ppe) {
					t.Fatalf("expected PartialPlanError, got %v (plans=%v)", err, plans)
				}
				if len(ppe.Issues) != 1 {
					t.Fatalf("expected 1 skipped issue, got %d", len(ppe.Issues))
				}
				var pse *ParseShowError
				if !errors.As(ppe.Issues[0].Err, &pse) {
					t.Fatalf("expected *ParseShowError, got %v", ppe.Issues[0].Err)
				}
			},
		},
		{
			name: "ShowFolder_MovieWithBracketTagPrefix_StillSkippedNotMisfiled",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				// Same as ShowFolder_MovieInsideSeasonFolder_SkippedNotMisfiled,
				// but with a release-group bracket tag before the catalog
				// number. The movie-shape guard must see past this noise --
				// it previously only recognized the catalog number as
				// "leading" when it sat at literal byte offset 0.
				root := filepath.Join(p.cfg.DropFolder, "Bonus Season 1 Movie")
				mainName := "[GRP] 101 Dalmations 1961.mkv"
				writeFile(t, filepath.Join(root, mainName), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				var ppe *PartialPlanError
				if !errors.As(err, &ppe) {
					t.Fatalf("expected PartialPlanError, got %v (plans=%v)", err, plans)
				}
				if len(ppe.Issues) != 1 {
					t.Fatalf("expected 1 skipped issue, got %d", len(ppe.Issues))
				}
			},
		},
		{
			name: "SingleFile_ParentFolderSeasonHint_NotLeaked",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				// Processing this file directly (not its containing
				// directory) -- single-file mode passes an empty showHint
				// specifically to judge the file on its own name. It must
				// not pick up "MyShow" from its immediate parent directory
				// just because that directory happens to look like a season
				// folder; with no title of its own, this file genuinely
				// doesn't have enough info and should fail to parse rather
				// than guess from surrounding folder context it was never
				// asked to consider.
				src := filepath.Join(p.cfg.DropFolder, "MyShow Season 5", "S02E01.mkv")
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				var pse *ParseShowError
				if !errors.As(err, &pse) {
					t.Fatalf("expected *ParseShowError, got %v (plan=%+v)", err, pl)
				}
			},
		},
		{
			name: "ShowFolder_BareDigitSEE_UnrelatedYearBeforeMatch_NotMisparsedAsMovie",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				// The bracketed "[2020]" tag is an unrelated upload/release
				// date, not a movie release year -- it sits BEFORE the bare
				// episode code, not after it. The movie-catalog-number guard
				// must only reject a year that appears after the matched
				// digits (the "101.Dalmations.1961..." shape); a coincidental
				// year earlier in the filename must not count.
				root := filepath.Join(p.cfg.DropFolder, "Show Season 2 [dummy]")
				mainName := "[2020] 201 Title.avi"
				writeFile(t, filepath.Join(root, mainName), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 1 {
					t.Fatalf("expected 1 plan, got %d", len(plans))
				}

				pl := plans[0]
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.Season != 2 || pl.Episode != 1 {
					t.Fatalf("Season/Episode = %d/%d, want 2/1", pl.Season, pl.Episode)
				}
			},
		},
		{
			name: "MovieFile_BareDigitPrefixBeforeYear_NotMisparsedAsEpisode",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "101.Dalmations.1961.720p.BluRay.x264-x0r.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryMovie {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryMovie)
				}
			},
		},
		{
			name: "ShowFolder_SeasonPack_PartialSkip_UnparseableFile",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "Sherlock.Season.1-4.S01-S04")
				writeFile(t, filepath.Join(root, "S01E01.mkv"), "dummy")
				writeFile(t, filepath.Join(root, "Episode01.mkv"), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, inputPath string, plans []Plan, err error) {
				t.Helper()

				var partial *PartialPlanError
				if !errors.As(err, &partial) {
					t.Fatalf("expected PartialPlanError, got %v", err)
				}
				if len(plans) != 1 {
					t.Fatalf("expected 1 plan, got %d", len(plans))
				}
				if plans[0].DeleteEmptyInputDir {
					t.Fatalf("DeleteEmptyInputDir = true, want false")
				}
				if partial == nil || len(partial.Issues) != 1 {
					t.Fatalf("expected 1 issue, got %v", partial)
				}
				wantPath := filepath.Join(inputPath, "Episode01.mkv")
				if partial.Issues[0].Path != wantPath {
					t.Fatalf("issue path = %q, want %q", partial.Issues[0].Path, wantPath)
				}
			},
		},
		{
			name: "ShowFolder_SeasonPack_HintYear_UsedWhenFilenameHasNoYear",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "Sherlock.2010.Season.1-4.S01-S04")
				writeFile(t, filepath.Join(root, "S01E01.mkv"), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 1 {
					t.Fatalf("expected 1 plan, got %d", len(plans))
				}
				if plans[0].ShowYear != "2010" {
					t.Fatalf("ShowYear = %q, want %q", plans[0].ShowYear, "2010")
				}
			},
		},
		{
			name: "ShowFolder_SeasonPack_FilenameYear_WinsOverHintYear",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "Sherlock.2010.Season.1-4.S01-S04")
				writeFile(t, filepath.Join(root, "Sherlock.2017.S01E01.mkv"), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 1 {
					t.Fatalf("expected 1 plan, got %d", len(plans))
				}
				if plans[0].ShowYear != "2017" {
					t.Fatalf("ShowYear = %q, want %q", plans[0].ShowYear, "2017")
				}
			},
		},
		{
			name: "ShowFolder_SeasonPack_HintYear_NoLeakIntoFilename",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "Sherlock.2010.Season.1-4.S01-S04")
				writeFile(t, filepath.Join(root, "S01E01.mkv"), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 1 {
					t.Fatalf("expected 1 plan, got %d", len(plans))
				}
				if plans[0].ShowYear != "2010" {
					t.Fatalf("ShowYear = %q, want %q", plans[0].ShowYear, "2010")
				}
				if plans[0].DestRadix != "Sherlock - S01E01" {
					t.Fatalf("DestRadix = %q, want %q", plans[0].DestRadix, "Sherlock - S01E01")
				}
			},
		},
		{
			name: "ShowFolder_SeasonPack_FilenameYear_KeptInFilename",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "Sherlock.2010.Season.1-4.S01-S04")
				writeFile(t, filepath.Join(root, "Sherlock.2017.S01E01.mkv"), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 1 {
					t.Fatalf("expected 1 plan, got %d", len(plans))
				}
				if plans[0].ShowYear != "2017" {
					t.Fatalf("ShowYear = %q, want %q", plans[0].ShowYear, "2017")
				}
				if plans[0].DestRadix != "Sherlock (2017) - S01E01" {
					t.Fatalf("DestRadix = %q, want %q", plans[0].DestRadix, "Sherlock (2017) - S01E01")
				}
			},
		},
		{
			name: "ShowFile_YearWithNoYearFolder_DropsYear",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "Sherlock"))

				name := "Sherlock 2010 S01E01 1080p x265-ELiTE[EZTVx.to].mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.ShowYear != "" {
					t.Fatalf("ShowYear = %q, want empty", pl.ShowYear)
				}
				if pl.DestRadix != "Sherlock - S01E01" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Sherlock - S01E01")
				}
				if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "Sherlock")) {
					t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, p.cfg.ShowsDir)
				}
			},
		},
		{
			name: "ShowFolder_SeasonPack_ConflictingYear_FilenameWins",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "Sherlock.2010.Season.1-4.S01-S04")
				writeFile(t, filepath.Join(root, "Sherlock.2014.S01E02.mkv"), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 1 {
					t.Fatalf("expected 1 plan, got %d", len(plans))
				}
				if plans[0].ShowYear != "2014" {
					t.Fatalf("ShowYear = %q, want %q", plans[0].ShowYear, "2014")
				}
			},
		},
		{
			name: "ShowFile_StrangerThings_S05E07_WithEpisodeTitleNoise",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Stranger.Things.S05E07.Chapter.Seven.The.Bridge.1080p.HEVC.x265-MeGusta[EZTVx.to].mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}

				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "Stranger Things" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Stranger Things")
				}
				if pl.Season != 5 || pl.Episode != 7 {
					t.Fatalf("Season/Episode = %d/%d, want 5/7", pl.Season, pl.Episode)
				}
				if pl.DestRadix != "Stranger Things - S05E07" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Stranger Things - S05E07")
				}
			},
		},
		{
			name: "ShowFile_CopenhagenTest_S01E01",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "The.Copenhagen.Test.S01E01.1080p.HEVC.x265-MeGusta[EZTVx.to].mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}

				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "The Copenhagen Test" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "The Copenhagen Test")
				}
				if pl.Season != 1 || pl.Episode != 1 {
					t.Fatalf("Season/Episode = %d/%d, want 1/1", pl.Season, pl.Episode)
				}
				if pl.DestRadix != "The Copenhagen Test - S01E01" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "The Copenhagen Test - S01E01")
				}
			},
		},
		{
			name: "ShowFile_Invincible_S00E01_Special",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "invincible.2021.s00e01.presenting.atom.eve.special.episode.1080p.web.h264-nhtfs.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "Invincible" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Invincible")
				}
				if pl.Season != 0 || pl.Episode != 1 {
					t.Fatalf("Season/Episode = %d/%d, want 0/1", pl.Season, pl.Episode)
				}
				if pl.DestRadix != "Invincible (2021) - S00E01" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Invincible (2021) - S00E01")
				}
			},
		},
		{
			name: "ShowFile_Fallout_2024_S02E04",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Fallout 2024 S02E04 1080p x265-ELiTE[EZTVx.to].mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}

				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "Fallout" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Fallout")
				}
				if pl.ShowYear != "2024" {
					t.Fatalf("ShowYear = %q, want %q", pl.ShowYear, "2024")
				}
				if pl.Season != 2 || pl.Episode != 4 {
					t.Fatalf("Season/Episode = %d/%d, want 2/4", pl.Season, pl.Episode)
				}
				if pl.DestRadix != "Fallout (2024) - S02E04" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Fallout (2024) - S02E04")
				}
			},
		},
		{
			name: "ShowFile_Fallout_YearPrefersNoYearFolder",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "Fallout"))

				name := "Fallout 2024 S02E07 1080p x265-ELiTE[EZTVx.to].mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.ShowName != "Fallout" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Fallout")
				}
				if pl.ShowYear != "" {
					t.Fatalf("ShowYear = %q, want empty", pl.ShowYear)
				}
				if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "Fallout")) {
					t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, p.cfg.ShowsDir)
				}
			},
		},
		{
			name: "ShowFile_TheBear_YearInParens_PrefersNoYearFolder",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "The Bear"))

				name := "The Bear (2022) - S02E01 - Beef (1080p HULU WEB-DL x265 Silence).mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.ShowName != "The Bear" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "The Bear")
				}
				if pl.ShowYear != "" {
					t.Fatalf("ShowYear = %q, want empty", pl.ShowYear)
				}
				if pl.DestRadix != "The Bear - S02E01" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "The Bear - S02E01")
				}
				if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "The Bear")) {
					t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, p.cfg.ShowsDir)
				}
			},
		},
		{
			name: "ShowFile_TheBear_YearInParens_CreatesYearFolder",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "The Bear (2022) - S02E01 - Beef (1080p HULU WEB-DL x265 Silence).mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.ShowName != "The Bear" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "The Bear")
				}
				if pl.ShowYear != "2022" {
					t.Fatalf("ShowYear = %q, want %q", pl.ShowYear, "2022")
				}
				if pl.DestRadix != "The Bear (2022) - S02E01" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "The Bear (2022) - S02E01")
				}
				if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "The Bear (2022)")) {
					t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, p.cfg.ShowsDir)
				}
			},
		},
		{
			// The exact real-world motivating filename for the episode-range
			// feature, including the country-qualifier parenthetical ("(US)")
			// before the year -- this combination used to trip a separate,
			// now-fixed bug in parseShowFolderQualifier (show_resolver.go)
			// that doubled the year in DestRadix.
			name: "ShowFile_EpisodeRange_DashForm_MultiEpisode",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "The Office (US) (2005) - S03E12-E13 - Traveling Salesmen & The Return (1080p BluRay x265 Silence).mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "The Office (US)" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "The Office (US)")
				}
				if pl.ShowYear != "2005" {
					t.Fatalf("ShowYear = %q, want %q", pl.ShowYear, "2005")
				}
				if pl.Season != 3 || pl.Episode != 12 || pl.EpisodeEnd != 13 {
					t.Fatalf("Season/Episode/EpisodeEnd = %d/%d/%d, want 3/12/13", pl.Season, pl.Episode, pl.EpisodeEnd)
				}
				if pl.DestRadix != "The Office (US) (2005) - S03E12-E13" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "The Office (US) (2005) - S03E12-E13")
				}
				if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "The Office (US) (2005)")) {
					t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, p.cfg.ShowsDir)
				}
			},
		},
		{
			// Same double-episode shape as ShowFile_EpisodeRange_DashForm_MultiEpisode,
			// but with a period between season and episode ("S5.E12-E13")
			// rather than no separator at all -- reSeasonEpisodeRange used to
			// only tolerate a space there (unlike reSeasonEpisode, which
			// already tolerated a period), so this used to fail to match at
			// all and silently fall through to a single-episode parse that
			// kept only E12.
			name: "ShowFile_EpisodeRange_PeriodForm_MultiEpisode",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "The Magicians - S5.E12-E13 - Some Title.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "The Magicians" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "The Magicians")
				}
				if pl.Season != 5 || pl.Episode != 12 || pl.EpisodeEnd != 13 {
					t.Fatalf("Season/Episode/EpisodeEnd = %d/%d/%d, want 5/12/13", pl.Season, pl.Episode, pl.EpisodeEnd)
				}
				if !strings.Contains(pl.DestRadix, "S05E12-E13") {
					t.Fatalf("DestRadix = %q, want it to contain %q", pl.DestRadix, "S05E12-E13")
				}
			},
		},
		{
			// Same double-episode shape as the case above, but with both
			// season and episode repeated in full ("S03E12.S03E13") rather
			// than sharing a single "S01E12-E13" prefix -- a separate release
			// naming convention that should still resolve to the same
			// canonical range in DestRadix.
			name: "ShowFile_EpisodeRange_RepeatedTokenForm_MultiEpisode",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "The Office (US) (2005) - S03E12.S03E13 - Traveling Salesmen & The Return (1080p BluRay x265 Silence).mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.Season != 3 || pl.Episode != 12 || pl.EpisodeEnd != 13 {
					t.Fatalf("Season/Episode/EpisodeEnd = %d/%d/%d, want 3/12/13", pl.Season, pl.Episode, pl.EpisodeEnd)
				}
				if pl.DestRadix != "The Office (US) (2005) - S03E12-E13" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "The Office (US) (2005) - S03E12-E13")
				}
				if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "The Office (US) (2005)")) {
					t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, p.cfg.ShowsDir)
				}
			},
		},
		{
			// Repeated-token shape, but the two seasons don't match -- a
			// season finale immediately followed by the next season's
			// premiere ("S01E24.S02E01"), not a range. Without a guard this
			// would silently parse as just "S01E24," discarding the second
			// season/episode entirely -- must be left for review instead.
			name: "ShowFile_EpisodeRange_RepeatedTokenForm_MismatchedSeason_NeedsReview",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "The Office (US) (2005) - S01E24.S02E01 - Finale and Premiere (1080p BluRay x265 Silence).mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				var pse *ParseShowError
				if !errors.As(err, &pse) {
					t.Fatalf("expected *ParseShowError, got %v (plan=%+v)", err, pl)
				}
			},
		},
		{
			// "&"/"and" joining exactly two consecutive episodes is accepted
			// the same as the dot/dash repeated-token form -- it should
			// resolve to the same canonical range in DestRadix regardless of
			// which separator convention the release used.
			name: "ShowFile_EpisodeRange_AmpersandPair_MultiEpisode",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "The Office (US) (2005) - S03E12 & S03E13 - Traveling Salesmen & The Return (1080p BluRay x265 Silence).mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.Season != 3 || pl.Episode != 12 || pl.EpisodeEnd != 13 {
					t.Fatalf("Season/Episode/EpisodeEnd = %d/%d/%d, want 3/12/13", pl.Season, pl.Episode, pl.EpisodeEnd)
				}
				if pl.DestRadix != "The Office (US) (2005) - S03E12-E13" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "The Office (US) (2005) - S03E12-E13")
				}
				if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "The Office (US) (2005)")) {
					t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, p.cfg.ShowsDir)
				}
			},
		},
		{
			// "&" naming two specific episodes that aren't consecutive skips
			// the episode in between -- unlike a dash range (an inclusive
			// span), this can't be represented as "E01-E03" without falsely
			// implying episode 2 is included, so it must be left for review.
			name: "ShowFile_EpisodeRange_AmpersandPair_NonConsecutive_NeedsReview",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "The Office (US) (2005) - S03E01 & S03E03 - Two Unrelated Episodes (1080p BluRay x265 Silence).mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				var pse *ParseShowError
				if !errors.As(err, &pse) {
					t.Fatalf("expected *ParseShowError, got %v (plan=%+v)", err, pl)
				}
			},
		},
		{
			// The original real-world motivating case: three episodes,
			// including a special (E00), chained with "&" -- a genuine list
			// the episode/episodeEnd model can't represent, must be refused
			// rather than silently collapsing to just the first episode.
			name: "ShowFile_EpisodeRange_ThreeChainAmpersand_NeedsReview",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Phineas and Ferb S01E00 & S01E01 & S01E02 (1080p WEB-DL x264-GROUP).mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				var pse *ParseShowError
				if !errors.As(err, &pse) {
					t.Fatalf("expected *ParseShowError, got %v (plan=%+v)", err, pl)
				}
			},
		},
		{
			// The x-form's own concatenated-token convention ("3x12x13")
			// for exactly two consecutive episodes -- same acceptance rule
			// as the "&"/"and" pair, just a different release-naming
			// notation for the same shape.
			name: "ShowFile_EpisodeRange_XFormPair_MultiEpisode",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "The Office (US) (2005) - 3x12x13 - Traveling Salesmen & The Return (1080p BluRay x265 Silence).mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.Season != 3 || pl.Episode != 12 || pl.EpisodeEnd != 13 {
					t.Fatalf("Season/Episode/EpisodeEnd = %d/%d/%d, want 3/12/13", pl.Season, pl.Episode, pl.EpisodeEnd)
				}
				if pl.DestRadix != "The Office (US) (2005) - S03E12-E13" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "The Office (US) (2005) - S03E12-E13")
				}
				if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "The Office (US) (2005)")) {
					t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, p.cfg.ShowsDir)
				}
			},
		},
		{
			// "3x12x14" skips episode 13 -- same strict-adjacency rule as
			// the "&"/"and" pair, must be left for review rather than
			// misrepresented as spanning the skipped episode.
			name: "ShowFile_EpisodeRange_XFormPair_NonConsecutive_NeedsReview",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "The Office (US) (2005) - 3x12x14 - Two Unrelated Episodes (1080p BluRay x265 Silence).mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				var pse *ParseShowError
				if !errors.As(err, &pse) {
					t.Fatalf("expected *ParseShowError, got %v (plan=%+v)", err, pl)
				}
			},
		},
		{
			// The original real-world motivating case for the x-form chain
			// guard: three episodes chained with no separator at all, the
			// shape reMultiEpisodeXChain exists to catch -- must be refused
			// rather than the second token being misread as a season number
			// (see reMultiEpisodeXChain's doc for why ordering matters here).
			name: "ShowFile_EpisodeRange_ThreeChainXForm_NeedsReview",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Show_Name.1x02x03x04.HDTV_XViD_Etc-Group.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				var pse *ParseShowError
				if !errors.As(err, &pse) {
					t.Fatalf("expected *ParseShowError, got %v (plan=%+v)", err, pl)
				}
			},
		},
		{
			// The compact-chain counterpart of the x-form case above: three
			// episodes chained via the SxxEyy dash convention with no repeated
			// season token, the shape reMultiEpisodeRangeChain exists to catch
			// -- must be refused rather than reSeasonEpisodeRange silently
			// matching only the first two episodes and dropping the third.
			name: "ShowFile_EpisodeRange_ThreeChainDashForm_NeedsReview",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "The Office (US) (2005) - S03E12-E13-E14 - Three Episodes (1080p BluRay x265 Silence).mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				var pse *ParseShowError
				if !errors.As(err, &pse) {
					t.Fatalf("expected *ParseShowError, got %v (plan=%+v)", err, pl)
				}
			},
		},
		{
			// Regression test for the parseShowFolderQualifier fix: an
			// existing "Name (Qualifier) (Year)" folder must be reused
			// (Rule 2 exact-year match), not treated as unrelated and
			// duplicated with a fresh sibling folder.
			name: "ShowFile_DoubleQualifierFolder_ReusesExistingFolder",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "The Office (US) (2005)"))

				name := "The Office (US) (2005) - S03E12.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.DestRadix != "The Office (US) (2005) - S03E12" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "The Office (US) (2005) - S03E12")
				}
				wantDir := filepath.Join(p.cfg.ShowsDir, "The Office (US) (2005)", "Season 03")
				if pl.DestDir != wantDir {
					t.Fatalf("DestDir = %q, want %q (existing folder must be reused, not duplicated)", pl.DestDir, wantDir)
				}
				entries, err := os.ReadDir(p.cfg.ShowsDir)
				if err != nil {
					t.Fatalf("ReadDir(ShowsDir): %v", err)
				}
				if len(entries) != 1 {
					names := make([]string, len(entries))
					for i, e := range entries {
						names[i] = e.Name()
					}
					t.Fatalf("ShowsDir has %d entries, want 1 (no duplicate folder created): %v", len(entries), names)
				}
			},
		},
		{
			// Regression test: before reSeasonEpisodeRange was added to the
			// classification signals, this no-separator form ("S02E01E02")
			// didn't match reSeasonEpisode at all (no word boundary between
			// the digit and the following "E"), so the file wasn't even
			// recognized as a show.
			name: "ShowFile_EpisodeRange_NoDashForm_ClassifiesAsShow",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "The Bear S02E01E02 Extras.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "The Bear" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "The Bear")
				}
				if pl.Season != 2 || pl.Episode != 1 || pl.EpisodeEnd != 2 {
					t.Fatalf("Season/Episode/EpisodeEnd = %d/%d/%d, want 2/1/2", pl.Season, pl.Episode, pl.EpisodeEnd)
				}
				if pl.DestRadix != "The Bear - S02E01-E02" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "The Bear - S02E01-E02")
				}
			},
		},
		{
			// Split-part episode: one episode released as two physical
			// files, distinguished by a trailing letter with no separator.
			// This fixture and the "_B" one below must resolve to distinct
			// DestMainPaths -- the actual collision this closes (both used
			// to parse as identical S03E04).
			name: "ShowFile_SplitPartEpisode_A",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Regular Show - S03E04a.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Episode != 4 || pl.EpisodePart != "a" {
					t.Fatalf("Episode/EpisodePart = %d/%q, want 4/%q", pl.Episode, pl.EpisodePart, "a")
				}
				if pl.DestRadix != "Regular Show - S03E04a" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Regular Show - S03E04a")
				}
				if !strings.HasSuffix(pl.DestMainPath, "Regular Show - S03E04a.mkv") {
					t.Fatalf("DestMainPath = %q, want suffix %q", pl.DestMainPath, "Regular Show - S03E04a.mkv")
				}
			},
		},
		{
			name: "ShowFile_SplitPartEpisode_B",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Regular Show - S03E04b.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Episode != 4 || pl.EpisodePart != "b" {
					t.Fatalf("Episode/EpisodePart = %d/%q, want 4/%q", pl.Episode, pl.EpisodePart, "b")
				}
				if pl.DestRadix != "Regular Show - S03E04b" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Regular Show - S03E04b")
				}
				if !strings.HasSuffix(pl.DestMainPath, "Regular Show - S03E04b.mkv") {
					t.Fatalf("DestMainPath = %q, want suffix %q", pl.DestMainPath, "Regular Show - S03E04b.mkv")
				}
			},
		},
		{
			name: "ShowFile_Fallout_YearMatchesExactFolder",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "Fallout (2024)"))

				name := "Fallout 2024 S02E07 1080p x265-ELiTE[EZTVx.to].mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.ShowYear != "2024" {
					t.Fatalf("ShowYear = %q, want %q", pl.ShowYear, "2024")
				}
				if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "Fallout (2024)")) {
					t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, p.cfg.ShowsDir)
				}
			},
		},
		{
			name: "ShowFile_Fallout_YearCreatesNewWhenOnlyDifferentYearExists",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "Fallout (1997)"))

				name := "Fallout 2024 S02E07 1080p x265-ELiTE[EZTVx.to].mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.ShowYear != "2024" {
					t.Fatalf("ShowYear = %q, want %q", pl.ShowYear, "2024")
				}
				if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "Fallout (2024)")) {
					t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, p.cfg.ShowsDir)
				}
			},
		},
		{
			name: "ShowFile_Fallout_NoYearPrefersNoYearFolder",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "Fallout"))

				name := "Fallout S02E07 1080p x265-ELiTE[EZTVx.to].mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.ShowYear != "" {
					t.Fatalf("ShowYear = %q, want empty", pl.ShowYear)
				}
				if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "Fallout")) {
					t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, p.cfg.ShowsDir)
				}
			},
		},
		{
			name: "ShowFile_Fallout_NoYearSingleYearFolder",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "Fallout (2024)"))

				name := "Fallout S02E07 1080p x265-ELiTE[EZTVx.to].mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.ShowYear != "2024" {
					t.Fatalf("ShowYear = %q, want %q", pl.ShowYear, "2024")
				}
				if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "Fallout (2024)")) {
					t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, p.cfg.ShowsDir)
				}
			},
		},
		{
			name: "ShowFile_Fallout_NoYearAmbiguousYearFolders",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "Fallout (1997)"))
				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "Fallout (2024)"))

				name := "Fallout S02E07 1080p x265-ELiTE[EZTVx.to].mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, _ Plan, err error) {
				t.Helper()

				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if !errors.Is(err, ErrAmbiguousShow) {
					t.Fatalf("error = %v, want ErrAmbiguousShow", err)
				}
			},
		},
		{
			name: "ShowFile_LowercaseSeasonEpisodeToken",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "the.copenhagen.test.s01e02.1080p.x265.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "The Copenhagen Test" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "The Copenhagen Test")
				}
				if pl.Season != 1 || pl.Episode != 2 {
					t.Fatalf("Season/Episode = %d/%d, want 1/2", pl.Season, pl.Episode)
				}
				if pl.DestRadix != "The Copenhagen Test - S01E02" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "The Copenhagen Test - S01E02")
				}
			},
		},
		{
			name: "ShowFile_ThreeDigitEpisodeNumber",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "One.Piece.S21E100.1080p.WEBRip.x265.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "One Piece" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "One Piece")
				}
				if pl.Season != 21 || pl.Episode != 100 {
					t.Fatalf("Season/Episode = %d/%d, want 21/100", pl.Season, pl.Episode)
				}
				if pl.DestRadix != "One Piece - S21E100" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "One Piece - S21E100")
				}
				if !strings.HasSuffix(pl.DestDir, "Season 21") {
					t.Fatalf("DestDir = %q, want suffix %q", pl.DestDir, "Season 21")
				}
			},
		},
		{
			name: "ShowFile_WebsitePrefixStripped",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "www.UIndex.org - Invincible 2021 S02E01 A LESSON FOR YOUR NEXT LIFE 1080p AMZN WEB-DL DDP5 1 H 264-FLUX.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "Invincible" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Invincible")
				}
				if pl.ShowYear != "2021" {
					t.Fatalf("ShowYear = %q, want %q", pl.ShowYear, "2021")
				}
				if pl.Season != 2 || pl.Episode != 1 {
					t.Fatalf("Season/Episode = %d/%d, want 2/1", pl.Season, pl.Episode)
				}
				if pl.DestRadix != "Invincible (2021) - S02E01" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Invincible (2021) - S02E01")
				}
			},
		},
		{
			// The only dot in the folder name is the one in the website prefix,
			// so treating the folder as having a file extension would discard
			// the whole title.
			name: "MovieFolder_WebsitePrefixWithNoLaterDot",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				release := "The Hunger Games Mockingjay Part 2 2015 1080p MAX WEB-DL DDP 5 1 H 265-PiRaTeS"
				dir := filepath.Join(p.cfg.DropFolder, "www.UIndex.org    -    "+release)
				writeFile(t, filepath.Join(dir, release+".mkv"), "dummy")
				return dir
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				want := "The Hunger Games Mockingjay Part 2 (2015)"
				if pl.MovieTitle != want {
					t.Fatalf("MovieTitle = %q, want %q", pl.MovieTitle, want)
				}
			},
		},
		{
			name: "ShowFile_HyphenatedTitleNotStrippedAsWebsitePrefix",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Brooklyn.Nine-Nine.S02E07.Lockdown.1080p.WEB-DL.x265.10bit.AAC.5.1-ImE[UTR].mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "Brooklyn Nine-Nine" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Brooklyn Nine-Nine")
				}
				if pl.Season != 2 || pl.Episode != 7 {
					t.Fatalf("Season/Episode = %d/%d, want 2/7", pl.Season, pl.Episode)
				}
				if pl.DestRadix != "Brooklyn Nine-Nine - S02E07" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Brooklyn Nine-Nine - S02E07")
				}
			},
		},
		{
			name: "MovieFile_MultipleBracketTags",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Movie.Title.2024.[WEBRip].[x265].[YTS].mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryMovie {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryMovie)
				}
				if pl.MovieTitle != "Movie Title (2024)" {
					t.Fatalf("MovieTitle = %q, want %q", pl.MovieTitle, "Movie Title (2024)")
				}
				if !strings.HasSuffix(pl.DestMainPath, "Movie Title (2024).mkv") {
					t.Fatalf("DestMainPath = %q, want suffix %q", pl.DestMainPath, "Movie Title (2024).mkv")
				}
			},
		},
		{
			name: "MovieFile_EpisodeWordOnly_RemainsMovie",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Star.Wars.Episode.IV.1977.1080p.BluRay.x265.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryMovie {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryMovie)
				}
				if pl.MovieTitle != "Star Wars Episode IV (1977)" {
					t.Fatalf("MovieTitle = %q, want %q", pl.MovieTitle, "Star Wars Episode IV (1977)")
				}
			},
		},
		{
			// A title that itself embeds a year-looking number ("2049") must
			// not shadow the real release year ("2017") that follows it --
			// findYear must prefer the last 19xx/20xx-shaped match.
			name: "MovieFile_YearInTitle_UsesLastYearMatch",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Blade.Runner.2049.2017.1080p.BluRay.x264-GROUP.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.MovieTitle != "Blade Runner 2049 (2017)" {
					t.Fatalf("MovieTitle = %q, want %q", pl.MovieTitle, "Blade Runner 2049 (2017)")
				}
			},
		},
		{
			// No year present at all, so nothing anchors title truncation --
			// a bare (non-bracketed) release-group tag with nothing
			// recognized to strip it must still be dropped once release
			// metadata starts, not survive into the title.
			name: "MovieFile_NoYear_BareReleaseGroupTruncated",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Captain.America.The.First.Avenger.1080p.BrRip.x264.YIFY.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.MovieTitle != "Captain America the First Avenger" {
					t.Fatalf("MovieTitle = %q, want %q", pl.MovieTitle, "Captain America the First Avenger")
				}
			},
		},
		{
			// A show literally titled after a year ("1994") with a real
			// air-date year appended must keep the title year and use the
			// later match as ShowYear -- same findYear fix as the movie case.
			name: "ShowFile_YearNamedShow_UsesLastYearMatch",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "1994.2019.S01E01.1080p.NF.WEB-DL.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.ShowName != "1994" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "1994")
				}
				if pl.ShowYear != "2019" {
					t.Fatalf("ShowYear = %q, want %q", pl.ShowYear, "2019")
				}
			},
		},
		{
			name: "MovieFile_LowercaseSmallTitleWords",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "War.of.the.Worlds.2005.1080p.BluRay.x265.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryMovie {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryMovie)
				}
				if pl.MovieTitle != "War of the Worlds (2005)" {
					t.Fatalf("MovieTitle = %q, want %q", pl.MovieTitle, "War of the Worlds (2005)")
				}
				if !strings.HasSuffix(pl.DestMainPath, "War of the Worlds (2005).mkv") {
					t.Fatalf("DestMainPath = %q, want suffix %q", pl.DestMainPath, "War of the Worlds (2005).mkv")
				}
			},
		},
		{
			name: "MovieFile_AllOfUsStrangers_UsNotForcedUppercase",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "All.Of.Us.Strangers.2023.1080p.WebRip.X264.Will1869.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryMovie {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryMovie)
				}
				if pl.MovieTitle != "All of Us Strangers (2023)" {
					t.Fatalf("MovieTitle = %q, want %q", pl.MovieTitle, "All of Us Strangers (2023)")
				}
				if !strings.HasSuffix(pl.DestMainPath, "All of Us Strangers (2023).mkv") {
					t.Fatalf("DestMainPath = %q, want suffix %q", pl.DestMainPath, "All of Us Strangers (2023).mkv")
				}
			},
		},
		{
			name: "ShowFile_AssociatedNFO_NoLangTag",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Robin.Hood.2025.S01E01.1080p.x265-ELiTE.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")

				nfo := filepath.Join(p.cfg.DropFolder, "Robin.Hood.2025.S01E01.1080p.x265-ELiTE.nfo")
				writeFile(t, nfo, "nfo")

				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "Robin Hood" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Robin Hood")
				}
				if pl.Season != 1 || pl.Episode != 1 {
					t.Fatalf("Season/Episode = %d/%d, want 1/1", pl.Season, pl.Episode)
				}
				wantRadix := "Robin Hood (2025) - S01E01"
				if pl.DestRadix != wantRadix {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, wantRadix)
				}

				nfo := filepath.Join(p.cfg.DropFolder, "Robin.Hood.2025.S01E01.1080p.x265-ELiTE.nfo")
				found := false
				for _, mv := range pl.Associated {
					if mv.Kind != "associated" {
						continue
					}
					if mv.Source == nfo {
						found = true
						if !strings.HasSuffix(mv.Dest, wantRadix+".nfo") {
							t.Fatalf("Associated dest = %q, want suffix %q", mv.Dest, wantRadix+".nfo")
						}
					}
				}
				if !found {
					t.Fatalf("expected associated move for %q", nfo)
				}
			},
		},
		{
			name: "ShowFile_AcronymUS_PreservedUppercase",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Hells.Kitchen.US.S24E14.1080p.HEVC.x265.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "Hells Kitchen US" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Hells Kitchen US")
				}
			},
		},
		{
			name: "ShowFile_AcronymUS_PreservedUppercase_WhenSuffixLowercase",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Hells.Kitchen.us.S24E14.1080p.HEVC.x265.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "Hells Kitchen US" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Hells Kitchen US")
				}
			},
		},
		{
			name: "ShowFile_Hyphen_Preserve_XMen97",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "X-Men.97.S01E01.720p.DSNP.WEBRip.x264-GalaxyTV.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "X-Men 97" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "X-Men 97")
				}
				if pl.Season != 1 || pl.Episode != 1 {
					t.Fatalf("Season/Episode = %d/%d, want 1/1", pl.Season, pl.Episode)
				}
			},
		},
		{
			name: "ShowFile_AcronymUS_Preserved_InParens",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Ghosts (US) (2021) - S04E01 - Patience.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "Ghosts (US)" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Ghosts (US)")
				}
				if pl.ShowYear != "2021" {
					t.Fatalf("ShowYear = %q, want %q", pl.ShowYear, "2021")
				}
				if pl.Season != 4 || pl.Episode != 1 {
					t.Fatalf("Season/Episode = %d/%d, want 4/1", pl.Season, pl.Episode)
				}
			},
		},
		{
			name: "ShowFile_TheOffice_NoYear_SingleQualifiedFolder_UsesBestEffortMatch",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "The Office (UK)"))

				name := "The.Office.S03E01.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "The Office (UK)")) {
					t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, filepath.Join(p.cfg.ShowsDir, "The Office (UK)"))
				}
			},
		},
		{
			name: "ShowFile_TheOffice_NoYear_MultipleQualifiedFolders_Ambiguous",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "The Office (UK)"))
				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "The Office (US)"))

				name := "The.Office.S03E01.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, _ Plan, err error) {
				t.Helper()

				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if !errors.Is(err, ErrAmbiguousShow) {
					t.Fatalf("error = %v, want ErrAmbiguousShow", err)
				}
			},
		},
		{
			name: "ShowFile_TheOffice_WithYear_QualifiedFolderPreferredOverNewYearFolder",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "The Office (UK)"))

				name := "The.Office.2019.S03E01.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "The Office (UK)")) {
					t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, filepath.Join(p.cfg.ShowsDir, "The Office (UK)"))
				}
				if strings.Contains(pl.DestDir, "2019") {
					t.Fatalf("DestDir = %q, should not have created a new (2019) folder", pl.DestDir)
				}
			},
		},
		{
			// Regression test for the Rule 2 qualifier-peeling enhancement:
			// an existing folder carrying an extra qualifier the incoming
			// filename doesn't repeat (e.g. no "(US)" of its own) must still
			// be reused when the year agrees, not treated as unrelated.
			name: "ShowFile_ExtraQualifierYearMatch",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "Ghosts (US) (2021)"))

				name := "Ghosts.2021.S03E01.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				wantDir := filepath.Join(p.cfg.ShowsDir, "Ghosts (US) (2021)", "Season 03")
				if pl.DestDir != wantDir {
					t.Fatalf("DestDir = %q, want %q (existing folder must be reused, not duplicated)", pl.DestDir, wantDir)
				}
			},
		},
		{
			name: "ShowFile_ExtraQualifierYearMatch_Ambiguous",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "Ghosts (US) (2021)"))
				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "Ghosts (UK) (2021)"))

				name := "Ghosts.2021.S03E01.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, _ Plan, err error) {
				t.Helper()

				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if !errors.Is(err, ErrAmbiguousShow) {
					t.Fatalf("error = %v, want ErrAmbiguousShow", err)
				}
			},
		},
		{
			// A folder whose extra qualifier's year does NOT match the input
			// year is evidence of an unrelated folder, not a qualifier gap --
			// must not match, must not error, falls through normally instead.
			name: "ShowFile_ExtraQualifierYearMatch_YearMismatch_NotUsed",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "Ghosts (US) (2021)"))

				name := "Ghosts.2022.S03E01.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if strings.Contains(pl.DestDir, "Ghosts (US) (2021)") {
					t.Fatalf("DestDir = %q, must not match a folder whose year disagrees with the input", pl.DestDir)
				}
			},
		},
		{
			// Regression test for the Rule 4 no-year gap: a double-qualifier
			// folder like "Ghosts (US) (2021)" used to be completely invisible
			// to a filename with no year at all -- the loop only ever recorded
			// it as a candidate when a filename year matched the folder's own
			// year, so a no-year file silently created a duplicate "Ghosts/"
			// folder instead of reusing the existing one.
			name: "ShowFile_ExtraQualifierNoYear_UsesBestEffortMatch",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "Ghosts (US) (2021)"))

				name := "Ghosts.S02E01.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				wantDir := filepath.Join(p.cfg.ShowsDir, "Ghosts (US) (2021)", "Season 02")
				if pl.DestDir != wantDir {
					t.Fatalf("DestDir = %q, want %q (existing folder must be reused, not duplicated)", pl.DestDir, wantDir)
				}
			},
		},
		{
			// Same as above, but two same-named folders with different
			// qualifiers exist -- must refuse to guess which release the
			// no-year file belongs to, same as ShowFile_TheOffice_NoYear_MultipleQualifiedFolders_Ambiguous.
			name: "ShowFile_ExtraQualifierNoYear_Ambiguous",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "Ghosts (US) (2021)"))
				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "Ghosts (UK) (2019)"))

				name := "Ghosts.S02E01.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, _ Plan, err error) {
				t.Helper()

				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if !errors.Is(err, ErrAmbiguousShow) {
					t.Fatalf("error = %v, want ErrAmbiguousShow", err)
				}
			},
		},
		{
			name: "ShowFolder_YearPack_WithExistingNoYearFolder_Rule1_DropsYear",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				// Simulate a prior season (no year in filename) having created Ghosts/ already.
				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "Ghosts"))

				// Season pack folder with year embedded in folder name (common eztv pattern).
				root := filepath.Join(p.cfg.DropFolder, "Ghosts.2021.S02.1080p.WEBRip.x265")
				writeFile(t, filepath.Join(root, "Ghosts.2021.S02E01.1080p.WEBRip.x265.mp4"), "dummy")
				return root
			},
			checkMany: func(t *testing.T, p *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 1 {
					t.Fatalf("expected 1 plan, got %d", len(plans))
				}
				pl := plans[0]
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "Ghosts" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Ghosts")
				}
				// Rule 1 must fire: existing no-year folder takes precedence.
				if pl.ShowYear != "" {
					t.Fatalf("ShowYear = %q, want empty (Rule 1: no-year folder exists)", pl.ShowYear)
				}
				if pl.DestRadix != "Ghosts - S02E01" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Ghosts - S02E01")
				}
				wantDir := filepath.Join(p.cfg.ShowsDir, "Ghosts", "Season 02")
				if !strings.Contains(pl.DestDir, wantDir) {
					t.Fatalf("DestDir = %q, expected to contain %q", pl.DestDir, wantDir)
				}
			},
		},
		{
			name: "ShowFile_ExistingFolder_TheLastOfUs_UsesFolderCasingInDestRadix",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "The Last of Us"))

				name := "The.Last.of.US.S02E01.1080p.HEVC.x265.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "The Last of Us")) {
					t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, filepath.Join(p.cfg.ShowsDir, "The Last of Us"))
				}
				if pl.DestRadix != "The Last of Us - S02E01" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "The Last of Us - S02E01")
				}
				if !strings.HasSuffix(pl.DestMainPath, "The Last of Us - S02E01.mkv") {
					t.Fatalf("DestMainPath = %q, want suffix %q", pl.DestMainPath, "The Last of Us - S02E01.mkv")
				}
			},
		},
		{
			name: "ShowFile_ExistingYearFolder_TheLastOfUs_UsesFolderCasingInDestRadix",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				mkdirAll(t, filepath.Join(p.cfg.ShowsDir, "The Last of Us (2023)"))

				name := "The.Last.of.US.2023.S02E01.1080p.HEVC.x265.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowYear != "2023" {
					t.Fatalf("ShowYear = %q, want %q", pl.ShowYear, "2023")
				}
				if !strings.Contains(pl.DestDir, filepath.Join(p.cfg.ShowsDir, "The Last of Us (2023)")) {
					t.Fatalf("DestDir = %q, expected under shows dir %q", pl.DestDir, filepath.Join(p.cfg.ShowsDir, "The Last of Us (2023)"))
				}
				if pl.DestRadix != "The Last of Us (2023) - S02E01" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "The Last of Us (2023) - S02E01")
				}
				if !strings.HasSuffix(pl.DestMainPath, "The Last of Us (2023) - S02E01.mkv") {
					t.Fatalf("DestMainPath = %q, want suffix %q", pl.DestMainPath, "The Last of Us (2023) - S02E01.mkv")
				}
			},
		},
		{
			name: "MovieFile_RomanNumeral_PreservedUppercase",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Rocky.IV.1985.1080p.BluRay.x265.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryMovie {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryMovie)
				}
				if pl.MovieTitle != "Rocky IV (1985)" {
					t.Fatalf("MovieTitle = %q, want %q", pl.MovieTitle, "Rocky IV (1985)")
				}
				if !strings.HasSuffix(pl.DestMainPath, "Rocky IV (1985).mkv") {
					t.Fatalf("DestMainPath = %q, want suffix %q", pl.DestMainPath, "Rocky IV (1985).mkv")
				}
			},
		},
		{
			name: "MovieFile_Hyphen_Preserve_SpiderMan",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Spider-Man.No.Way.Home.2021.1080p.x265.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryMovie {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryMovie)
				}
				if pl.MovieTitle != "Spider-Man No Way Home (2021)" {
					t.Fatalf("MovieTitle = %q, want %q", pl.MovieTitle, "Spider-Man No Way Home (2021)")
				}
			},
		},
		{
			name: "MovieFolder_GetSmart_2008",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				folderName := "Get Smart (2008) [1080p]"
				folder := filepath.Join(p.cfg.DropFolder, folderName)
				mkdirAll(t, folder)

				fileName := "Get.Smart.2008.1080p.BRrip.x264.YIFY.mp4"
				srcFile := filepath.Join(folder, fileName)
				writeFile(t, srcFile, "dummy")

				return folder
			},
			check: func(t *testing.T, p *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}

				folderName := "Get Smart (2008) [1080p]"
				folder := filepath.Join(p.cfg.DropFolder, folderName)
				fileName := "Get.Smart.2008.1080p.BRrip.x264.YIFY.mp4"
				srcFile := filepath.Join(folder, fileName)

				if pl.Category != CategoryMovie {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryMovie)
				}
				if pl.MovieTitle != "Get Smart (2008)" {
					t.Fatalf("MovieTitle = %q, want %q", pl.MovieTitle, "Get Smart (2008)")
				}
				if pl.MainSourcePath != srcFile {
					t.Fatalf("MainSourcePath = %q, want %q", pl.MainSourcePath, srcFile)
				}
				if !strings.HasSuffix(pl.DestMainPath, "Get Smart (2008).mp4") {
					t.Fatalf("DestMainPath = %q, want suffix %q", pl.DestMainPath, "Get Smart (2008).mp4")
				}
			},
		},
		{
			name: "MovieFolder_BourneCollection_MultiMoviePack_PrefersFilenameParsing",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "The Jason Bourne Collection 2004-2016 1080p BluRay HEVC x265 5.1 BONE")
				writeFile(t, filepath.Join(root, "Jason Bourne 2016 1080p BluRay HEVC x265 5.1 BONE.mkv"), "dummy")
				writeFile(t, filepath.Join(root, "The Bourne Identity 2002 1080p BluRay HEVC x265 5.1 BONE.mkv"), "dummy")
				writeFile(t, filepath.Join(root, "The Bourne Supremacy 2004 1080p BluRay HEVC x265 5.1 BONE.mkv"), "dummy")
				writeFile(t, filepath.Join(root, "The Bourne Ultimatum 2007 1080p BluRay HEVC x265 5.1 BONE.mkv"), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 4 {
					t.Fatalf("expected 4 plans, got %d", len(plans))
				}

				wantTitles := map[string]struct{}{
					"Jason Bourne (2016)":         {},
					"The Bourne Identity (2002)":  {},
					"The Bourne Supremacy (2004)": {},
					"The Bourne Ultimatum (2007)": {},
				}

				for _, pl := range plans {
					if pl.Category != CategoryMovie {
						t.Fatalf("Category = %q, want %q", pl.Category, CategoryMovie)
					}
					if pl.MovieTitle == "The Jason Bourne Collection (2004)" {
						t.Fatalf("MovieTitle used folder parse fallback: %q", pl.MovieTitle)
					}
					if _, ok := wantTitles[pl.MovieTitle]; !ok {
						t.Fatalf("unexpected MovieTitle = %q", pl.MovieTitle)
					}
					delete(wantTitles, pl.MovieTitle)
					if !strings.HasSuffix(pl.DestMainPath, pl.MovieTitle+pl.MainExt) {
						t.Fatalf("DestMainPath = %q, want suffix %q", pl.DestMainPath, pl.MovieTitle+pl.MainExt)
					}
				}
				if len(wantTitles) != 0 {
					t.Fatalf("missing expected movie titles: %v", wantTitles)
				}
			},
		},
		{
			name: "MovieFolder_MultiMoviePack_UnparseableFilename_SkippedNoFolderFallback",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				root := filepath.Join(p.cfg.DropFolder, "The Jason Bourne Collection 2004-2016 1080p BluRay HEVC x265 5.1 BONE")
				writeFile(t, filepath.Join(root, "The Bourne Identity 2002 1080p BluRay HEVC x265 5.1 BONE.mkv"), "dummy")
				writeFile(t, filepath.Join(root, "1080p.x265.hevc.bluray.mkv"), "dummy")
				return root
			},
			checkMany: func(t *testing.T, _ *processorImpl, inputPath string, plans []Plan, err error) {
				t.Helper()

				var partial *PartialPlanError
				if !errors.As(err, &partial) {
					t.Fatalf("expected PartialPlanError, got %v", err)
				}
				if len(plans) != 1 {
					t.Fatalf("expected 1 plan, got %d", len(plans))
				}
				if plans[0].Category != CategoryMovie {
					t.Fatalf("Category = %q, want %q", plans[0].Category, CategoryMovie)
				}
				if plans[0].MovieTitle != "The Bourne Identity (2002)" {
					t.Fatalf("MovieTitle = %q, want %q", plans[0].MovieTitle, "The Bourne Identity (2002)")
				}
				if partial == nil || len(partial.Issues) != 1 {
					t.Fatalf("expected 1 issue, got %v", partial)
				}

				wantPath := filepath.Join(inputPath, "1080p.x265.hevc.bluray.mkv")
				if partial.Issues[0].Path != wantPath {
					t.Fatalf("issue path = %q, want %q", partial.Issues[0].Path, wantPath)
				}
				var pme *ParseMovieError
				if !errors.As(partial.Issues[0].Err, &pme) {
					t.Fatalf("issue err type = %T, want *ParseMovieError", partial.Issues[0].Err)
				}
			},
		},
		{
			name: "DirSelectsAllMediaWithinDepth2",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				// Folder contains a small mkv at depth 1 and a larger mkv at depth 2.
				rootFolder := filepath.Join(p.cfg.DropFolder, "Some.Show.S01E01.1080p.WEB-DL.x265-Group")
				mkdirAll(t, rootFolder)

				small := filepath.Join(rootFolder, "small.mkv")
				writeFile(t, small, strings.Repeat("a", 10))

				subdir := filepath.Join(rootFolder, "sub")
				mkdirAll(t, subdir)

				large := filepath.Join(subdir, "large.mkv")
				writeFile(t, large, strings.Repeat("b", 200))

				return rootFolder
			},
			checkMany: func(t *testing.T, p *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if len(plans) != 2 {
					t.Fatalf("expected 2 plans, got %d", len(plans))
				}

				rootFolder := filepath.Join(p.cfg.DropFolder, "Some.Show.S01E01.1080p.WEB-DL.x265-Group")
				subdir := filepath.Join(rootFolder, "sub")
				small := filepath.Join(rootFolder, "small.mkv")
				large := filepath.Join(subdir, "large.mkv")

				var gotSmall bool
				var gotLarge bool
				for _, pl := range plans {
					if pl.MainSourcePath == small {
						gotSmall = true
					}
					if pl.MainSourcePath == large {
						gotLarge = true
					}
				}
				if !gotSmall || !gotLarge {
					t.Fatalf("expected plans for %q and %q", small, large)
				}
			},
		},
		{
			name: "DirSelectsMediaWithinMaxDepth",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				rootFolder := filepath.Join(p.cfg.DropFolder, "DepthTest")
				mkdirAll(t, rootFolder)

				inDepthDir := filepath.Join(rootFolder, "d1", "d2", "d3", "d4", "d5", "d6")
				mkdirAll(t, inDepthDir)
				inDepth := filepath.Join(inDepthDir, "in_depth.mkv")
				writeFile(t, inDepth, strings.Repeat("a", 10))

				tooDeepDir := filepath.Join(inDepthDir, "d7")
				mkdirAll(t, tooDeepDir)
				tooDeep := filepath.Join(tooDeepDir, "too_deep.mkv")
				writeFile(t, tooDeep, strings.Repeat("b", 10))

				return rootFolder
			},
			checkMany: func(t *testing.T, p *processorImpl, _ string, plans []Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}

				rootFolder := filepath.Join(p.cfg.DropFolder, "DepthTest")
				inDepth := filepath.Join(rootFolder, "d1", "d2", "d3", "d4", "d5", "d6", "in_depth.mkv")
				tooDeep := filepath.Join(rootFolder, "d1", "d2", "d3", "d4", "d5", "d6", "d7", "too_deep.mkv")

				var gotInDepth bool
				var gotTooDeep bool
				for _, pl := range plans {
					if pl.MainSourcePath == inDepth {
						gotInDepth = true
					}
					if pl.MainSourcePath == tooDeep {
						gotTooDeep = true
					}
				}
				if !gotInDepth {
					t.Fatalf("expected plan for %q", inDepth)
				}
				if gotTooDeep {
					t.Fatalf("did not expect plan for %q", tooDeep)
				}
			},
		},
		{
			// The real Panorama repro: a European DD-MM-YYYY air date, no
			// SxxEyy token at all. Season folder is the air date's own
			// calendar year, not a numbered season.
			name: "ShowFile_Panorama_EuropeanDate_DailyShowNaming",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Panorama.15-05-2018.Web-DL.540p.H264.AAC.Subs.mp4"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "Panorama" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Panorama")
				}
				if pl.EpisodeDate != "2018-05-15" {
					t.Fatalf("EpisodeDate = %q, want %q", pl.EpisodeDate, "2018-05-15")
				}
				if pl.Season != 0 || pl.Episode != 0 {
					t.Fatalf("Season/Episode = %d/%d, want 0/0", pl.Season, pl.Episode)
				}
				if pl.DestRadix != "Panorama - 2018-05-15" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Panorama - 2018-05-15")
				}
				if got := filepath.Base(pl.DestDir); got != "Season 2018" {
					t.Fatalf("season folder = %q, want %q", got, "Season 2018")
				}
			},
		},
		{
			// The real "Show.Name.July.30.2021..." repro: month-name air date.
			name: "ShowFile_DailyShow_MonthNameDate",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Show.Name.July.30.2021.1080p.WEB-DL.x264-GRP.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.ShowName != "Show Name" {
					t.Fatalf("ShowName = %q, want %q", pl.ShowName, "Show Name")
				}
				if pl.EpisodeDate != "2021-07-30" {
					t.Fatalf("EpisodeDate = %q, want %q", pl.EpisodeDate, "2021-07-30")
				}
				if pl.DestRadix != "Show Name - 2021-07-30" {
					t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Show Name - 2021-07-30")
				}
				if got := filepath.Base(pl.DestDir); got != "Season 2021" {
					t.Fatalf("season folder = %q, want %q", got, "Season 2021")
				}
			},
		},
		{
			name: "ShowFile_DatedEpisode_ISOForm",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Nightly Report.2021-07-30.720p.WEB.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.EpisodeDate != "2021-07-30" {
					t.Fatalf("EpisodeDate = %q, want %q", pl.EpisodeDate, "2021-07-30")
				}
			},
		},
		{
			// Negative control: an ordinary movie with a plain release year
			// must not be misdetected as a dated episode.
			name: "MovieFile_PlainYear_NotMisdetectedAsDated",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Interstellar.2014.1080p.BluRay.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryMovie {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryMovie)
				}
				if pl.EpisodeDate != "" {
					t.Fatalf("EpisodeDate = %q, want empty", pl.EpisodeDate)
				}
			},
		},
		{
			// Priority control: a real SxxEyy token always wins over an
			// incidental date-like substring elsewhere in the filename.
			name: "ShowFile_SxxEyy_WithIncidentalDateSubstring_ParsesAsOrdinaryShow",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				name := "Show.Name.S01E05.Uploaded.07.15.2021.mkv"
				src := filepath.Join(p.cfg.DropFolder, name)
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, pl Plan, err error) {
				t.Helper()

				if err != nil {
					t.Fatalf("Plan() error: %v", err)
				}
				if pl.Category != CategoryShow {
					t.Fatalf("Category = %q, want %q", pl.Category, CategoryShow)
				}
				if pl.Season != 1 || pl.Episode != 5 {
					t.Fatalf("Season/Episode = %d/%d, want 1/5", pl.Season, pl.Episode)
				}
				if pl.EpisodeDate != "" {
					t.Fatalf("EpisodeDate = %q, want empty", pl.EpisodeDate)
				}
			},
		},
		{
			name: "NotMedia_ReturnsErrNotMedia",
			setup: func(t *testing.T, p *processorImpl) string {
				t.Helper()

				src := filepath.Join(p.cfg.DropFolder, "_smoke_test.txt")
				writeFile(t, src, "dummy")
				return src
			},
			check: func(t *testing.T, _ *processorImpl, _ string, _ Plan, err error) {
				t.Helper()

				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if !errors.Is(err, ErrNotMedia) {
					t.Fatalf("error = %v, want ErrNotMedia", err)
				}
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			p := newTestProcessor(t)
			input := c.setup(t, p)

			plans, err := p.Plan(context.Background(), Request{InputPath: input})
			if c.checkMany != nil {
				c.checkMany(t, p, input, plans, err)
				return
			}
			var pl Plan
			if err == nil {
				if len(plans) != 1 {
					t.Fatalf("expected 1 plan, got %d", len(plans))
				}
				pl = plans[0]
			}
			c.check(t, p, input, pl, err)
		})
	}
}

// TestPlan_DirectoryBatch_PreservesEarlierPlansOnDestinationUnavailable covers
// a mixed-category directory (a movie file plans first, alphabetically,
// before a show file) where the show file's resolveShowFolder call hits a
// ShowsDir that's unavailable. plan() must return the already-computed movie
// plan alongside the error instead of discarding it.
func TestPlan_DirectoryBatch_PreservesEarlierPlansOnDestinationUnavailable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permission bits")
	}
	p := newTestProcessor(t)

	dir := filepath.Join(p.cfg.DropFolder, "MixedBatch")
	mkdirAll(t, dir)
	// "A" sorts before "Z" so the movie plans successfully before the show
	// file's resolveShowFolder call ever runs.
	writeFile(t, filepath.Join(dir, "AMovie.2020.1080p.BluRay.x264-GROUP.mkv"), "dummy")
	writeFile(t, filepath.Join(dir, "Zdeadwood.S01E01.1080p.HEVC.x265-MeGusta.mkv"), "dummy")

	if err := os.Chmod(p.cfg.ShowsDir, 0o000); err != nil {
		t.Fatalf("chmod ShowsDir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(p.cfg.ShowsDir, 0o755) })

	plans, err := p.Plan(context.Background(), Request{InputPath: dir})

	var destErr *DestinationUnavailableError
	if !errors.As(err, &destErr) {
		t.Fatalf("expected *DestinationUnavailableError, got: %v", err)
	}
	if destErr.Category != CategoryShow {
		t.Fatalf("Category = %v, want %v", destErr.Category, CategoryShow)
	}

	if len(plans) != 1 {
		t.Fatalf("expected the already-planned movie to be preserved, got %d plans", len(plans))
	}
	if plans[0].Category != CategoryMovie {
		t.Fatalf("preserved plan Category = %v, want %v", plans[0].Category, CategoryMovie)
	}
}

// TestPlan_Duplicate_MovieAlreadyInLibrary covers case 1 of duplicate
// detection: a file already sits at the computed DestMainPath, so Plan must
// mark pl.DupVerdict rather than leaving Apply to discover the collision as a
// raw transfer error.
func TestPlan_Duplicate_MovieAlreadyInLibrary(t *testing.T) {
	p := newTestProcessor(t)

	src := filepath.Join(p.cfg.DropFolder, "Get.Smart.2008.1080p.BluRay.x264-GROUP.mkv")
	writeFile(t, src, "dummy")

	// Pre-seed the exact destination the plan will compute.
	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Get Smart (2008)", "Get Smart (2008).mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if !pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = false, want true")
	}
}

// TestPlan_Duplicate_ShowAlreadyInLibrary mirrors
// TestPlan_Duplicate_MovieAlreadyInLibrary for the show category.
func TestPlan_Duplicate_ShowAlreadyInLibrary(t *testing.T) {
	p := newTestProcessor(t)

	src := filepath.Join(p.cfg.DropFolder, "Deadwood.S01E01.1080p.HEVC.x265-MeGusta.mkv")
	writeFile(t, src, "dummy")

	writeFile(t, filepath.Join(p.cfg.ShowsDir, "Deadwood", "Season 01", "Deadwood - S01E01.mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if !pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = false, want true")
	}
}

// TestPlan_Duplicate_FalseWhenDestDirMissing covers the common case: a
// brand-new title has no destination folder yet, so no stat collision is
// possible and Plan must not report a duplicate.
func TestPlan_Duplicate_FalseWhenDestDirMissing(t *testing.T) {
	p := newTestProcessor(t)

	src := filepath.Join(p.cfg.DropFolder, "Fringe.2008.1080p.BluRay.x264-GROUP.mkv")
	writeFile(t, src, "dummy")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = true, want false")
	}
}

// TestPlan_Duplicate_StatErrorSurfaces covers a stat failure on
// DestMainPath that isn't "not exist" (e.g. permission denied on the
// destination folder) -- it must surface as a plan error rather than being
// silently treated as "no duplicate".
func TestPlan_Duplicate_StatErrorSurfaces(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permission bits")
	}
	p := newTestProcessor(t)

	src := filepath.Join(p.cfg.DropFolder, "Get.Smart.2008.1080p.BluRay.x264-GROUP.mkv")
	writeFile(t, src, "dummy")

	destDir := filepath.Join(p.cfg.MoviesDir, "Get Smart (2008)")
	mkdirAll(t, destDir)
	if err := os.Chmod(destDir, 0o000); err != nil {
		t.Fatalf("chmod destDir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(destDir, 0o755) })

	_, err := planOne(t, p, src)
	if err == nil {
		t.Fatalf("expected a plan error, got nil")
	}
}

// TestPlan_Duplicate_DifferentTitleNotFlagged ensures a sibling file in the
// same destination folder with a different title doesn't false-positive the
// duplicate check -- only an exact DestMainPath match should.
func TestPlan_Duplicate_DifferentTitleNotFlagged(t *testing.T) {
	p := newTestProcessor(t)

	src := filepath.Join(p.cfg.DropFolder, "Deadwood.S01E02.1080p.HEVC.x265-MeGusta.mkv")
	writeFile(t, src, "dummy")

	// A different episode already lives in the same season folder.
	writeFile(t, filepath.Join(p.cfg.ShowsDir, "Deadwood", "Season 01", "Deadwood - S01E01.mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = true, want false")
	}
}

// TestPlan_Duplicate_MovieFuzzyDiacritic covers tier 1 of fuzzy movie
// duplicate detection: a diacritic-only spelling difference against an
// existing folder, same year, must be treated as a confident duplicate.
func TestPlan_Duplicate_MovieFuzzyDiacritic(t *testing.T) {
	p := newTestProcessor(t)

	src := filepath.Join(p.cfg.DropFolder, "Amelie.2001.1080p.BluRay.x264-GROUP.mkv")
	writeFile(t, src, "dummy")

	existing := filepath.Join(p.cfg.MoviesDir, "Amélie (2001)", "Amélie (2001).mkv")
	writeFile(t, existing, "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if !pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = false, want true")
	}
	wantMatch := filepath.Join(p.cfg.MoviesDir, "Amélie (2001)")
	if pl.DupVerdict.Path != wantMatch {
		t.Fatalf("DupVerdict.Path = %q, want %q", pl.DupVerdict.Path, wantMatch)
	}
	// A confident fuzzy match will never actually be moved (Apply skips any
	// Duplicate plan), so the destination fields should describe the real
	// existing folder's spelling rather than the freshly parsed "Amelie" --
	// otherwise a --plan/--dry-run preview shows a phantom destination that
	// will never be created.
	if pl.DestDir != wantMatch {
		t.Fatalf("DestDir = %q, want %q", pl.DestDir, wantMatch)
	}
	if pl.DestRadix != "Amélie (2001)" {
		t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Amélie (2001)")
	}
	wantMainPath := filepath.Join(wantMatch, "Amélie (2001).mkv")
	if pl.DestMainPath != wantMainPath {
		t.Fatalf("DestMainPath = %q, want %q", pl.DestMainPath, wantMainPath)
	}
}

// TestPlan_Duplicate_MovieFuzzyDoubleQualifierFolder is a regression test for
// the parseShowFolderQualifier fix: an existing library folder with a
// non-year qualifier plus a year ("Movie (Director's Cut) (2020)") must still
// be recognized as a fuzzy match, not silently excluded by a mis-split base.
func TestPlan_Duplicate_MovieFuzzyDoubleQualifierFolder(t *testing.T) {
	p := newTestProcessor(t)

	src := filepath.Join(p.cfg.DropFolder, "Movie.Directors.Cut.2020.1080p.BluRay.x264-GROUP.mkv")
	writeFile(t, src, "dummy")

	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Movie (Director's Cut) (2020)", "Movie (Director's Cut) (2020).mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if !pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = false, want true")
	}
}

// TestPlan_Duplicate_MovieFuzzyPunctuation covers tier 1 via
// punctuation/whitespace-only differences (e.g. a hyphen vs. a space).
func TestPlan_Duplicate_MovieFuzzyPunctuation(t *testing.T) {
	p := newTestProcessor(t)

	src := filepath.Join(p.cfg.DropFolder, "Spider-Man.2002.1080p.BluRay.x264-GROUP.mkv")
	writeFile(t, src, "dummy")

	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Spider Man (2002)", "Spider Man (2002).mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if !pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = false, want true")
	}
}

// TestPlan_Duplicate_MovieFuzzyBothNoYear covers tier 1 when neither side
// carries a year at all -- still a confident match if the normalized
// titles agree.
func TestPlan_Duplicate_MovieFuzzyBothNoYear(t *testing.T) {
	p := newTestProcessor(t)

	src := filepath.Join(p.cfg.DropFolder, "Amelie.mkv")
	writeFile(t, src, "dummy")

	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Amélie", "Amélie.mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if !pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = false, want true")
	}
}

// TestPlan_Duplicate_MovieFuzzyPossible_ExistingHasYear covers tier 2: the
// existing library folder carries a year the incoming file doesn't. This
// must not skip -- the new folder is still created -- since we can't tell
// from the title alone whether it's the same movie or a different one.
func TestPlan_Duplicate_MovieFuzzyPossible_ExistingHasYear(t *testing.T) {
	p := newTestProcessor(t)

	src := filepath.Join(p.cfg.DropFolder, "Survivor.mkv")
	writeFile(t, src, "dummy")

	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Survivor (2000)", "Survivor (2000).mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = true, want false (tier 2 should warn, not skip)")
	}
}

// TestPlan_Duplicate_MovieFuzzyPossible_IncomingHasYear mirrors
// TestPlan_Duplicate_MovieFuzzyPossible_ExistingHasYear with the year
// asymmetry reversed: the incoming file has a year, the existing folder
// doesn't.
func TestPlan_Duplicate_MovieFuzzyPossible_IncomingHasYear(t *testing.T) {
	p := newTestProcessor(t)

	src := filepath.Join(p.cfg.DropFolder, "Survivor.2000.1080p.BluRay.x264-GROUP.mkv")
	writeFile(t, src, "dummy")

	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Survivor", "Survivor.mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = true, want false (tier 2 should warn, not skip)")
	}
}

// TestPlan_Duplicate_MovieFuzzyPossible_MultipleCandidates covers the case
// where more than one existing folder fuzzy-matches the incoming title
// under tier 2 -- Plan must still proceed (create normally) rather than
// erroring or picking one arbitrarily.
func TestPlan_Duplicate_MovieFuzzyPossible_MultipleCandidates(t *testing.T) {
	p := newTestProcessor(t)

	src := filepath.Join(p.cfg.DropFolder, "Survivor.mkv")
	writeFile(t, src, "dummy")

	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Survivor (2000)", "Survivor (2000).mkv"), "already here")
	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Survivor (2015)", "Survivor (2015).mkv"), "already here too")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = true, want false (tier 2 should warn, not skip)")
	}
}

// TestPlan_Duplicate_MovieFuzzy_DifferentYearsNoAction covers the
// no-ambiguity case: both sides carry a year and they disagree, which is
// treated as evidence of two different movies, not a possible duplicate.
func TestPlan_Duplicate_MovieFuzzy_DifferentYearsNoAction(t *testing.T) {
	p := newTestProcessor(t)

	src := filepath.Join(p.cfg.DropFolder, "Survivor.2006.1080p.BluRay.x264-GROUP.mkv")
	writeFile(t, src, "dummy")

	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Survivor (2000)", "Survivor (2000).mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = true, want false (different years means different movies)")
	}
}

// TestPlan_Duplicate_MovieFuzzy_ArticleNotDropped proves the normalizer
// never drops words: a leading article difference must not fuzzy-match,
// even though every other character is identical.
func TestPlan_Duplicate_MovieFuzzy_ArticleNotDropped(t *testing.T) {
	p := newTestProcessor(t)

	src := filepath.Join(p.cfg.DropFolder, "The.Amazing.Spiderman.2012.1080p.BluRay.x264-GROUP.mkv")
	writeFile(t, src, "dummy")

	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Amazing Spiderman (2012)", "Amazing Spiderman (2012).mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = true, want false (leading article must not be dropped by normalization)")
	}
}

// TestPlan_Duplicate_ShowFuzzy_DiacriticNewFolder covers Shows' warn-only
// fuzzy matching: an existing show folder that's a diacritic-only spelling
// variant of the incoming show name must NOT be routed into -- Shows never
// auto-reroute on a fuzzy match, only warn (see show_resolver.go's
// warnPossibleDuplicateShowFolder) -- so the episode still lands in a
// brand-new folder under its own parsed name.
func TestPlan_Duplicate_ShowFuzzy_DiacriticNewFolder(t *testing.T) {
	p := newTestProcessor(t)

	existing := filepath.Join(p.cfg.ShowsDir, "Amélie Show", "Season 01", "Amélie Show - S01E01.mkv")
	writeFile(t, existing, "already here")

	src := filepath.Join(p.cfg.DropFolder, "Amelie.Show.S01E02.1080p.HEVC.x265-MeGusta.mkv")
	writeFile(t, src, "dummy")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	wantDestDir := filepath.Join(p.cfg.ShowsDir, "Amelie Show", "Season 01")
	if pl.DestDir != wantDestDir {
		t.Fatalf("DestDir = %q, want %q (must create its own folder, not reroute into the existing diacritic variant)", pl.DestDir, wantDestDir)
	}
}

// TestPlan_Duplicate_ShowFuzzy_DifferentYearsNoAction covers the
// no-ambiguity case mirroring the movie side: an existing fuzzy-matching
// show folder with an explicit, differing year is treated as evidence of a
// different show (e.g. a reboot), not a possible duplicate -- the new
// folder is still created under its own year, same as if no fuzzy match
// existed at all.
func TestPlan_Duplicate_ShowFuzzy_DifferentYearsNoAction(t *testing.T) {
	p := newTestProcessor(t)

	existing := filepath.Join(p.cfg.ShowsDir, "Amélie Show (2010)", "Season 01", "Amélie Show (2010) - S01E01.mkv")
	writeFile(t, existing, "already here")

	src := filepath.Join(p.cfg.DropFolder, "Amelie.Show.2020.S01E02.1080p.HEVC.x265-MeGusta.mkv")
	writeFile(t, src, "dummy")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	wantDestDir := filepath.Join(p.cfg.ShowsDir, "Amelie Show (2020)", "Season 01")
	if pl.DestDir != wantDestDir {
		t.Fatalf("DestDir = %q, want %q", pl.DestDir, wantDestDir)
	}
	if pl.ShowYear != "2020" {
		t.Fatalf("ShowYear = %q, want %q", pl.ShowYear, "2020")
	}
}

// --- resolution_aware -----------------------------------------------------

// TestPlan_ResolutionAware_MovieSuffix covers the movie branch: the detected
// resolution is appended to DestRadix / DestMainPath, the containing folder
// stays resolution-free, and MetadataTitle keeps the tag-facing name clean.
func TestPlan_ResolutionAware_MovieSuffix(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Interstellar.2014.1080p.BluRay.x265-GROUP.mkv")
	writeFile(t, src, "dummy")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.Resolution != "1080p" {
		t.Fatalf("Resolution = %q, want %q", pl.Resolution, "1080p")
	}
	if pl.DestRadix != "Interstellar (2014) - 1080p" {
		t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Interstellar (2014) - 1080p")
	}
	if pl.MetadataTitle != "Interstellar (2014)" {
		t.Fatalf("MetadataTitle = %q, want %q", pl.MetadataTitle, "Interstellar (2014)")
	}
	wantDir := filepath.Join(p.cfg.MoviesDir, "Interstellar (2014)")
	if pl.DestDir != wantDir {
		t.Fatalf("DestDir = %q, want %q (folder must stay resolution-free)", pl.DestDir, wantDir)
	}
	if got := filepath.Base(pl.DestMainPath); got != "Interstellar (2014) - 1080p.mkv" {
		t.Fatalf("DestMainPath base = %q, want %q", got, "Interstellar (2014) - 1080p.mkv")
	}
}

// TestPlan_ResolutionAware_ShowSuffix covers the show branch, including the
// redundant "2160p 4K UHD" case collapsing to a single token.
func TestPlan_ResolutionAware_ShowSuffix(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Breaking.Bad.S03E07.2160p.4K.UHD.WEB-DL.mkv")
	writeFile(t, src, "dummy")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.Resolution != "2160p" {
		t.Fatalf("Resolution = %q, want %q", pl.Resolution, "2160p")
	}
	if pl.DestRadix != "Breaking Bad - S03E07 - 2160p" {
		t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Breaking Bad - S03E07 - 2160p")
	}
	if pl.MetadataTitle != "Breaking Bad - S03E07" {
		t.Fatalf("MetadataTitle = %q, want %q", pl.MetadataTitle, "Breaking Bad - S03E07")
	}
	if got := filepath.Base(pl.DestMainPath); got != "Breaking Bad - S03E07 - 2160p.mkv" {
		t.Fatalf("DestMainPath base = %q, want %q", got, "Breaking Bad - S03E07 - 2160p.mkv")
	}
}

// TestPlan_ResolutionAware_ShowEpisodeRange confirms a multi-episode range
// composes correctly with the resolution suffix: DestRadix carries both the
// range and the resolution, while MetadataTitle stays resolution-free.
func TestPlan_ResolutionAware_ShowEpisodeRange(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Breaking.Bad.S03E07-E08.2160p.4K.UHD.WEB-DL.mkv")
	writeFile(t, src, "dummy")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.Episode != 7 || pl.EpisodeEnd != 8 {
		t.Fatalf("Episode/EpisodeEnd = %d/%d, want 7/8", pl.Episode, pl.EpisodeEnd)
	}
	if pl.DestRadix != "Breaking Bad - S03E07-E08 - 2160p" {
		t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Breaking Bad - S03E07-E08 - 2160p")
	}
	if pl.MetadataTitle != "Breaking Bad - S03E07-E08" {
		t.Fatalf("MetadataTitle = %q, want %q", pl.MetadataTitle, "Breaking Bad - S03E07-E08")
	}
}

// TestPlan_ResolutionAware_OffLeavesNameUnchanged confirms the toggle-off
// path is byte-for-byte identical to today even when a resolution is present
// in the source name (it is still detected, just not appended).
func TestPlan_ResolutionAware_OffLeavesNameUnchanged(t *testing.T) {
	p := newTestProcessor(t) // ResolutionAware not set

	src := filepath.Join(p.cfg.DropFolder, "Interstellar.2014.1080p.BluRay.x265-GROUP.mkv")
	writeFile(t, src, "dummy")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.Resolution != "1080p" {
		t.Fatalf("Resolution = %q, want %q (still detected)", pl.Resolution, "1080p")
	}
	if pl.DestRadix != "Interstellar (2014)" {
		t.Fatalf("DestRadix = %q, want unchanged %q", pl.DestRadix, "Interstellar (2014)")
	}
	if got := filepath.Base(pl.DestMainPath); got != "Interstellar (2014).mkv" {
		t.Fatalf("DestMainPath base = %q, want %q", got, "Interstellar (2014).mkv")
	}
}

// TestPlan_ResolutionAware_Duplicate_SameResolution: a re-download at the
// same resolution as the library copy is still a duplicate.
func TestPlan_ResolutionAware_Duplicate_SameResolution(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Interstellar.2014.1080p.BluRay.mkv")
	writeFile(t, src, "dummy")
	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Interstellar (2014)", "Interstellar (2014) - 1080p.mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if !pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = false, want true")
	}
}

// TestPlan_ResolutionAware_Movie_DifferentResolution_SortsAlongside: a movie
// re-download at a *different* resolution is no longer a duplicate -- it sorts
// into the same folder as a distinct resolution-qualified file.
func TestPlan_ResolutionAware_Movie_DifferentResolution_SortsAlongside(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Interstellar.2014.1080p.BluRay.mkv")
	writeFile(t, src, "dummy")
	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Interstellar (2014)", "Interstellar (2014) - 2160p.mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = true, want false (different resolution sorts alongside)")
	}
	if got := filepath.Base(pl.DestMainPath); got != "Interstellar (2014) - 1080p.mkv" {
		t.Fatalf("DestMainPath base = %q, want %q", got, "Interstellar (2014) - 1080p.mkv")
	}
	if got := filepath.Base(pl.DupVerdict.Path); got != "Interstellar (2014) - 2160p.mkv" {
		t.Fatalf("AlongsidePath base = %q, want the existing 2160p copy recorded", got)
	}
}

// A pure different-resolution add records the existing copy on Plan.DupVerdict.Path
// (so --plan can show the folder isn't empty) but does NOT emit the "alongside
// existing" INFO at Plan time -- that line is Apply's, where the move has
// actually happened.
func TestPlan_ResolutionAware_Movie_DifferentResolution_RecordsAlongsidePath(t *testing.T) {
	p, logs := newTestProcessorResolutionAwareWithLog(t)

	src := filepath.Join(p.cfg.DropFolder, "Interstellar.2014.2160p.BluRay.mkv")
	writeFile(t, src, "dummy")
	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Interstellar (2014)", "Interstellar (2014) - 1080p.mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = true, want false")
	}
	if got := filepath.Base(pl.DupVerdict.Path); got != "Interstellar (2014) - 1080p.mkv" {
		t.Fatalf("DupVerdict.Path base = %q, want %q", got, "Interstellar (2014) - 1080p.mkv")
	}
	if strings.Contains(logs.String(), "alongside existing") {
		t.Fatalf("Plan must not emit the 'alongside existing' INFO (it's Apply's); log:\n%s", logs.String())
	}
}

// TestPlan_ResolutionAware_Movie_UntaggedExisting_TaggedIncoming_HeldForReview:
// a library file with no resolution suffix (sorted before the toggle, or
// hand-named) can't be safely told apart from an incoming tagged copy at
// filename level, so it's held for review with a non-blocking WARNING rather
// than sorted in alongside it.
func TestPlan_ResolutionAware_Movie_UntaggedExisting_TaggedIncoming_HeldForReview(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Interstellar.2014.1080p.BluRay.mkv")
	writeFile(t, src, "dummy")
	existing := filepath.Join(p.cfg.MoviesDir, "Interstellar (2014)", "Interstellar (2014).mkv")
	writeFile(t, existing, "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Kind != DuplicateReviewHold {
		t.Fatalf("DupVerdict.Kind = %v, want DuplicateReviewHold", pl.DupVerdict.Kind)
	}
	if pl.DupVerdict.Path != existing {
		t.Fatalf("DupVerdict.Path = %q, want %q", pl.DupVerdict.Path, existing)
	}
}

// TestPlan_ResolutionAware_Movie_UntaggedIncoming_TaggedExisting_HeldForReview:
// an incoming file with no detectable resolution that collides with a
// resolution-tagged library copy can't be named safely alongside it, so the
// plan is a review hold (DupVerdict.Kind == DuplicateReviewHold, no move).
func TestPlan_ResolutionAware_Movie_UntaggedIncoming_TaggedExisting_HeldForReview(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Interstellar.2014.BluRay.mkv") // no resolution token
	writeFile(t, src, "dummy")
	existing := filepath.Join(p.cfg.MoviesDir, "Interstellar (2014)", "Interstellar (2014) - 1080p.mkv")
	writeFile(t, existing, "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.Resolution != "" {
		t.Fatalf("Resolution = %q, want empty (test needs an untagged incoming file)", pl.Resolution)
	}
	if pl.DupVerdict.Kind != DuplicateReviewHold {
		t.Fatalf("DupVerdict.Kind = %v, want DuplicateReviewHold", pl.DupVerdict.Kind)
	}
	if pl.DupVerdict.Path != existing {
		t.Fatalf("DupVerdict.Path = %q, want %q", pl.DupVerdict.Path, existing)
	}
}

// TestPlan_ResolutionAware_Movie_UntaggedIncoming_UntaggedExisting_Duplicate:
// an untagged incoming file that exactly matches an untagged library file is
// still a plain duplicate skip.
// TestPlan_DatedEpisode_DuplicateDetection proves checkShowDuplicate needs no
// changes for a date-identified episode: identity is keyed on
// pl.MetadataTitle as an opaque string ("<ShowName> - <YYYY-MM-DD>"), so the
// same exact-duplicate scan that already works for SxxEyy-named episodes
// works here too.
func TestPlan_DatedEpisode_DuplicateDetection(t *testing.T) {
	p := newTestProcessor(t)

	src := filepath.Join(p.cfg.DropFolder, "Panorama.15-05-2018.Web-DL.540p.mp4")
	writeFile(t, src, "dummy")
	existing := filepath.Join(p.cfg.ShowsDir, "Panorama", "Season 2018", "Panorama - 2018-05-15.mp4")
	writeFile(t, existing, "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Kind != DuplicateExact {
		t.Fatalf("DupVerdict.Kind = %v, want DuplicateExact", pl.DupVerdict.Kind)
	}
	if pl.DupVerdict.Path != existing {
		t.Fatalf("DupVerdict.Path = %q, want %q", pl.DupVerdict.Path, existing)
	}
}

func TestPlan_ResolutionAware_Movie_UntaggedIncoming_UntaggedExisting_Duplicate(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Interstellar.2014.BluRay.mkv")
	writeFile(t, src, "dummy")
	existing := filepath.Join(p.cfg.MoviesDir, "Interstellar (2014)", "Interstellar (2014).mkv")
	writeFile(t, existing, "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Kind != DuplicateExact {
		t.Fatalf("DupVerdict.Kind = %v, want DuplicateExact", pl.DupVerdict.Kind)
	}
	if pl.DupVerdict.Path != existing {
		t.Fatalf("DupVerdict.Path = %q, want %q", pl.DupVerdict.Path, existing)
	}
}

// TestPlan_ResolutionAware_Duplicate_ShowDifferentResolution mirrors the
// movie different-resolution case for the show branch: a re-download at a
// different resolution is no longer a duplicate skip -- it sorts in
// alongside the existing episode, same as movies.
func TestPlan_ResolutionAware_Duplicate_ShowDifferentResolution(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Deadwood.S01E01.1080p.HEVC.x265.mkv")
	writeFile(t, src, "dummy")
	existing := filepath.Join(p.cfg.ShowsDir, "Deadwood", "Season 01", "Deadwood - S01E01 - 720p.mkv")
	writeFile(t, existing, "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = true, want false (different resolution sorts alongside)")
	}
	if pl.DupVerdict.Kind != DuplicateSortAlong {
		t.Fatalf("DupVerdict.Kind = %v, want DuplicateSortAlong", pl.DupVerdict.Kind)
	}
	if pl.DupVerdict.Path != existing {
		t.Fatalf("DupVerdict.Path = %q, want %q", pl.DupVerdict.Path, existing)
	}
}

// TestPlan_ResolutionAware_Duplicate_ShowDifferentResolution_CrossContainer
// reproduces the real-world case that surfaced the cross-extension bug: an
// existing episode in one container (.mkv) must still be recognized as the
// same episode as an incoming re-download in a different container (.mp4) --
// container format was never part of a show's identity. At different
// resolutions, that recognition now means sorting in alongside, not skipping.
func TestPlan_ResolutionAware_Duplicate_ShowDifferentResolution_CrossContainer(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Lanterns.S01E06.2160p.AMZN.WEB-DL.DV.HDR10+[Ben The Men].mp4")
	writeFile(t, src, "dummy")
	existing := filepath.Join(p.cfg.ShowsDir, "Lanterns", "Season 01", "Lanterns - S01E06 - 1080p.mkv")
	writeFile(t, existing, "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = true, want false (cross-container, different resolution sorts alongside)")
	}
	if pl.DupVerdict.Kind != DuplicateSortAlong {
		t.Fatalf("DupVerdict.Kind = %v, want DuplicateSortAlong", pl.DupVerdict.Kind)
	}
	if pl.DupVerdict.Path != existing {
		t.Fatalf("DupVerdict.Path = %q, want %q", pl.DupVerdict.Path, existing)
	}
}

// TestPlan_ResolutionAware_Duplicate_ShowSameResolution_CrossContainer is the
// same-resolution counterpart: a same-resolution re-download in a different
// container is still an exact duplicate, not just a resolution-mismatch skip.
func TestPlan_ResolutionAware_Duplicate_ShowSameResolution_CrossContainer(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Lanterns.S01E06.1080p.AMZN.WEB-DL.mp4")
	writeFile(t, src, "dummy")
	existing := filepath.Join(p.cfg.ShowsDir, "Lanterns", "Season 01", "Lanterns - S01E06 - 1080p.mkv")
	writeFile(t, existing, "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if !pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = false, want true (same-resolution cross-container match)")
	}
	if pl.DupVerdict.Path != existing {
		t.Fatalf("DupVerdict.Path = %q, want %q", pl.DupVerdict.Path, existing)
	}
}

// TestPlan_ResolutionAware_Show_UntaggedExisting_TaggedIncoming_HeldForReview
// mirrors the movie case: a library episode with no resolution suffix can't
// be safely told apart from an incoming tagged copy at filename level, so
// it's held for review with a non-blocking WARNING rather than sorted in
// alongside it.
func TestPlan_ResolutionAware_Show_UntaggedExisting_TaggedIncoming_HeldForReview(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Deadwood.S01E01.1080p.BluRay.mkv")
	writeFile(t, src, "dummy")
	existing := filepath.Join(p.cfg.ShowsDir, "Deadwood", "Season 01", "Deadwood - S01E01.mkv")
	writeFile(t, existing, "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Kind != DuplicateReviewHold {
		t.Fatalf("DupVerdict.Kind = %v, want DuplicateReviewHold", pl.DupVerdict.Kind)
	}
	if pl.DupVerdict.Path != existing {
		t.Fatalf("DupVerdict.Path = %q, want %q", pl.DupVerdict.Path, existing)
	}
}

// TestPlan_ResolutionAware_Show_UntaggedIncoming_TaggedExisting_HeldForReview
// mirrors the movie case: an incoming episode with no detectable resolution
// that collides with a resolution-tagged library copy can't be named safely
// alongside it, so the plan is a review hold.
func TestPlan_ResolutionAware_Show_UntaggedIncoming_TaggedExisting_HeldForReview(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Deadwood.S01E01.BluRay.mkv") // no resolution token
	writeFile(t, src, "dummy")
	existing := filepath.Join(p.cfg.ShowsDir, "Deadwood", "Season 01", "Deadwood - S01E01 - 1080p.mkv")
	writeFile(t, existing, "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.Resolution != "" {
		t.Fatalf("Resolution = %q, want empty (test needs an untagged incoming file)", pl.Resolution)
	}
	if pl.DupVerdict.Kind != DuplicateReviewHold {
		t.Fatalf("DupVerdict.Kind = %v, want DuplicateReviewHold", pl.DupVerdict.Kind)
	}
	if pl.DupVerdict.Path != existing {
		t.Fatalf("DupVerdict.Path = %q, want %q", pl.DupVerdict.Path, existing)
	}
}

// TestPlan_ResolutionAware_Show_UntaggedIncoming_UntaggedExisting_Duplicate
// mirrors the movie case: an untagged incoming episode that exactly matches
// an untagged library episode is still a plain duplicate skip.
func TestPlan_ResolutionAware_Show_UntaggedIncoming_UntaggedExisting_Duplicate(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Deadwood.S01E01.BluRay.mkv")
	writeFile(t, src, "dummy")
	existing := filepath.Join(p.cfg.ShowsDir, "Deadwood", "Season 01", "Deadwood - S01E01.mkv")
	writeFile(t, existing, "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Kind != DuplicateExact {
		t.Fatalf("DupVerdict.Kind = %v, want DuplicateExact", pl.DupVerdict.Kind)
	}
	if pl.DupVerdict.Path != existing {
		t.Fatalf("DupVerdict.Path = %q, want %q", pl.DupVerdict.Path, existing)
	}
}

// TestPlan_ResolutionAware_Off_Show_IdentityMatchIgnoresResolution is the new
// off-path rule: with resolution_aware = false, resolution is not part of a
// show's identity at all, so a match at *any* resolution (or none) is still a
// duplicate -- unlike the resolution_aware = true table's sort-alongside
// behavior for a genuine resolution difference.
func TestPlan_ResolutionAware_Off_Show_IdentityMatchIgnoresResolution(t *testing.T) {
	p := newTestProcessor(t) // ResolutionAware not set

	src := filepath.Join(p.cfg.DropFolder, "Deadwood.S01E01.2160p.BluRay.mkv")
	writeFile(t, src, "dummy")
	existing := filepath.Join(p.cfg.ShowsDir, "Deadwood", "Season 01", "Deadwood - S01E01 - 1080p.mkv")
	writeFile(t, existing, "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if !pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = false, want true (identity match regardless of resolution)")
	}
	if pl.DupVerdict.Path != existing {
		t.Fatalf("DupVerdict.Path = %q, want %q", pl.DupVerdict.Path, existing)
	}
}

// TestPlan_PreserveEpisodeTitles_ResolutionAware_DedupIgnoresExistingTitleText
// is the regression this whole change exists to fix: a library episode that
// *already carries a title* (different text than what would be freshly
// parsed today, or none at all) must still be recognized as the same episode
// as a re-download. showIdentityMatch's prefix check, not a flat equality
// against pl.MetadataTitle, is what makes this work.
func TestPlan_PreserveEpisodeTitles_ResolutionAware_DedupIgnoresExistingTitleText(t *testing.T) {
	p := newTestProcessorPreserveEpisodeTitlesAndResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Lanterns - S01E06 - Bad Optics.mkv")
	writeFile(t, src, "dummy")
	existing := filepath.Join(p.cfg.ShowsDir, "Lanterns", "Season 01", "Lanterns - S01E06 - A Totally Different Title.mkv")
	writeFile(t, existing, "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if !pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = false, want true (title text must not defeat identity match)")
	}
	if pl.DupVerdict.Path != existing {
		t.Fatalf("DupVerdict.Path = %q, want %q", pl.DupVerdict.Path, existing)
	}
}

// TestPlan_ResolutionAware_Duplicate_DifferentEpisodeNotFlagged ensures the
// directory scan doesn't false-positive against an unrelated sibling. Uses
// the show branch, which (unlike movies) has no fuzzy folder-name fallback to
// muddy the assertion.
func TestPlan_ResolutionAware_Duplicate_DifferentEpisodeNotFlagged(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Deadwood.S01E02.1080p.HEVC.x265.mkv")
	writeFile(t, src, "dummy")
	writeFile(t, filepath.Join(p.cfg.ShowsDir, "Deadwood", "Season 01", "Deadwood - S01E01 - 1080p.mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = true, want false (different episode)")
	}
}

// TestPlan_PreserveEpisodeTitles_CleanTitleKept covers the motivating case:
// an already-clean dash-separated episode title is kept in DestRadix instead
// of discarded, while MetadataTitle stays title-free (the identity string).
func TestPlan_PreserveEpisodeTitles_CleanTitleKept(t *testing.T) {
	p := newTestProcessorPreserveEpisodeTitles(t)

	src := filepath.Join(p.cfg.DropFolder, "Lanterns - S01E06 - Bad Optics.mkv")
	writeFile(t, src, "dummy")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.EpisodeTitle != "Bad Optics" {
		t.Fatalf("EpisodeTitle = %q, want %q", pl.EpisodeTitle, "Bad Optics")
	}
	if pl.DestRadix != "Lanterns - S01E06 - Bad Optics" {
		t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Lanterns - S01E06 - Bad Optics")
	}
	if pl.MetadataTitle != "Lanterns - S01E06" {
		t.Fatalf("MetadataTitle = %q, want %q (title-free identity string)", pl.MetadataTitle, "Lanterns - S01E06")
	}
	if got := filepath.Base(pl.DestMainPath); got != "Lanterns - S01E06 - Bad Optics.mkv" {
		t.Fatalf("DestMainPath base = %q, want %q", got, "Lanterns - S01E06 - Bad Optics.mkv")
	}
}

// TestPlan_PreserveEpisodeTitles_JunkyTitleDropped confirms a dash-separated
// trailing title that still carries recognized release-tag junk falls back to
// today's no-title behavior exactly -- no partial salvage.
func TestPlan_PreserveEpisodeTitles_JunkyTitleDropped(t *testing.T) {
	p := newTestProcessorPreserveEpisodeTitles(t)

	src := filepath.Join(p.cfg.DropFolder, "Lanterns - S01E06 - Bad Optics WEB-DL.mkv")
	writeFile(t, src, "dummy")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.EpisodeTitle != "" {
		t.Fatalf("EpisodeTitle = %q, want empty (junky trailing text)", pl.EpisodeTitle)
	}
	if pl.DestRadix != "Lanterns - S01E06" {
		t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Lanterns - S01E06")
	}
}

// TestPlan_PreserveEpisodeTitles_DotSeparatedTitleDropped confirms a scene-
// style dot-separated trailing title -- even one with no junk at all -- does
// not qualify, per the dash-convention-only scoping decision.
func TestPlan_PreserveEpisodeTitles_DotSeparatedTitleDropped(t *testing.T) {
	p := newTestProcessorPreserveEpisodeTitles(t)

	src := filepath.Join(p.cfg.DropFolder, "Lanterns.S01E06.Bad.Optics.mkv")
	writeFile(t, src, "dummy")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.EpisodeTitle != "" {
		t.Fatalf("EpisodeTitle = %q, want empty (dot-separated source)", pl.EpisodeTitle)
	}
	if pl.DestRadix != "Lanterns - S01E06" {
		t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Lanterns - S01E06")
	}
}

// TestPlan_PreserveEpisodeTitles_OffLeavesNameUnchanged confirms the toggle
// gates the whole feature -- an otherwise-qualifying clean title is still
// discarded when preserve_episode_titles is off.
func TestPlan_PreserveEpisodeTitles_OffLeavesNameUnchanged(t *testing.T) {
	p := newTestProcessor(t) // PreserveEpisodeTitles not set

	src := filepath.Join(p.cfg.DropFolder, "Lanterns - S01E06 - Bad Optics.mkv")
	writeFile(t, src, "dummy")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.EpisodeTitle != "" {
		t.Fatalf("EpisodeTitle = %q, want empty (feature off)", pl.EpisodeTitle)
	}
	if pl.DestRadix != "Lanterns - S01E06" {
		t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Lanterns - S01E06")
	}
}

// TestPlan_PreserveEpisodeTitles_WithResolutionAware_TitleThenResolution
// confirms the requested output shape when both toggles are on: the title is
// kept, the resolution qualifier still lands after it.
func TestPlan_PreserveEpisodeTitles_WithResolutionAware_TitleThenResolution(t *testing.T) {
	p := newTestProcessorPreserveEpisodeTitlesAndResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Lanterns - S01E06 - Bad Optics - 1080p.mkv")
	writeFile(t, src, "dummy")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.EpisodeTitle != "Bad Optics" {
		t.Fatalf("EpisodeTitle = %q, want %q", pl.EpisodeTitle, "Bad Optics")
	}
	if pl.DestRadix != "Lanterns - S01E06 - Bad Optics - 1080p" {
		t.Fatalf("DestRadix = %q, want %q", pl.DestRadix, "Lanterns - S01E06 - Bad Optics - 1080p")
	}
	if pl.MetadataTitle != "Lanterns - S01E06" {
		t.Fatalf("MetadataTitle = %q, want %q (title- and resolution-free identity string)", pl.MetadataTitle, "Lanterns - S01E06")
	}
}

// TestPlan_PreserveEpisodeTitles_ResolutionAware_DedupIgnoresTitleDifference
// is the correctness-critical case from the design doc: an episode already
// sorted into the library *without* a title (e.g. from before this feature
// was enabled) must still be recognized as a duplicate of a titled
// re-download of the *same* episode -- showIdentityMatch compares on the
// title-free MetadataTitle (permitting an optional title suffix on either
// side), so the title difference must not defeat dedup. See also
// TestPlan_PreserveEpisodeTitles_ResolutionAware_DedupIgnoresExistingTitleText
// for the companion case where the *library* file is the one with a title.
func TestPlan_PreserveEpisodeTitles_ResolutionAware_DedupIgnoresTitleDifference(t *testing.T) {
	p := newTestProcessorPreserveEpisodeTitlesAndResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Lanterns - S01E06 - Bad Optics.mkv")
	writeFile(t, src, "dummy")
	writeFile(t, filepath.Join(p.cfg.ShowsDir, "Lanterns", "Season 01", "Lanterns - S01E06.mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if !pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = false, want true (same episode, title-presence difference must not defeat dedup)")
	}
}

func TestPlan_HasResolutionSuffix(t *testing.T) {
	cases := []struct {
		name       string
		destRadix  string
		resolution string
		want       bool
	}{
		{"suffix present", "Movie (2020) - 1080p", "1080p", true},
		{"resolution detected but never appended (resolution_aware off)", "Movie (2020)", "1080p", false},
		{"no resolution detected", "Movie (2020)", "", false},
		{
			// DestRadix can diverge from the originally computed radix for a
			// reason that has nothing to do with the resolution suffix -- e.g.
			// planMovieResolutionAware's fuzzy-match path adopts an existing
			// library folder's real on-disk spelling. Resolution being
			// non-empty here must not be mistaken for the suffix having landed.
			name:       "DestRadix diverges for an unrelated reason (fuzzy folder adoption)",
			destRadix:  "Amélie (2001)",
			resolution: "1080p",
			want:       false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pl := Plan{DestRadix: c.destRadix, Resolution: c.resolution}
			if got := pl.HasResolutionSuffix(); got != c.want {
				t.Fatalf("HasResolutionSuffix() = %v, want %v (DestRadix=%q, Resolution=%q)", got, c.want, c.destRadix, c.resolution)
			}
		})
	}
}

func TestPlan_EpisodeLabel(t *testing.T) {
	cases := []struct {
		name        string
		season      int
		episode     int
		episodeEnd  int
		episodePart string
		want        string
	}{
		{"plain", 5, 8, 0, "", "5/8"},
		{"range", 5, 8, 9, "", "5/8-9"},
		{"split part", 3, 4, 0, "a", "3/4a"},
		{
			// EpisodeEnd and EpisodePart are set mutually exclusively by every
			// producer today (see the Plan.EpisodeEnd/EpisodePart field docs),
			// but this guards against a future parser change silently dropping
			// one of them from the label instead of combining both.
			name:        "range and split part both set",
			season:      5,
			episode:     8,
			episodeEnd:  9,
			episodePart: "a",
			want:        "5/8a-9",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pl := Plan{Season: c.season, Episode: c.episode, EpisodeEnd: c.episodeEnd, EpisodePart: c.episodePart}
			if got := pl.EpisodeLabel(); got != c.want {
				t.Fatalf("EpisodeLabel() = %q, want %q", got, c.want)
			}
		})
	}
}

// --- resolution_aware: movie folder scan + decision table (pure) ----------

func TestScanMovieFolderForResolution(t *testing.T) {
	// pl fields the scan reads. Incoming is a tagged 2160p "Movie (2020)".
	plTagged := &Plan{
		Category:      CategoryMovie,
		MainExt:       ".mkv",
		DestRadix:     "Movie (2020) - 2160p",
		MetadataTitle: "Movie (2020)",
	}
	// Incoming with no resolution: DestRadix == MetadataTitle.
	plUntagged := &Plan{
		Category:      CategoryMovie,
		MainExt:       ".mkv",
		DestRadix:     "Movie (2020)",
		MetadataTitle: "Movie (2020)",
	}
	// .srt/.jpg are deliberately absent -- a sidecar must never be mistaken
	// for a variant just because the ext-equality-to-incoming filter is gone.
	mainExtSet := map[string]struct{}{".mkv": {}, ".mp4": {}}

	cls := func(sc resScan) string {
		switch {
		case sc.exactMatchPath != "":
			return "exact"
		case sc.untaggedSiblingPath != "":
			return "untagged"
		case sc.variantPath != "":
			return "variant"
		default:
			return "none"
		}
	}

	cases := []struct {
		name  string
		pl    *Plan
		files []string
		want  string
	}{
		{"tagged: same-res present", plTagged, []string{"Movie (2020) - 2160p.mkv"}, "exact"},
		{"tagged: different-res only", plTagged, []string{"Movie (2020) - 1080p.mkv"}, "variant"},
		{"tagged: untagged sibling", plTagged, []string{"Movie (2020).mkv"}, "untagged"},
		{"tagged: case-insensitive exact", plTagged, []string{"movie (2020) - 2160p.mkv"}, "exact"},
		// Container format isn't part of a movie's identity -- a same-resolution
		// copy in a different container is still an exact match, and a
		// different-resolution copy in a different container is still a variant.
		{"tagged: same res, different container is still exact", plTagged, []string{"Movie (2020) - 2160p.mp4"}, "exact"},
		{"tagged: different res, different container is still a variant", plTagged, []string{"Movie (2020) - 1080p.mp4"}, "variant"},
		{"tagged: non-media sidecar with matching stem ignored", plTagged, []string{"Movie (2020) - 1080p.srt"}, "none"},
		{"tagged: unrelated media only", plTagged, []string{"Something Else.mkv"}, "none"},
		{"tagged: mid-name token not stripped", plTagged, []string{"Movie (2020) - 1080p - Directors Cut.mkv"}, "none"},
		{"untagged: exact untagged present", plUntagged, []string{"Movie (2020).mkv"}, "exact"},
		{"untagged: tagged variant present", plUntagged, []string{"Movie (2020) - 1080p.mkv"}, "variant"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, f := range c.files {
				writeFile(t, filepath.Join(dir, f), "x")
			}
			sc, err := scanMovieFolderForResolution(dir, c.pl, mainExtSet)
			if err != nil {
				t.Fatalf("scanMovieFolderForResolution: %v", err)
			}
			if !sc.dirExists {
				t.Fatalf("dirExists = false, want true")
			}
			if got := cls(sc); got != c.want {
				t.Fatalf("classification = %q, want %q (scan=%+v)", got, c.want, sc)
			}
		})
	}
}

func TestScanMovieFolderForResolution_MissingDir(t *testing.T) {
	pl := &Plan{Category: CategoryMovie, MainExt: ".mkv", DestRadix: "X", MetadataTitle: "X"}
	sc, err := scanMovieFolderForResolution(filepath.Join(t.TempDir(), "nope"), pl, map[string]struct{}{".mkv": {}})
	if err != nil {
		t.Fatalf("err = %v, want nil for a missing dir", err)
	}
	if sc.dirExists {
		t.Fatalf("dirExists = true, want false")
	}
}

func TestDecideResolutionDuplicate(t *testing.T) {
	cases := []struct {
		name        string
		sc          resScan
		tagged      bool
		wantVerdict DuplicateKind
		wantMatch   string
		wantWarn    bool
	}{
		{
			name:        "exact match wins regardless of tagged",
			sc:          resScan{exactMatchPath: "/lib/M - 2160p.mkv", variantPath: "/lib/M - 1080p.mkv"},
			tagged:      true,
			wantVerdict: DuplicateExact,
			wantMatch:   "/lib/M - 2160p.mkv",
		},
		{
			name:        "tagged + different-res variant -> sort along, no warn",
			sc:          resScan{variantPath: "/lib/M - 1080p.mkv"},
			tagged:      true,
			wantVerdict: DuplicateSortAlong,
		},
		{
			name:        "tagged + untagged sibling -> review, with warn",
			sc:          resScan{untaggedSiblingPath: "/lib/M.mkv"},
			tagged:      true,
			wantVerdict: DuplicateReviewHold,
			wantMatch:   "/lib/M.mkv",
			wantWarn:    true,
		},
		{
			name:        "untagged incoming + tagged variant -> review, with warn",
			sc:          resScan{variantPath: "/lib/M - 1080p.mkv"},
			tagged:      false,
			wantVerdict: DuplicateReviewHold,
			wantMatch:   "/lib/M - 1080p.mkv",
			wantWarn:    true,
		},
		{
			name:        "nothing in folder -> none",
			sc:          resScan{},
			tagged:      true,
			wantVerdict: DuplicateNone,
		},
		{
			name:        "untagged incoming + untagged sibling only -> none (exact would have caught a real match)",
			sc:          resScan{untaggedSiblingPath: "/lib/M.mkv"},
			tagged:      false,
			wantVerdict: DuplicateNone,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v, match, warn := decideResolutionDuplicate(c.sc, c.tagged)
			if v != c.wantVerdict {
				t.Fatalf("verdict = %d, want %d", v, c.wantVerdict)
			}
			if match != c.wantMatch {
				t.Fatalf("matchPath = %q, want %q", match, c.wantMatch)
			}
			if (warn != "") != c.wantWarn {
				t.Fatalf("warn = %q, wantWarn = %v", warn, c.wantWarn)
			}
		})
	}
}

// TestWarnPossibleDuplicateMovieFolder pins the exact WARNING wording and
// history fields shared by both of Plan's tier2 call sites (the
// resolution_aware-off fuzzy fallback in planForMain and
// planMovieResolutionAware's own fuzzy fallback) -- neither call-site test
// asserts message content directly, so this is the one place a future wording
// or field change to either site is guaranteed to be checked.
func TestWarnPossibleDuplicateMovieFolder(t *testing.T) {
	p, console, historyPath := newTestProcessorResolutionAwareWithSinks(t)

	tier2 := []movieFuzzyMatch{{folder: "Survivor (1997)"}, {folder: "Survivor (1998)"}}
	warnPossibleDuplicateMovieFolder(p, "/library/Movies", "Survivor", tier2)

	wantLine := `WARNING  possible duplicate movie: "Survivor" may match existing folder(s): Survivor (1997), Survivor (1998)`
	if got := console.String(); !strings.Contains(got, wantLine) {
		t.Fatalf("console missing expected WARNING line %q; got:\n%s", wantLine, got)
	}

	entry := readHistoryEvent(t, historyPath, logging.EventProcessorMovieDuplicateNotice)
	if entry.Message != "" {
		t.Fatalf("history msg = %q, want empty -- fields are the record", entry.Message)
	}
	wantFields := map[string]string{
		"movies_dir": "/library/Movies",
		"incoming":   "Survivor",
		"candidates": "Survivor (1997), Survivor (1998)",
	}
	for k, want := range wantFields {
		got, _ := entry.Fields[k].(string)
		if got != want {
			t.Fatalf("history field %q = %q, want %q", k, got, want)
		}
	}
}

func TestWarnPossibleDuplicateMovieFolder_EmptyTier2IsNoOp(t *testing.T) {
	p, console, historyPath := newTestProcessorResolutionAwareWithSinks(t)

	warnPossibleDuplicateMovieFolder(p, "/library/Movies", "Survivor", nil)

	if got := console.String(); got != "" {
		t.Fatalf("expected no console output for an empty tier2, got:\n%s", got)
	}
	raw, err := os.ReadFile(historyPath) //nolint:gosec // test-owned temp path
	if err == nil && strings.TrimSpace(string(raw)) != "" {
		t.Fatalf("expected no history entries for an empty tier2, got:\n%s", raw)
	}
}

// --- resolution_aware: movie Plan-level decision matrix (exact folder) ----

func TestPlan_ResolutionAware_MovieDecisionMatrix(t *testing.T) {
	cases := []struct {
		name              string
		incoming          string
		existing          []string
		wantDup           bool
		wantReview        bool
		wantDestBase      string // only checked when !wantDup
		wantAlongsideBase string // "" => DupVerdict.Kind must not be DuplicateSortAlong
	}{
		{
			name:     "same resolution present -> duplicate",
			incoming: "Interstellar.2014.2160p.BluRay.mkv",
			existing: []string{"Interstellar (2014) - 2160p.mkv"},
			wantDup:  true,
		},
		{
			name:              "different resolution only -> sort alongside",
			incoming:          "Interstellar.2014.2160p.BluRay.mkv",
			existing:          []string{"Interstellar (2014) - 1080p.mkv"},
			wantDestBase:      "Interstellar (2014) - 2160p.mkv",
			wantAlongsideBase: "Interstellar (2014) - 1080p.mkv",
		},
		{
			name:              "multiple different resolutions -> sort alongside",
			incoming:          "Interstellar.2014.2160p.BluRay.mkv",
			existing:          []string{"Interstellar (2014) - 1080p.mkv", "Interstellar (2014) - 720p.mkv"},
			wantDestBase:      "Interstellar (2014) - 2160p.mkv",
			wantAlongsideBase: "Interstellar (2014) - 1080p.mkv",
		},
		{
			name:       "untagged sibling only -> held for review (+warn)",
			incoming:   "Interstellar.2014.2160p.BluRay.mkv",
			existing:   []string{"Interstellar (2014).mkv"},
			wantDup:    true,
			wantReview: true,
		},
		{
			name:       "untagged sibling + different resolution -> held for review (+warn)",
			incoming:   "Interstellar.2014.2160p.BluRay.mkv",
			existing:   []string{"Interstellar (2014).mkv", "Interstellar (2014) - 1080p.mkv"},
			wantDup:    true,
			wantReview: true,
		},
		{
			name:     "untagged sibling + same resolution -> duplicate (exact wins)",
			incoming: "Interstellar.2014.2160p.BluRay.mkv",
			existing: []string{"Interstellar (2014).mkv", "Interstellar (2014) - 2160p.mkv"},
			wantDup:  true,
		},
		{
			name:         "unrelated media only -> sort in",
			incoming:     "Interstellar.2014.2160p.BluRay.mkv",
			existing:     []string{"Unrelated Movie.mkv"},
			wantDestBase: "Interstellar (2014) - 2160p.mkv",
		},
		{
			// Container format isn't part of a movie's identity -- a
			// different-resolution sibling in a different container is still
			// recognized and sorted in alongside it, same as the same-container
			// case above.
			name:              "different resolution, different extension -> sort alongside",
			incoming:          "Interstellar.2014.2160p.BluRay.mkv",
			existing:          []string{"Interstellar (2014) - 1080p.mp4"},
			wantDestBase:      "Interstellar (2014) - 2160p.mkv",
			wantAlongsideBase: "Interstellar (2014) - 1080p.mp4",
		},
		{
			name:     "case-only on-disk difference -> duplicate",
			incoming: "Interstellar.2014.2160p.BluRay.mkv",
			existing: []string{"interstellar (2014) - 2160p.mkv"},
			wantDup:  true,
		},
		{
			name:         "mid-name token not stripped -> sort in (documented gap)",
			incoming:     "Interstellar.2014.2160p.BluRay.mkv",
			existing:     []string{"Interstellar (2014) - 1080p - Directors Cut.mkv"},
			wantDestBase: "Interstellar (2014) - 2160p.mkv",
		},
		{
			name:     "untagged incoming + untagged existing -> duplicate",
			incoming: "Interstellar.2014.BluRay.mkv",
			existing: []string{"Interstellar (2014).mkv"},
			wantDup:  true,
		},
		{
			name:       "untagged incoming + tagged existing -> held for review",
			incoming:   "Interstellar.2014.BluRay.mkv",
			existing:   []string{"Interstellar (2014) - 1080p.mkv"},
			wantDup:    true,
			wantReview: true,
		},
		{
			name:         "untagged incoming + unrelated media -> sort in",
			incoming:     "Interstellar.2014.BluRay.mkv",
			existing:     []string{"Unrelated Movie.mkv"},
			wantDestBase: "Interstellar (2014).mkv",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := newTestProcessorResolutionAware(t)
			src := filepath.Join(p.cfg.DropFolder, c.incoming)
			writeFile(t, src, "dummy")
			for _, f := range c.existing {
				writeFile(t, filepath.Join(p.cfg.MoviesDir, "Interstellar (2014)", f), "already here")
			}

			pl, err := planOne(t, p, src)
			if err != nil {
				t.Fatalf("Plan() error: %v", err)
			}
			if pl.DupVerdict.Skip() != c.wantDup {
				t.Fatalf("DupVerdict.Skip() = %v, want %v", pl.DupVerdict.Skip(), c.wantDup)
			}
			if (pl.DupVerdict.Kind == DuplicateReviewHold) != c.wantReview {
				t.Fatalf("DupVerdict.Kind == DuplicateReviewHold: %v, want %v", pl.DupVerdict.Kind == DuplicateReviewHold, c.wantReview)
			}
			if !c.wantDup && c.wantDestBase != "" {
				if got := filepath.Base(pl.DestMainPath); got != c.wantDestBase {
					t.Fatalf("DestMainPath base = %q, want %q", got, c.wantDestBase)
				}
			}
			gotAlongsideBase := ""
			if pl.DupVerdict.Kind == DuplicateSortAlong {
				gotAlongsideBase = filepath.Base(pl.DupVerdict.Path)
			}
			switch {
			case c.wantAlongsideBase == "" && gotAlongsideBase != "":
				t.Fatalf("alongside base = %q, want empty", gotAlongsideBase)
			case c.wantAlongsideBase != "" && gotAlongsideBase != c.wantAlongsideBase:
				t.Fatalf("alongside base = %q, want %q", gotAlongsideBase, c.wantAlongsideBase)
			}
		})
	}
}

// --- resolution_aware: movie fuzzy fallback (exact folder absent) --------

func TestPlan_ResolutionAware_MovieFuzzy_AdoptsFolder_DifferentResolution_SortsAlongside(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Amelie.2001.2160p.BluRay.mkv")
	writeFile(t, src, "dummy")
	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Amélie (2001)", "Amélie (2001) - 1080p.mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = true, want false")
	}
	if got := filepath.Base(pl.DestDir); got != "Amélie (2001)" {
		t.Fatalf("DestDir base = %q, want %q (adopt existing spelling)", got, "Amélie (2001)")
	}
	if pl.MetadataTitle != "Amélie (2001)" {
		t.Fatalf("MetadataTitle = %q, want %q", pl.MetadataTitle, "Amélie (2001)")
	}
	if got := filepath.Base(pl.DestMainPath); got != "Amélie (2001) - 2160p.mkv" {
		t.Fatalf("DestMainPath base = %q, want %q (radix keeps the resolution suffix)", got, "Amélie (2001) - 2160p.mkv")
	}
}

func TestPlan_ResolutionAware_MovieFuzzy_AdoptsFolder_SameResolution_Skips(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Amelie.2001.2160p.BluRay.mkv")
	writeFile(t, src, "dummy")
	existing := filepath.Join(p.cfg.MoviesDir, "Amélie (2001)", "Amélie (2001) - 2160p.mkv")
	writeFile(t, existing, "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Kind != DuplicateExact {
		t.Fatalf("DupVerdict.Kind = %v, want DuplicateExact", pl.DupVerdict.Kind)
	}
	if pl.DupVerdict.Path != existing {
		t.Fatalf("DupVerdict.Path = %q, want %q", pl.DupVerdict.Path, existing)
	}
}

func TestPlan_ResolutionAware_MovieFuzzy_AdoptsFolder_UntaggedIncoming_TaggedVariant_HeldForReview(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Amelie.2001.BluRay.mkv") // no resolution token
	writeFile(t, src, "dummy")
	existing := filepath.Join(p.cfg.MoviesDir, "Amélie (2001)", "Amélie (2001) - 1080p.mkv")
	writeFile(t, existing, "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Kind != DuplicateReviewHold {
		t.Fatalf("DupVerdict.Kind = %v, want DuplicateReviewHold", pl.DupVerdict.Kind)
	}
	if pl.DupVerdict.Path != existing {
		t.Fatalf("DupVerdict.Path = %q, want %q", pl.DupVerdict.Path, existing)
	}
}

func TestPlan_ResolutionAware_MovieFuzzy_NoMediaSignal_SortsIntoAdoptedFolder(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Amelie.2001.2160p.BluRay.mkv")
	writeFile(t, src, "dummy")
	// Folder matches by name+year but holds no recognizable media.
	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Amélie (2001)", "readme.txt"), "notes")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = true, want false (permissive: sort into the matched folder)")
	}
	if got := filepath.Base(pl.DestDir); got != "Amélie (2001)" {
		t.Fatalf("DestDir base = %q, want %q", got, "Amélie (2001)")
	}
	if got := filepath.Base(pl.DestMainPath); got != "Amélie (2001) - 2160p.mkv" {
		t.Fatalf("DestMainPath base = %q, want %q", got, "Amélie (2001) - 2160p.mkv")
	}
}

// The exact-spelling folder exists but doesn't hold this resolution: the fuzzy
// fallback must not run (it would self-match the folder and flag a duplicate).
func TestPlan_ResolutionAware_MovieFuzzy_SelfMatchNotTriggered(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Interstellar.2014.2160p.BluRay.mkv")
	writeFile(t, src, "dummy")
	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Interstellar (2014)", "Interstellar (2014) - 1080p.mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = true, want false (fuzzy self-match must not fire)")
	}
	if got := filepath.Base(pl.DestMainPath); got != "Interstellar (2014) - 2160p.mkv" {
		t.Fatalf("DestMainPath base = %q, want %q", got, "Interstellar (2014) - 2160p.mkv")
	}
}

// A year-asymmetric fuzzy match still only warns and creates the new folder.
func TestPlan_ResolutionAware_MovieFuzzy_Tier2_UnchangedWarnOnly(t *testing.T) {
	p := newTestProcessorResolutionAware(t)

	src := filepath.Join(p.cfg.DropFolder, "Survivor.2000.2160p.BluRay.mkv")
	writeFile(t, src, "dummy")
	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Survivor", "Survivor.mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = true, want false (tier 2 warns, doesn't skip)")
	}
	if got := filepath.Base(pl.DestDir); got != "Survivor (2000)" {
		t.Fatalf("DestDir base = %q, want %q (new folder from the parsed title)", got, "Survivor (2000)")
	}
}

// --- resolution_aware: show different-resolution sorts in alongside ------

// TestPlan_ResolutionAware_Show_DifferentResolution_RecordsAlongsidePath
// mirrors TestPlan_ResolutionAware_Movie_DifferentResolution_RecordsAlongsidePath:
// a different-resolution re-drop is no longer a skip, and Plan (unlike Apply)
// never emits the "alongside existing" INFO -- that line is logged only once
// the move actually lands, so it must never appear during a preview.
func TestPlan_ResolutionAware_Show_DifferentResolution_RecordsAlongsidePath(t *testing.T) {
	p, logs := newTestProcessorResolutionAwareWithLog(t)

	src := filepath.Join(p.cfg.DropFolder, "Deadwood.S01E01.2160p.HEVC.x265.mkv")
	writeFile(t, src, "dummy")
	existing := filepath.Join(p.cfg.ShowsDir, "Deadwood", "Season 01", "Deadwood - S01E01 - 1080p.mkv")
	writeFile(t, existing, "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = true, want false")
	}
	if got := filepath.Base(pl.DupVerdict.Path); got != "Deadwood - S01E01 - 1080p.mkv" {
		t.Fatalf("DupVerdict.Path base = %q, want %q", got, "Deadwood - S01E01 - 1080p.mkv")
	}
	if strings.Contains(logs.String(), "alongside existing") {
		t.Fatalf("Plan must not emit the 'alongside existing' INFO (it's Apply's); log:\n%s", logs.String())
	}
}

func TestPlan_ResolutionAware_Show_SameResolution_NoWarn(t *testing.T) {
	p, logs := newTestProcessorResolutionAwareWithLog(t)

	src := filepath.Join(p.cfg.DropFolder, "Deadwood.S01E01.1080p.HEVC.x265.mkv")
	writeFile(t, src, "dummy")
	writeFile(t, filepath.Join(p.cfg.ShowsDir, "Deadwood", "Season 01", "Deadwood - S01E01 - 1080p.mkv"), "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if !pl.DupVerdict.Skip() {
		t.Fatalf("DupVerdict.Skip() = false, want true")
	}
	if s := logs.String(); strings.Contains(s, "library already has") {
		t.Fatalf("did not expect a resolution-mismatch WARNING for a same-resolution skip; log was:\n%s", s)
	}
}

// TestPlan_ResolutionAware_Show_UntaggedIncoming_WarnsOnSkip pins the exact
// review-hold WARNING wording for the show branch -- an untagged incoming
// episode can't be safely named alongside a resolution-tagged existing copy,
// so it's held for review (DuplicateReviewHold), same table as movies.
func TestPlan_ResolutionAware_Show_UntaggedIncoming_WarnsOnSkip(t *testing.T) {
	p, logs := newTestProcessorResolutionAwareWithLog(t)

	src := filepath.Join(p.cfg.DropFolder, "Deadwood.S01E01.HEVC.x265.mkv") // no resolution token
	writeFile(t, src, "dummy")
	existing := filepath.Join(p.cfg.ShowsDir, "Deadwood", "Season 01", "Deadwood - S01E01 - 1080p.mkv")
	writeFile(t, existing, "already here")

	pl, err := planOne(t, p, src)
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if pl.DupVerdict.Kind != DuplicateReviewHold {
		t.Fatalf("DupVerdict.Kind = %v, want DuplicateReviewHold", pl.DupVerdict.Kind)
	}
	if pl.DupVerdict.Path != existing {
		t.Fatalf("DupVerdict.Path = %q, want %q", pl.DupVerdict.Path, existing)
	}
	got := logs.String()
	if !strings.Contains(got, "untagged release: folder already holds a resolution-tagged copy (Deadwood - S01E01 - 1080p.mkv) -- left for human review") {
		t.Fatalf("WARNING wording unexpected; log was:\n%s", got)
	}
}

// The review-hold WARNING is emitted at most once per input over a processor's
// lifetime -- a held file gets re-planned on every daemon rescan and shouldn't
// re-warn each time (mirrors the pack/unparseable firstSkipWarning behavior).
func TestPlan_ResolutionAware_Movie_ReviewHold_WarnsOncePerInput(t *testing.T) {
	p, logs := newTestProcessorResolutionAwareWithLog(t)

	src := filepath.Join(p.cfg.DropFolder, "Interstellar.2014.BluRay.mkv") // no resolution token
	writeFile(t, src, "dummy")
	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Interstellar (2014)", "Interstellar (2014) - 1080p.mkv"), "already here")

	for i := range 3 {
		pl, err := planOne(t, p, src)
		if err != nil {
			t.Fatalf("Plan() #%d error: %v", i, err)
		}
		if pl.DupVerdict.Kind != DuplicateReviewHold {
			t.Fatalf("plan #%d: DupVerdict.Kind = %v, want DuplicateReviewHold", i, pl.DupVerdict.Kind)
		}
	}

	if n := strings.Count(logs.String(), "left for human review"); n != 1 {
		t.Fatalf("review WARNING emitted %d times, want exactly 1; log:\n%s", n, logs.String())
	}
}

// The two sinks record one event differently on purpose: the console line
// carries the labeled, colorized message, history carries none at all. That
// makes the Fields the whole history record, so this asserts both halves --
// the label the console line must have, and the fields history must not be
// missing. Without the label the line breaks the console voice silently
// (colorizePrefix matches on the label, so an unlabeled line just goes plain).
func TestPlan_DuplicateNotice_LabelsConsoleAndLeavesHistoryMessageEmpty(t *testing.T) {
	p, logs, historyPath := newTestProcessorResolutionAwareWithSinks(t)

	src := filepath.Join(p.cfg.DropFolder, "Interstellar.2014.2160p.BluRay.mkv")
	writeFile(t, src, "dummy")
	writeFile(t, filepath.Join(p.cfg.MoviesDir, "Interstellar (2014)", "Interstellar (2014).mkv"), "already here")

	if _, err := planOne(t, p, src); err != nil {
		t.Fatalf("Plan() error: %v", err)
	}

	if got := logs.String(); !strings.Contains(got, "WARNING  possible duplicate: untagged copy") {
		t.Fatalf("console line is missing the WARNING label; log:\n%s", got)
	}

	entry := readHistoryEvent(t, historyPath, logging.EventProcessorMovieDuplicateNotice)
	if entry.Message != "" {
		t.Fatalf("history msg = %q, want empty -- fields are the record", entry.Message)
	}
	for _, key := range []string{"movies_dir", "incoming", "folder", "existing"} {
		if _, ok := entry.Fields[key]; !ok {
			t.Fatalf("history entry missing field %q; fields: %v", key, entry.Fields)
		}
	}
}

// TestPlan_DirectoryBatch_SkipsPromoFile covers a release folder that ships a
// release-group promo clip beside the real movie: only the movie is planned,
// and it still gets folder-first parsing because it is the sole main file.
func TestPlan_DirectoryBatch_SkipsPromoFile(t *testing.T) {
	p := newTestProcessor(t)

	dir := filepath.Join(p.cfg.DropFolder, "Oceans.Eleven.2001.1080p.BluRay.H264.AAC-RARBG")
	writeFile(t, filepath.Join(dir, "Oceans.Eleven.2001.1080p.BluRay.H264.AAC-RARBG.mp4"), "dummy")
	writeFile(t, filepath.Join(dir, "RARBG.com.mp4"), "dummy")

	plans, err := p.Plan(context.Background(), Request{InputPath: dir})
	if err != nil {
		t.Fatalf("Plan() error: %v", err)
	}
	if len(plans) != 1 {
		t.Fatalf("expected 1 plan, got %d", len(plans))
	}
	if want := filepath.Join(p.cfg.MoviesDir, "Oceans Eleven (2001)"); filepath.Dir(plans[0].DestMainPath) != want {
		t.Fatalf("DestMainPath dir = %q, want %q", filepath.Dir(plans[0].DestMainPath), want)
	}
}

func TestIsPromoFile(t *testing.T) {
	for path, want := range map[string]bool{
		"/d/RARBG.com.mp4":                 true,
		"/d/rarbg.COM.mkv":                 true,
		"/d/RARBG.mp4":                     false,
		"/d/Some.Movie.2001.RARBG.com.mp4": false,
	} {
		if got := isPromoFile(path); got != want {
			t.Errorf("isPromoFile(%q) = %v, want %v", path, got, want)
		}
	}
}
