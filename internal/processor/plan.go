package processor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/mtn-man/mintmedia/internal/logging"
	"github.com/mtn-man/mintmedia/internal/metadata"
	"github.com/mtn-man/mintmedia/internal/paths"
	"github.com/mtn-man/mintmedia/internal/transfer"
)

// plan is the internal implementation behind (*processorImpl).Plan().
// It is split out to keep processor.go as wiring-only.
//
// A single input path moves through five phases:
//
//	Discover  -- locate the main media file(s) under the input path
//	Classify  -- decide Movie vs Show for a given file
//	Reconcile -- for a multi-file batch, force disagreeing siblings onto
//	             one show name/year before any of them plan individually
//	Resolve   -- parse title/season/episode and resolve the destination
//	             show/movie folder
//	BuildPlan -- compute destination paths, run duplicate detection, and
//	             map associated (subtitle/etc.) files
//
// Discover and Reconcile are batch-wide and live here in plan(); Classify,
// Resolve, and BuildPlan run per file inside planForMain.
func plan(ctx context.Context, p *processorImpl, req Request) ([]Plan, error) {
	in := strings.TrimSpace(req.InputPath)
	if in == "" {
		return nil, fmt.Errorf("input path is empty")
	}

	abs, err := filepath.Abs(in)
	if err != nil {
		return nil, fmt.Errorf("resolve input path: %w", err)
	}

	st, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("stat input path: %w", err)
	}

	// --- Phase: Discover -- select main media file(s) --------------------
	switch {
	case st.Mode().IsRegular():
		ext := strings.ToLower(filepath.Ext(abs))
		if !isExtInSet(ext, p.mainExtSet) {
			return nil, ErrNotMedia
		}
		// A lone file has no batch to reconcile against and no folder
		// hint to classify with, so it goes straight into
		// Classify/Resolve/BuildPlan via planForMain.
		bc := batchContext{inputPath: abs, categoryHint: req.CategoryHint, movieMode: movieParseFolderFirst}
		pl, err := planForMain(ctx, p, abs, bc, false)
		if err != nil {
			return nil, err
		}
		return []Plan{pl}, nil

	case st.IsDir():
		hint := showHint{}
		if name, year, season, seasonOK, ok := deriveShowHintFromFolder(p.blacklist, filepath.Base(abs)); ok {
			hint = showHint{name: name, year: year, ok: true, season: season, seasonOK: seasonOK}
		}

		mainPaths, hitMaxDepth, err := listMainMediaFromDir(ctx, p, abs)
		if err != nil {
			if errors.Is(err, ErrNoMainMediaFound) && hitMaxDepth {
				msg := fmt.Sprintf("WARNING  max depth %d reached while scanning %s; no main media found", paths.MaxDepth, abs)
				logConsoleWarn(p, logging.EventProcessorInputMaxDepthNoMedia, msg, nil, logging.Fields{
					"input_path": abs,
					"depth":      paths.MaxDepth,
				})
			}
			return nil, err
		}
		multiFile := len(mainPaths) >= 2
		movieMode := movieParseFolderFirst
		if multiFile {
			movieMode = movieParseFileOnly
		}

		// --- Phase: Reconcile -- pre-scan for show-name and show-year
		// disagreement within the batch.
		// Name and year are reconciled independently, since a batch can
		// disagree on either one without disagreeing on the other:
		//
		//   - Name: if a folder hint exists and at least two distinct show
		//     names would result from parsing each file on its own (e.g. one
		//     file's naming convention is self-sufficient while a sibling's
		//     is only resolvable via the hint fallback), every file in the
		//     batch is forced to the hint name so they all land in the same
		//     show folder instead of splitting in two.
		//   - Year: a year carries more information than no year, so if the
		//     batch's years are all empty except one distinct value, every
		//     file is forced to that value. (If no file has a year at all,
		//     there's nothing to reconcile here -- the existing per-file
		//     fallback to the folder hint's year, below in planForMain,
		//     already covers that case uniformly.) If two files disagree on
		//     two different *actual* years, that's a genuine ambiguity --
		//     each file's own parse is left alone rather than guessing.
		//
		// A batch that already agrees with itself on both is left alone,
		// since a name/year individual files already parsed cleanly is often
		// better than one rebuilt from a release-tag-heavy folder name.
		forceHintName := false
		reconciledYear := ""
		if hint.ok && hint.name != "" && multiFile {
			names := make(map[string]struct{}, len(mainPaths))
			years := make(map[string]struct{}, len(mainPaths))
			for _, main := range mainPaths {
				si, err := resolveShowIdentity(p, filepath.Base(abs), main, hint, true)
				if err != nil {
					continue
				}
				names[si.name] = struct{}{}
				years[si.year] = struct{}{}
			}
			if len(names) > 1 {
				forceHintName = true
			}
			if len(years) > 1 {
				// years has more than one distinct key, and a map can hold
				// at most one "" key, so at least one non-empty year is
				// guaranteed to exist here.
				nonEmpty := make([]string, 0, len(years))
				for y := range years {
					if y != "" {
						nonEmpty = append(nonEmpty, y)
					}
				}
				if len(nonEmpty) == 1 {
					reconciledYear = nonEmpty[0]
				}
			}
		}

		// --- Phases: Classify / Resolve / BuildPlan (per file, in planForMain) ---
		bc := batchContext{
			inputPath:      abs,
			categoryHint:   req.CategoryHint,
			hint:           hint,
			movieMode:      movieMode,
			forceHintName:  forceHintName,
			reconciledYear: reconciledYear,
		}
		plans := make([]Plan, 0, len(mainPaths))
		issues := make([]PlanIssue, 0)
		for _, main := range mainPaths {
			pl, err := planForMain(ctx, p, main, bc, true)
			if err != nil {
				if isSkippablePlanError(err) {
					issues = append(issues, PlanIssue{Path: main, Err: err})
					continue
				}
				var destErr *DestinationUnavailableError
				if errors.As(err, &destErr) && len(plans) > 0 {
					// The destination is unavailable to every remaining
					// sibling too, so there's no point continuing to plan
					// them -- but the plans already computed for earlier
					// siblings are still good and shouldn't be thrown away;
					// the caller can apply them now instead of redoing this
					// work once the destination recovers.
					return plans, err
				}
				return nil, err
			}
			plans = append(plans, pl)
		}
		if len(plans) > 0 && len(issues) == 0 {
			plans[len(plans)-1].DeleteEmptyInputDir = true
		}
		if len(issues) > 0 {
			return plans, &PartialPlanError{Issues: issues}
		}
		return plans, nil

	default:
		return nil, ErrNotMedia
	}
}

// --- main media selection ---------------------------------------------------

// promoFileStems are lowercased filename stems of release-group promo clips
// that ship alongside the real media and must never be sorted as a title.
var promoFileStems = map[string]struct{}{
	"rarbg.com": {},
}

func isPromoFile(path string) bool {
	base := filepath.Base(path)
	stem := strings.ToLower(strings.TrimSuffix(base, filepath.Ext(base)))
	_, ok := promoFileStems[stem]
	return ok
}

func listMainMediaFromDir(ctx context.Context, p *processorImpl, dir string) ([]string, bool, error) {
	var mainPaths []string
	hitMaxDepth := false

	err := filepath.WalkDir(dir, func(path string, de os.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			if path == dir {
				return fmt.Errorf("readdir: %w", walkErr)
			}
			return nil
		}

		if de.IsDir() {
			if !paths.WithinMaxDepth(dir, path, paths.MaxDepth) {
				hitMaxDepth = true
				return filepath.SkipDir
			}
			return nil
		}

		if !paths.WithinMaxDepth(dir, filepath.Dir(path), paths.MaxDepth) {
			hitMaxDepth = true
			return nil
		}

		isRegular := de.Type().IsRegular()
		if !isRegular {
			if info, err := de.Info(); err == nil {
				isRegular = info.Mode().IsRegular()
			}
		}
		if !isRegular {
			return nil
		}

		e := strings.ToLower(filepath.Ext(path))
		if !isExtInSet(e, p.mainExtSet) || isPromoFile(path) || metadata.IsTempFile(de.Name()) {
			return nil
		}
		mainPaths = append(mainPaths, path)
		return nil
	})
	if err != nil {
		return nil, hitMaxDepth, err
	}

	if len(mainPaths) == 0 {
		return nil, hitMaxDepth, &NoMainMediaFoundError{
			Path:     dir,
			MaxDepth: paths.MaxDepth,
			DepthHit: hitMaxDepth,
		}
	}

	sort.Strings(mainPaths)
	return mainPaths, hitMaxDepth, nil
}

// --- categorization ---------------------------------------------------------

func normalizeCategory(c Category) Category {
	switch c {
	case CategoryMovie, CategoryShow:
		return c
	default:
		return ""
	}
}

type showHint struct {
	name string
	year string
	ok   bool

	// season/seasonOK are set only when the folder name pins down a single,
	// specific season (e.g. "Season 2 [dummy]"), as opposed to a season-range
	// folder (e.g. "Season 1-5") covering multiple seasons at once. Used to
	// anchor ambiguous bare-digit episode parsing -- see parseBareSeasonEpisode.
	season   int
	seasonOK bool
}

// batchContext carries batch-wide state, computed once in plan() and
// threaded unchanged through every planForMain call for that batch's files.
// It is deliberately separate from dirMode (planForMain's other non-per-file
// parameter): dirMode is a mode switch, not reconciliation data, and its
// pairing with an empty hint in the single-file case is load-bearing (see
// resolveShowIdentity's doc comment) -- folding it in here would obscure that.
type batchContext struct {
	inputPath      string
	categoryHint   Category
	hint           showHint
	movieMode      movieParseMode
	forceHintName  bool
	reconciledYear string
}

func isSkippablePlanError(err error) bool {
	if err == nil {
		return false
	}
	var pse *ParseShowError
	var pme *ParseMovieError
	if errors.As(err, &pse) || errors.As(err, &pme) {
		return true
	}
	if errors.Is(err, ErrAmbiguousShow) {
		return true
	}
	return false
}

func canonicalShowNameFromFolder(showFolder string, fallback string) string {
	showFolder = strings.TrimSpace(showFolder)
	if showFolder == "" {
		return fallback
	}

	if base, _, ok := parseShowFolderYear(showFolder); ok {
		base = strings.TrimSpace(base)
		if base != "" {
			return base
		}
	}

	return showFolder
}

// --- associated files planning ---------------------------------------------

func planAssociatedMoves(ctx context.Context, p *processorImpl, pl Plan) ([]Move, error) {
	srcDir := filepath.Dir(pl.MainSourcePath)
	mainStem := strings.TrimSuffix(pl.MainBaseName, pl.MainExt)
	mainStemLower := strings.ToLower(mainStem)

	ents, err := os.ReadDir(srcDir)
	if err != nil {
		return nil, fmt.Errorf("readdir associated: %w", err)
	}

	var moves []Move

	for _, ent := range ents {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !ent.Type().IsRegular() {
			continue
		}

		src := filepath.Join(srcDir, ent.Name())
		ext := strings.ToLower(filepath.Ext(ent.Name()))
		if ext == "" || !isExtInSet(ext, p.assocExtSet) {
			continue
		}

		stem := strings.TrimSuffix(ent.Name(), ext)
		lang := ""
		// Preserve language tag if name ends with ".en.srt" style.
		if m := reLangTag.FindStringSubmatch(stem); len(m) == 2 {
			lang = "." + strings.ToLower(m[1])
			stem = strings.TrimSuffix(stem, "."+m[1])
		}

		if strings.ToLower(stem) != mainStemLower {
			continue
		}

		dstName := pl.DestRadix + lang + ext
		dst := filepath.Join(pl.DestDir, dstName)

		moves = append(moves, Move{
			Source: src,
			Dest:   dst,
			Kind:   "associated",
		})
	}

	return moves, nil
}

// --- plan construction ------------------------------------------------------

// showIdentity is resolveShowIdentity's result. A struct instead of positional
// returns because several fields share a type (name/year are both string;
// season/episode/episodeEnd are all int) -- field access by name at the call
// site means a future reordering here can't silently mis-bind at a caller.
type showIdentity struct {
	name, year   string
	season       int
	episode      int
	episodeEnd   int
	episodePart  string
	episodeDate  string
	inputHadYear bool
}

// resolveShowIdentity parses the show name/year/season/episode for a single
// main media file, given the top-level folder it came from, its full path,
// and an optional showHint derived from that top-level folder. This is the
// one place that combines direct parsing with the hint fallback chain (plain
// SxxEyy, then the ambiguous bare-digit form), so both the batch-wide
// pre-scan in plan() and the real per-file plan in planForMain go through
// identical logic and can never disagree about what a given file parses to
// in isolation.
//
// The passed-in hint only ever reflects the top-level input folder (e.g. a
// season-range container like "Show S01-S04"), which has no specific season
// number to anchor the bare-digit fallback to. When a file sits nested under
// its own single-season subfolder (e.g. "Show S01-S04/Season 2/Show 201
// Title.avi"), that subfolder's name is also checked for a singular-season
// hint and merged in -- preferring the top-level hint's name (for batch-wide
// consistency) but filling in the season number from the immediate parent
// when the top-level hint doesn't have one of its own.
//
// dirMode must be false when the input being planned is a single file (see
// plan()'s regular-file branch, which always passes an empty hint precisely
// to signal "judge this file on its own name, ignore surrounding folders").
// Without this gate, a single file processed directly (not as part of a
// directory) would still pick up a name from its literal parent directory --
// reintroducing the folder context that single-file mode deliberately opts
// out of.
func resolveShowIdentity(p *processorImpl, folderBaseName, mainPath string, hint showHint, dirMode bool) (showIdentity, error) {
	mainBaseName := filepath.Base(mainPath)

	effHint := hint
	if dirMode {
		if lname, lyear, lseason, lseasonOK, lok := deriveShowHintFromFolder(p.blacklist, filepath.Base(filepath.Dir(mainPath))); lok {
			if !effHint.ok {
				effHint = showHint{name: lname, year: lyear, ok: true, season: lseason, seasonOK: lseasonOK}
			} else if !effHint.seasonOK && lseasonOK {
				effHint.season = lseason
				effHint.seasonOK = true
			}
		}
	}

	var si showIdentity
	var err error
	si.name, si.year, si.season, si.episode, si.episodeEnd, si.episodePart, err = parseShowFromName(p.blacklist, folderBaseName, mainBaseName)
	si.inputHadYear = err == nil && si.year != ""
	if err != nil {
		// A date-based episode identifier (no SxxEyy token at all -- see
		// parseDatedShowFromName) is tried before the hint fallback below:
		// the two are mutually exclusive in practice, since the hint
		// fallback only ever succeeds when a real numeric season/episode
		// token is still present somewhere in the filename.
		if sn, sy, dt, dok := parseDatedShowFromName(p.blacklist, folderBaseName, mainBaseName); dok {
			si.name, si.year, si.episodeDate = sn, sy, dt
			si.season, si.episode, si.episodeEnd, si.episodePart = 0, 0, 0, ""
			si.inputHadYear = sy != ""
			err = nil
		} else if effHint.ok && effHint.name != "" {
			if s, e, ee, ep, _, ok := parseSeasonEpisode(mainBaseName); ok {
				si.name = effHint.name
				si.year = effHint.year
				si.season = s
				si.episode = e
				si.episodeEnd = ee
				si.episodePart = ep
				err = nil
			} else if s, e, ok := parseBareSeasonEpisode(effHint, mainBaseName); ok {
				si.name = effHint.name
				si.year = effHint.year
				si.season = s
				si.episode = e
				si.episodeEnd = 0
				si.episodePart = ""
				err = nil
			}
		}
	}
	return si, err
}

// detectResolutionFromAncestors finds the release resolution for mainPath,
// preferring the most specific name that carries one: the file's own basename
// first, then each ancestor directory from the file's immediate parent
// outward, ending at inputPath itself.
//
// Nearest-ancestor-wins keeps the precedence consistent all the way up -- a
// per-file "[1080p]" tag overrides the folder's blanket "[720p]" claim the
// same way a "Season 1 [720p]" subfolder overrides an enclosing
// "Complete [1080p]". A more narrowly scoped tag is always the better
// evidence for the file actually in hand.
//
// The walk is bounded to inputPath: paths.RelComponents reports ok=false for
// anything outside it, which is also what keeps the lone-file input path
// (where inputPath is the media file, not a directory) from reading a parent
// directory the caller never named -- there, Dir(mainPath) sits above
// inputPath, so no directory is consulted at all. The number of components
// needs no separate cap, since listMainMediaFromDir already refuses to
// descend past paths.MaxDepth.
//
// Pure: inspects names only, never touches the filesystem, so it stays
// inside Plan's deterministic half.
func detectResolutionFromAncestors(mainPath, inputPath string) string {
	if res := detectResolution(filepath.Base(mainPath)); res != "" {
		return res
	}

	parts, ok := paths.RelComponents(inputPath, filepath.Dir(mainPath))
	if !ok {
		return ""
	}
	// parts runs root-to-leaf, so iterate backward for nearest-first. Each
	// component is already the directory's own base name, which is all
	// detectResolution needs.
	for _, part := range slices.Backward(parts) {
		if res := detectResolution(part); res != "" {
			return res
		}
	}

	return detectResolution(filepath.Base(inputPath))
}

func planForMain(
	ctx context.Context,
	p *processorImpl,
	mainPath string,
	bc batchContext,
	dirMode bool,
) (Plan, error) {
	pl := Plan{
		InputPath:    bc.inputPath,
		CategoryHint: bc.categoryHint,
	}

	pl.MainSourcePath = mainPath
	pl.MainExt = strings.ToLower(filepath.Ext(mainPath))
	pl.MainBaseName = filepath.Base(mainPath)

	// Detect the release resolution from the raw filename, falling back to the
	// nearest enclosing folder name that carries one, before any release-tag
	// cleanup strips the token. This is recorded unconditionally; it is only
	// appended to DestRadix below when p.cfg.ResolutionAware is set.
	pl.Resolution = detectResolutionFromAncestors(mainPath, pl.InputPath)

	// --- Phase: Classify -- determine category (Movies vs Shows) ---------
	cat := normalizeCategory(bc.categoryHint)
	if cat == "" {
		if bc.hint.ok {
			cat = CategoryShow
		} else {
			cat = determineCategoryFromNames(filepath.Base(pl.InputPath), pl.MainBaseName)
		}
	}
	pl.Category = cat

	switch pl.Category {
	case CategoryShow:
		// --- Phase: Resolve (show) -- parse identity, resolve show folder ---
		si, err := resolveShowIdentity(p, filepath.Base(pl.InputPath), pl.MainSourcePath, bc.hint, dirMode)
		if err != nil {
			return Plan{}, err
		}
		showName := si.name
		showYear := si.year
		season := si.season
		episode := si.episode
		episodeEnd := si.episodeEnd
		episodePart := si.episodePart
		episodeDate := si.episodeDate
		inputHadYear := si.inputHadYear
		// forceHintName is set by the caller only when a pre-scan of the
		// whole batch (see plan()) found sibling files that would otherwise
		// resolve to *different* show names -- e.g. one episode's filename
		// is self-sufficient (an unambiguous "1x01" token) while another
		// only resolves via the folder hint (an ambiguous bare "201"). In
		// that case the folder-level hint always wins, so the whole batch
		// converges on one show folder. When the batch already agrees with
		// itself, this stays false and each file keeps its own best parse
		// (which is often cleaner than a release-tag-heavy folder name).
		if bc.forceHintName && bc.hint.ok && bc.hint.name != "" {
			showName = bc.hint.name
		}
		// reconciledYear is set independently of forceHintName -- a batch
		// can disagree on the year without disagreeing on the name (e.g.
		// every file agrees on "Show" but only one file's own filename
		// happened to carry a year). Since a year is more information than
		// no year, every file adopts it. The pre-scan (see plan()) only sets
		// this when the batch's non-empty years all agree on a single value,
		// so a genuine conflict between two different actual years is left
		// alone rather than guessed at.
		if bc.reconciledYear != "" && showYear != bc.reconciledYear {
			showYear = bc.reconciledYear
			inputHadYear = true
		}
		if showYear == "" && bc.hint.ok && bc.hint.year != "" {
			showYear = bc.hint.year
		}
		showFolder, resolvedYear, err := resolveShowFolder(p, p.cfg.ShowsDir, showName, showYear)
		if err != nil {
			return Plan{}, err
		}

		// --- Phase: BuildPlan (show) -- compute destination paths --------
		pl.ShowName = showName
		pl.ShowYear = resolvedYear
		pl.Season = season
		pl.Episode = episode
		pl.EpisodeEnd = episodeEnd
		pl.EpisodePart = episodePart
		pl.EpisodeDate = episodeDate

		canonicalShowName := canonicalShowNameFromFolder(showFolder, showName)
		displayShowName := canonicalShowName
		if inputHadYear && resolvedYear != "" {
			displayShowName = fmt.Sprintf("%s (%s)", canonicalShowName, resolvedYear)
		}

		var seasonFolder string
		if pl.IsDatedEpisode() {
			// Sonarr/Plex/Jellyfin convention for a daily/talk-show episode
			// identified by air date rather than SxxEyy: the season folder
			// is the air date's own calendar year, four digits -- not the
			// usual two-digit "Season %02d", since there's no numeric season
			// to pad. EpisodeDate is always canonical "YYYY-MM-DD"
			// (parseAirDate's only output shape), so slicing the first 4
			// bytes is safe without re-parsing.
			seasonFolder = fmt.Sprintf("Season %s", pl.EpisodeDate[:4])
			pl.DestRadix = fmt.Sprintf("%s - %s", displayShowName, pl.EpisodeDate)
		} else {
			seasonFolder = fmt.Sprintf("Season %02d", season)
			pl.DestRadix = fmt.Sprintf("%s - S%02d%s", displayShowName, season, formatEpisodeTag(episode, episodeEnd, episodePart))
		}
		pl.MetadataTitle = pl.DestRadix
		if p.cfg.PreserveEpisodeTitles {
			// For a dated plan, season/episode are always 0 and the source
			// filename carries no SxxEyy token, so extractShowEpisodeTitle's
			// internal parseSeasonEpisode(stem) call never matches -- this is
			// a silent no-op rather than a wrong title, not a bug. Episode-
			// title extraction just doesn't apply to dated episodes yet.
			stem := strings.TrimSuffix(pl.MainBaseName, pl.MainExt)
			if title, ok := extractShowEpisodeTitle(p.blacklist, p.cfg.ResolutionAware, pl.Resolution, stem, season, episode, episodeEnd, episodePart); ok {
				pl.EpisodeTitle = title
				pl.DestRadix += resolutionSuffixSep + title
			}
		}
		if p.cfg.ResolutionAware && pl.Resolution != "" {
			pl.DestRadix += resolutionSuffixSep + pl.Resolution
		}

		pl.DestDir = filepath.Join(p.cfg.ShowsDir, showFolder, seasonFolder)
		pl.DestMainPath = filepath.Join(pl.DestDir, pl.DestRadix+pl.MainExt)

		if err := checkShowDuplicate(p, &pl); err != nil {
			return Plan{}, err
		}

	case CategoryMovie:
		// --- Phase: Resolve (movie) -- parse title/year -------------------
		var (
			title string
			year  string
			err   error
		)
		if bc.movieMode == movieParseFolderFirst {
			title, year, err = parseMovieFromName(p.blacklist, p.mainExtSet, filepath.Base(pl.InputPath), pl.MainBaseName)
		} else {
			title, year, err = parseMovieFromNameWithMode(
				p.blacklist,
				p.mainExtSet,
				filepath.Base(pl.InputPath),
				pl.MainBaseName,
				bc.movieMode,
			)
		}
		if err != nil {
			return Plan{}, err
		}
		if year != "" {
			pl.MovieTitle = fmt.Sprintf("%s (%s)", title, year)
		} else {
			pl.MovieTitle = title
		}

		// --- Phase: BuildPlan (movie) -- compute destination paths, then
		// duplicate detection. With resolution_aware off this is the exact-path
		// check plus a fuzzy title/year folder fallback; with it on, movies run
		// planMovieResolutionAware instead (resolution is part of identity).
		pl.DestRadix = pl.MovieTitle
		pl.MetadataTitle = pl.MovieTitle
		if p.cfg.ResolutionAware && pl.Resolution != "" {
			pl.DestRadix += resolutionSuffixSep + pl.Resolution
		}
		// The movie folder name stays resolution-free (pl.MovieTitle); only the
		// file inside it carries the suffix.
		pl.DestDir = filepath.Join(p.cfg.MoviesDir, pl.MovieTitle)
		pl.DestMainPath = filepath.Join(pl.DestDir, pl.DestRadix+pl.MainExt)

		if p.cfg.ResolutionAware {
			if err := planMovieResolutionAware(p, &pl, title, year); err != nil {
				return Plan{}, err
			}
		} else {
			if err := checkExactDuplicate(&pl); err != nil {
				return Plan{}, err
			}
			if !pl.DupVerdict.Skip() {
				tier1, tier2, err := findFuzzyMovieMatches(p.cfg.MoviesDir, title, year)
				if err != nil {
					return Plan{}, err
				}
				if len(tier1) > 0 {
					matchFolder := tier1[0].folder
					matchPath := filepath.Join(p.cfg.MoviesDir, matchFolder)
					pl.DupVerdict = DuplicateVerdict{Kind: DuplicateExact, Path: matchPath}
					// A confident fuzzy match means the destination fields computed
					// above (from the freshly parsed title) describe a folder that
					// will never actually be created -- Apply always skips a
					// Duplicate plan. Since they'll never back a real move, prefer
					// the existing folder's actual on-disk spelling here instead,
					// mirroring how resolveShowFolder already returns an existing
					// folder's real name rather than a freshly parsed guess.
					pl.DestDir = matchPath
					pl.DestRadix = matchFolder
					pl.DestMainPath = filepath.Join(pl.DestDir, pl.DestRadix+pl.MainExt)
				} else {
					warnPossibleDuplicateMovieFolder(p, p.cfg.MoviesDir, pl.MovieTitle, tier2)
				}
			}
		}

	default:
		return Plan{}, ErrUncategorized
	}

	// --- Phase: BuildPlan (shared) -- associated file mapping -------------
	assoc, err := planAssociatedMoves(ctx, p, pl)
	if err != nil {
		return Plan{}, err
	}
	pl.Associated = assoc

	return pl, nil
}

// planMovieResolutionAware runs resolution_aware duplicate detection for a
// movie plan (pl.DestDir / pl.DestRadix / pl.MetadataTitle already computed).
// It scans the exact-spelling destination folder and applies the decision
// table (decideMovieResolutionDuplicate); only when that folder does not exist
// does it fall back to the fuzzy title/year folder match.
//
// The fuzzy fallback is deliberately gated on the exact folder being absent:
// findFuzzyMovieMatches scans all of MoviesDir and would otherwise always
// self-match the destination folder derived from the same parsed title, which
// under these rules would wrongly flag every different-resolution add as a
// duplicate.
func planMovieResolutionAware(p *processorImpl, pl *Plan, title, year string) error {
	sc, err := scanMovieFolderForResolution(pl.DestDir, pl, p.mainExtSet)
	if err != nil {
		return err
	}
	if sc.dirExists {
		applyResolutionDupVerdict(p, pl, sc)
		return nil
	}

	tier1, tier2, err := findFuzzyMovieMatches(p.cfg.MoviesDir, title, year)
	if err != nil {
		return err
	}
	if len(tier1) > 0 {
		// Adopt the existing folder's real on-disk spelling, but keep the
		// resolution-qualified radix so Apply moves e.g.
		// "Amélie (2001) - 2160p.mkv" into it, not a bare folder-named file.
		mf := tier1[0].folder
		pl.DestDir = filepath.Join(p.cfg.MoviesDir, mf)
		pl.MetadataTitle = mf
		pl.DestRadix = mf
		if pl.Resolution != "" {
			pl.DestRadix += resolutionSuffixSep + pl.Resolution
		}
		pl.DestMainPath = filepath.Join(pl.DestDir, pl.DestRadix+pl.MainExt)

		sc2, err := scanMovieFolderForResolution(pl.DestDir, pl, p.mainExtSet)
		if err != nil {
			return err
		}
		applyResolutionDupVerdict(p, pl, sc2)
		return nil
	}
	warnPossibleDuplicateMovieFolder(p, p.cfg.MoviesDir, pl.MovieTitle, tier2)
	return nil
}

// resolutionDupNoticeEvent returns the logging event and dir field/value to
// use for a resolution_aware duplicate notice (WARNING or sort-along INFO) --
// the only piece of this machinery that actually differs between movies and
// shows.
func resolutionDupNoticeEvent(p *processorImpl, pl *Plan) (event logging.Event, dirField, dirValue string) {
	if pl.Category == CategoryShow {
		return logging.EventProcessorShowDuplicateNotice, "shows_dir", p.cfg.ShowsDir
	}
	return logging.EventProcessorMovieDuplicateNotice, "movies_dir", p.cfg.MoviesDir
}

// applyResolutionDupVerdict maps a folder scan onto pl.DupVerdict (Apply
// skips the move when its Kind is Exact or ReviewHold), and emits a
// non-blocking WARNING when the verdict carries one. DuplicateNone /
// DuplicateSortAlong (without a variant to report) leave pl.DupVerdict at its
// zero value -- the incoming file sorts in at pl.DestMainPath. Shared by
// movies and shows; the only category-specific bit is which dir field/event
// the WARNING logs under.
func applyResolutionDupVerdict(p *processorImpl, pl *Plan, sc resScan) {
	v, matchPath, warn := decideResolutionDuplicate(sc, pl.Resolution != "")
	switch v {
	case DuplicateExact:
		pl.DupVerdict = DuplicateVerdict{Kind: DuplicateExact, Path: matchPath}
	case DuplicateReviewHold:
		pl.DupVerdict = DuplicateVerdict{Kind: DuplicateReviewHold, Path: matchPath}
	case DuplicateSortAlong, DuplicateNone:
		// Nothing to skip -- the file sorts in at pl.DestMainPath, into the
		// exact folder or (fuzzy phase) the adopted differently spelled
		// folder, even when that folder holds no recognizable copy yet: a
		// confident name+year folder match is enough to place it there.
		if v == DuplicateSortAlong && sc.variantPath != "" {
			// Not a duplicate, but the folder already holds another resolution
			// of this movie. Record it so --plan can show the folder isn't
			// empty and Apply logs the INFO line once the move lands.
			// decideResolutionDuplicate checks the untagged sibling before the
			// variant, so this only fires when no untagged sibling is also
			// present -- that case is a review hold instead, handled above.
			pl.DupVerdict = DuplicateVerdict{Kind: DuplicateSortAlong, Path: sc.variantPath}
		}
	}
	if warn == "" {
		return
	}
	// A review hold stays in the drop folder and gets re-planned on every
	// rescan; warn about it once per processor lifetime, like the pack /
	// unparseable-file skips do (see firstSkipWarning). Every warn-carrying
	// verdict from decideResolutionDuplicate is a review hold now -- a
	// tagged/untagged resolution mismatch, in either direction, holds rather
	// than sorting in -- so this gate covers every case that reaches here.
	if v == DuplicateReviewHold && !p.firstSkipWarning(pl.InputPath) {
		return
	}
	// warn names the existing library file the incoming one collided with;
	// matchPath always carries it for a review hold. Carry it as a field so
	// the history record stands on its own without the message text.
	existing := matchPath
	// Stem, not basename: "existing" pairs with "incoming" (pl.DestRadix), and
	// both sides of that pair are in sorted-name form.
	existingStem := pathStem(existing)
	event, dirField, dirValue := resolutionDupNoticeEvent(p, pl)
	logWarn(p, event, "WARNING  "+warn, nil, logging.Fields{
		dirField:          dirValue,
		"incoming":        pl.DestRadix,
		"folder":          pl.DestDir,
		"existing":        existingStem,
		"held_for_review": v == DuplicateReviewHold,
	})
}

// checkShowDuplicate runs the show-branch duplicate check for pl's
// destination: one scan of the season folder for files matching this
// episode's identity (show + SxxEyy, regardless of any episode title text --
// see showIdentityMatch), then:
//
//   - resolution_aware off: identity alone decides it. Any matching file is a
//     duplicate, full stop -- resolution isn't part of a show's identity when
//     the toggle is off, so a match at any resolution (or none) skips.
//   - resolution_aware on: the same shared decision table movies use
//     (decideResolutionDuplicate) -- same identity + same resolution
//     (including both untagged) is a duplicate; different resolution sorts in
//     alongside; a tagged/untagged mismatch, in either direction, holds for
//     review with a WARNING, exactly as it does for movies.
func checkShowDuplicate(p *processorImpl, pl *Plan) error {
	sc, err := scanShowFolderForResolution(pl.DestDir, pl, p.mainExtSet)
	if err != nil {
		return err
	}
	if !p.cfg.ResolutionAware {
		if path := firstNonEmpty(sc.exactMatchPath, sc.untaggedSiblingPath, sc.variantPath); path != "" {
			pl.DupVerdict = DuplicateVerdict{Kind: DuplicateExact, Path: path}
		}
		return nil
	}
	applyResolutionDupVerdict(p, pl, sc)
	return nil
}

// firstNonEmpty returns the first non-empty string among paths, or "".
func firstNonEmpty(paths ...string) string {
	for _, p := range paths {
		if p != "" {
			return p
		}
	}
	return ""
}

// showIdentityMatch reports whether strippedStem -- an existing library
// file's stem with any trailing resolution qualifier already removed --
// identifies the same episode as pl.MetadataTitle: equal to it, or that plus
// a trailing " - <title>" segment. A flat equality check isn't enough once a
// library file can itself carry an episode title (PreserveEpisodeTitles) --
// which specific title text it carries is irrelevant to whether it's the
// same episode, so any trailing text introduced by the same " - " separator
// counts, not just an exact string match.
func showIdentityMatch(strippedStem string, pl *Plan) bool {
	if strings.EqualFold(strippedStem, pl.MetadataTitle) {
		return true
	}
	prefix := pl.MetadataTitle + resolutionSuffixSep
	return len(strippedStem) > len(prefix) && strings.EqualFold(strippedStem[:len(prefix)], prefix)
}

// scanShowFolderForResolution reads dir (the season folder, which holds many
// episodes -- unlike a movie folder, which is one identity) once and
// classifies the main-media files that identify as the same episode as pl
// (showIdentityMatch), into the same exact/untagged/variant shape
// scanMovieFolderForResolution uses for movies. Classification compares
// detected resolutions directly (not raw stem equality) so that an episode
// title-text difference between the incoming file and an existing library
// file -- irrelevant to identity -- never gets misread as a resolution
// difference. A missing dir is not an error -- resScan{dirExists:false} is
// returned.
func scanShowFolderForResolution(dir string, pl *Plan, mainExtSet map[string]struct{}) (resScan, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return resScan{}, nil
		}
		if transfer.IsDestinationUnavailable(err) {
			return resScan{}, &DestinationUnavailableError{Category: pl.Category, Err: err}
		}
		return resScan{}, fmt.Errorf("readdir destination: %w", err)
	}

	sc := resScan{dirExists: true}
	for _, ent := range ents {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		ext := filepath.Ext(name)
		if !isExtInSet(ext, mainExtSet) {
			continue
		}
		rawStem := strings.TrimSuffix(name, ext)
		stripped := stripTrailingResolution(rawStem)
		if !showIdentityMatch(stripped, pl) {
			continue
		}
		full := filepath.Join(dir, name)
		libRes := detectResolution(name)
		switch {
		case strings.EqualFold(libRes, pl.Resolution):
			// Same identity, same resolution status (including both
			// untagged) -- an exact duplicate regardless of any
			// episode-title-text difference.
			if sc.exactMatchPath == "" {
				sc.exactMatchPath = full
			}
		case libRes == "":
			if sc.untaggedSiblingPath == "" {
				sc.untaggedSiblingPath = full
			}
		default:
			if sc.variantPath == "" {
				sc.variantPath = full
			}
		}
	}
	return sc, nil
}

// checkExactDuplicate stats pl.DestMainPath and sets pl.DupVerdict on a
// literal collision. Returns a plan error for anything but "not exist".
func checkExactDuplicate(pl *Plan) error {
	if _, err := os.Stat(pl.DestMainPath); err == nil {
		pl.DupVerdict = DuplicateVerdict{Kind: DuplicateExact}
		return nil
	} else if !os.IsNotExist(err) {
		if transfer.IsDestinationUnavailable(err) {
			return &DestinationUnavailableError{Category: pl.Category, Err: err}
		}
		return fmt.Errorf("stat destination: %w", err)
	}
	return nil
}

// CountMainMedia counts main media files under path using the same
// extension-filtered selection as Plan (single file check, or a directory
// walk via listMainMediaFromDir), without running any naming/hint-resolution
// logic. This makes it much cheaper than Plan for a path whose contents Plan
// would otherwise have to categorize and destination-check, at the cost of
// being an estimate: a file that passes the extension filter here may still
// turn out unparseable or ambiguous once Plan actually processes it, so this
// count can be slightly higher than the real, fully-planned result.
func (p *processorImpl) CountMainMedia(ctx context.Context, path string) (int, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return 0, err
	}

	st, err := os.Stat(abs)
	if err != nil {
		return 0, err
	}

	if st.Mode().IsRegular() {
		ext := strings.ToLower(filepath.Ext(abs))
		if !isExtInSet(ext, p.mainExtSet) {
			return 0, ErrNotMedia
		}
		return 1, nil
	}

	mainPaths, _, err := listMainMediaFromDir(ctx, p, abs)
	if err != nil {
		return 0, err
	}
	return len(mainPaths), nil
}

// SumMainMediaCounts sums the cheap, extension-only media count (see
// (*processorImpl).CountMainMedia) across paths, for a fast upfront estimate
// without running Plan's naming/hint-resolution logic.
func SumMainMediaCounts(ctx context.Context, proc Processor, paths []string) (count int, interrupted bool) {
	for _, p := range paths {
		if ctx.Err() != nil {
			return count, true
		}
		n, err := proc.CountMainMedia(ctx, p)
		if err != nil {
			continue
		}
		count += n
	}
	return count, false
}
