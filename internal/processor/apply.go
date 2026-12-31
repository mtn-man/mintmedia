// internal/processor/apply.go
package processor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mtn-man/mintmedia/internal/logging"
	"github.com/mtn-man/mintmedia/internal/metadata"
	"github.com/mtn-man/mintmedia/internal/paths"
	"github.com/mtn-man/mintmedia/internal/transfer"
)

// apply executes precomputed plan(s).
// Policy (v1):
//   - Move main media first; it must succeed.
//   - Move associated files best-effort (failures do not block main success).
//   - If the original input was a directory, move it to Trash after successful main move,
//     with strong safety checks (treat leftover non-media junk as disposable).
func apply(ctx context.Context, p *processorImpl, plans []Plan) ([]Result, error) {
	return applyWithEmitter(ctx, p, plans, nil)
}

func applyWithEmitter(ctx context.Context, p *processorImpl, plans []Plan, emit func(Result)) ([]Result, error) {
	if len(plans) == 0 {
		return nil, nil
	}

	assocFailedByInput := make(map[string]bool)
	duplicateSkippedByInput := make(map[string]bool)
	unfinishedByInput := make(map[string]bool)
	waitingByInput := make(map[string][]string)

	results := make([]Result, 0, len(plans))
	for _, pl := range plans {
		res, err := applyOne(ctx, p, pl, assocFailedByInput, duplicateSkippedByInput, unfinishedByInput, waitingByInput)
		results = append(results, res)
		if emit != nil {
			emit(res)
		}
		if err != nil {
			return results, err
		}
	}

	return results, nil
}

// tagForMove is a best-effort attempt to rewrite the embedded container title
// tag to match the final sorted name before the move, so the remux runs on
// the file's pre-move (drop folder) location rather than a possibly
// network-mounted destination. WriteTitleToFile remuxes into a fresh temp
// file and never touches pl.MainSourcePath -- so the retitled bytes are what
// the caller should move (the returned mainSource), and the untouched
// original is left for the caller to remove only after that move succeeds.
// If a concurrent job claims pl.DestMainPath while ffmpeg is running, the
// move fails with ErrDestinationExists and the caller skips with
// pl.MainSourcePath still byte-for-byte untouched -- the "a duplicate skip
// never mutates the source" contract holds across processes, not just
// within one.
//
// The stat recheck just below still short-circuits the common case (a
// sibling already claimed the destination between Plan and here) without
// spawning ffmpeg at all; it's an optimization now, not the safety net.
//
// The extension gate deliberately lives here rather than inside the tagger:
// keeping it a plain skip (not a call) avoids logging a spurious "applied"
// history event for formats the tagger never touches, without needing a
// second sentinel-error return path.
//
// changed reports that pl.MainSourcePath no longer matched before once ffmpeg
// finished, whether or not it succeeded: something is still writing it, so
// neither the remux nor the original should be moved.
//
// Returns the path the caller should move (pl.MainSourcePath unchanged, or a
// retitled temp file) and a cleanup func the caller must defer unconditionally
// -- a no-op if tagging never ran, and a no-op once the returned path has been
// consumed by a successful move (Move renames or copies+removes its source on
// success).
func tagForMove(ctx context.Context, p *processorImpl, pl Plan, before paths.FileStamp) (mainSource string, cleanup func(), changed bool) {
	mainSource = pl.MainSourcePath
	cleanup = func() {}

	if p.metaTagger == nil || !metadata.SupportsExtension(pl.MainExt) {
		return mainSource, cleanup, false
	}
	if _, statErr := os.Stat(pl.DestMainPath); statErr == nil {
		return mainSource, cleanup, false
	}

	// The embedded container "title" tag uses the resolution-free radix, so an
	// enabled resolution_aware never pushes a "- 1080p" suffix into metadata.
	// MetadataTitle is empty on plans built before that field existed -- fall
	// back to DestRadix then.
	titleTag := pl.MetadataTitle
	if titleTag == "" {
		titleTag = pl.DestRadix
	}
	// EpisodeTitle is deliberately kept out of MetadataTitle itself (see
	// Plan.MetadataTitle's doc) so it's folded into the embedded tag here,
	// after the identity-comparison value is already settled.
	if pl.EpisodeTitle != "" {
		titleTag += resolutionSuffixSep + pl.EpisodeTitle
	}

	logConsoleInfo(p, logging.EventProcessorMetadataTitleWriteStarted,
		fmt.Sprintf("TAGGING  metadata title for %s (might take a moment)...", filepath.Base(pl.MainSourcePath)),
		logging.Fields{"path": pl.MainSourcePath, "title": titleTag})
	tmp, err := p.metaTagger.WriteTitleToFile(ctx, pl.MainSourcePath, titleTag)
	if !before.Unchanged(pl.MainSourcePath) {
		if err == nil {
			_ = os.Remove(tmp)
		}
		return mainSource, cleanup, true
	}
	if err != nil {
		logConsoleWarn(p, logging.EventProcessorMetadataTitleWriteFailed,
			fmt.Sprintf("WARNING  metadata title tag not updated for %s", filepath.Base(pl.MainSourcePath)),
			err, logging.Fields{"path": pl.MainSourcePath, "title": titleTag})
		logHistoryWarn(p, logging.EventProcessorMetadataTitleWriteFailed, err,
			logging.Fields{"path": pl.MainSourcePath, "title": titleTag})
		return mainSource, cleanup, false
	}

	logHistoryInfo(p, logging.EventProcessorMetadataTitleWriteApplied, logging.Fields{
		"path": pl.MainSourcePath, "title": titleTag,
	})
	return tmp, func() { _ = os.Remove(tmp) }, false
}

func applyOne(ctx context.Context, p *processorImpl, pl Plan, assocFailedByInput, duplicateSkippedByInput, unfinishedByInput map[string]bool, waitingByInput map[string][]string) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{Plan: pl}, err
	}

	if strings.TrimSpace(pl.MainSourcePath) == "" || strings.TrimSpace(pl.DestMainPath) == "" {
		return Result{Plan: pl}, fmt.Errorf("invalid plan: missing main source/dest path")
	}

	if p.xfer == nil {
		return Result{Plan: pl}, fmt.Errorf("processor misconfigured: Transferer is nil")
	}

	if pl.DupVerdict.Skip() {
		return skipDuplicateResult(p, pl, duplicateSkippedByInput), nil
	}

	if waiting := unfinishedFiles(p, pl, waitingByInput); len(waiting) > 0 {
		return unfinishedResult(p, pl, waiting, unfinishedByInput), nil
	}

	// Compared later to catch a writer that resumes. A stat failure is left for
	// the move below to report.
	before, _ := paths.StampFile(pl.MainSourcePath)

	// Ensure destination directory exists
	if err := paths.MkdirShared(pl.DestDir); err != nil {
		if transfer.IsDestinationUnavailable(err) {
			return Result{Plan: pl}, &DestinationUnavailableError{Category: pl.Category, Err: err}
		}
		return Result{Plan: pl}, fmt.Errorf("create destination dir %q: %w", pl.DestDir, err)
	}

	mainSource, cleanupTaggedTmp, changed := tagForMove(ctx, p, pl, before)
	defer cleanupTaggedTmp()
	if changed {
		return unfinishedResult(p, pl, []string{pl.MainSourcePath}, unfinishedByInput), nil
	}

	// Move main media first. When tagging succeeded, mainSource is a tagged
	// temp file: a swallowed transfer.CleanupError (destination finalized,
	// Move couldn't unlink its own source) then warns with the
	// .mmtag-tmp-* path, but the deferred cleanupTaggedTmp() below still
	// clears it -- rare double-fault, not a leak.
	if err := p.xfer.Move(ctx, mainSource, pl.DestMainPath); err != nil {
		if !handlePostMoveError(p, err, "main", mainSource, pl.DestMainPath) {
			if transfer.IsDestinationUnavailable(err) {
				return Result{Plan: pl}, &DestinationUnavailableError{Category: pl.Category, Err: err}
			}
			if transfer.IsDestinationExists(err) {
				// Lost a race against another job/batch item that claimed
				// this destination after Plan's own duplicate check ran (see
				// pl.DupVerdict.Skip() above) but before this move -- treat it the
				// same as a Plan-time-detected duplicate rather than a hard
				// failure. pl.MainSourcePath is untouched either way (only
				// the discarded taggedTmp remux ever saw a write).
				return skipDuplicateResult(p, pl, duplicateSkippedByInput), nil
			}
			if errors.Is(err, transfer.ErrSourceChanged) {
				return unfinishedResult(p, pl, []string{pl.MainSourcePath}, unfinishedByInput), nil
			}
			return Result{Plan: pl}, fmt.Errorf("move main media: %w", err)
		}
	}
	if mainSource != pl.MainSourcePath {
		// Tagging succeeded, so mainSource is a retitled temp file, now in
		// the library; the drop-folder original is redundant. Removing it
		// here mirrors what Move does to its own source on success -- a
		// failure is post-finalize cleanup, the same class as
		// transfer.CleanupError, so it warns and carries on rather than
		// failing an already-applied move.
		// Moving the remux can itself be a long copy, so look again before
		// removing the only other copy of anything written since.
		if !before.Unchanged(pl.MainSourcePath) {
			if pl.InputPath != "" {
				unfinishedByInput[pl.InputPath] = true
			}
			logWarn(p, logging.EventProcessorCleanupSourceFailed,
				fmt.Sprintf("WARNING  main source kept: %s changed while it was being sorted; check %s", pl.MainSourcePath, pl.DestMainPath),
				nil, logging.Fields{"cleanup_kind": "main", "src": pl.MainSourcePath, "dst": pl.DestMainPath})
		} else if err := os.Remove(pl.MainSourcePath); err != nil {
			logWarn(p, logging.EventProcessorCleanupSourceFailed,
				fmt.Sprintf("WARNING  main source not removed: %s -- %v", pl.MainSourcePath, err),
				err, logging.Fields{"cleanup_kind": "main", "src": pl.MainSourcePath, "dst": pl.DestMainPath})
		}
	}
	logHistoryInfo(p, logging.EventProcessorMoveMainApplied, logging.Fields{
		"src":      pl.MainSourcePath,
		"dst":      pl.DestMainPath,
		"category": string(pl.Category),
	})

	if pl.DupVerdict.Kind == DuplicateSortAlong {
		// resolution_aware different-resolution add: the move landed next to an
		// existing copy of this title/episode at another resolution. mintmedia
		// keeps both -- surface it (now, past tense, because the move happened)
		// so the user can prune if they'd rather not. Plan sets DupVerdict;
		// --plan shows it there without reaching this Apply-only line.
		existing := pathStem(pl.DupVerdict.Path)
		event, dirField, dirValue := resolutionDupNoticeEvent(p, &pl)
		logInfo(p, event,
			fmt.Sprintf("INFO     sorted %s alongside existing %s", pl.DestRadix, existing),
			logging.Fields{
				dirField:       dirValue,
				"incoming":     pl.DestRadix,
				"folder":       pl.DestDir,
				"existing":     existing,
				"existing_res": detectResolution(existing),
			})
	}

	// Move associated files best-effort
	assocFailedCount := 0
	for _, mv := range pl.Associated {
		if ctx.Err() != nil {
			return appliedResult(pl), ctx.Err()
		}
		if mv.Source == "" || mv.Dest == "" {
			continue
		}
		if err := paths.MkdirShared(filepath.Dir(mv.Dest)); err != nil {
			if transfer.IsDestinationUnavailable(err) {
				return appliedResult(pl), &DestinationUnavailableError{Category: pl.Category, Err: err}
			}
			return appliedResult(pl), fmt.Errorf("create associated dest dir %q: %w", filepath.Dir(mv.Dest), err)
		}
		if err := p.xfer.Move(ctx, mv.Source, mv.Dest); err != nil {
			if handlePostMoveError(p, err, "associated", mv.Source, mv.Dest) {
				logHistoryInfo(p, logging.EventProcessorMoveAssociatedApplied, logging.Fields{
					"src":      mv.Source,
					"dst":      mv.Dest,
					"category": string(pl.Category),
				})
				continue
			}
			// A destination-unavailable error here signals the same systemic
			// problem a main-media failure would (disk full/permission
			// denied), not a one-off associated-file glitch -- it will recur
			// for every subsequent write to this category, so it escalates
			// out of the best-effort path instead of being logged and skipped.
			if transfer.IsDestinationUnavailable(err) {
				return appliedResult(pl), &DestinationUnavailableError{Category: pl.Category, Err: err}
			}
			assocFailedCount++
			if pl.InputPath != "" && assocFailedByInput != nil {
				assocFailedByInput[pl.InputPath] = true
			}
			logHistoryWarn(p, logging.EventProcessorMoveAssociatedFailed, err, logging.Fields{
				"src":      mv.Source,
				"dst":      mv.Dest,
				"category": string(pl.Category),
			})
			continue
		}
		logHistoryInfo(p, logging.EventProcessorMoveAssociatedApplied, logging.Fields{
			"src":      mv.Source,
			"dst":      mv.Dest,
			"category": string(pl.Category),
		})
	}
	if assocFailedCount > 0 {
		logConsoleWarn(p, logging.EventProcessorMoveAssociatedFailed,
			fmt.Sprintf("WARNING  %d associated file(s) not moved for %s; see history log",
				assocFailedCount, filepath.Base(pl.MainSourcePath)),
			nil,
			logging.Fields{"input_path": pl.InputPath},
		)
	}

	// Cleanup: move source directory to Trash if safe (only for directory inputs)
	if pl.DeleteEmptyInputDir {
		if pl.InputPath != "" && assocFailedByInput[pl.InputPath] {
			logWarn(p, logging.EventProcessorCleanupSkippedAssociatedFailed, fmt.Sprintf("WARNING  source folder cleanup skipped for %s (associated move failed)", pl.InputPath), nil, logging.Fields{
				"input_path": pl.InputPath,
			})
			return appliedResult(pl), nil
		}
		if pl.InputPath != "" && duplicateSkippedByInput[pl.InputPath] {
			// A sibling in this batch was left in place because it was a
			// duplicate (see skipDuplicateResult) -- trashing the input
			// directory now would take that un-moved file down with it.
			logWarn(p, logging.EventProcessorCleanupSkippedDuplicate, fmt.Sprintf("WARNING  source folder cleanup skipped for %s (duplicate file left in place)", pl.InputPath), nil, logging.Fields{
				"input_path": pl.InputPath,
			})
			return appliedResult(pl), nil
		}
		if pl.InputPath != "" && unfinishedByInput[pl.InputPath] {
			logWarn(p, logging.EventProcessorCleanupSkippedIncomplete, fmt.Sprintf("WARNING  source folder cleanup skipped for %s (unfinished file left in place)", pl.InputPath), nil, logging.Fields{
				"input_path": pl.InputPath,
			})
			return appliedResult(pl), nil
		}
		// Unfinished files carry no media extension, so they are never part of
		// the batch: only the folder itself shows they are there.
		blockers, err := findCleanupBlockers(ctx, pl.InputPath)
		if err != nil {
			logWarn(p, logging.EventProcessorCleanupSkippedFailed, fmt.Sprintf("WARNING  source folder cleanup skipped for %s: %v", pl.InputPath, err), err, logging.Fields{
				"input_path": pl.InputPath,
			})
			return appliedResult(pl), nil
		}
		if blockers.incomplete != "" {
			logWarn(p, logging.EventProcessorCleanupSkippedIncomplete, fmt.Sprintf("WARNING  source folder cleanup skipped for %s (unfinished download: %s)", pl.InputPath, filepath.Base(blockers.incomplete)), nil, logging.Fields{
				"input_path":      pl.InputPath,
				"incomplete_path": blockers.incomplete,
			})
			return appliedResult(pl), nil
		}
		if blockers.tooDeep != "" {
			logWarn(p, logging.EventProcessorCleanupSkippedMaxDepth, fmt.Sprintf("WARNING  source folder needs review: %s (folders nested more than %d deep were not scanned)", pl.InputPath, paths.MaxDepth), nil, logging.Fields{
				"input_path": pl.InputPath,
				"deep_path":  blockers.tooDeep,
				"depth":      paths.MaxDepth,
			})
			res := appliedResult(pl)
			res.FolderNeedsReview = true
			return res, nil
		}
		if err := cleanupSourceDirIfSafe(p, pl.InputPath); err != nil {
			logWarn(p, logging.EventProcessorCleanupSkippedFailed, fmt.Sprintf("WARNING  source folder cleanup skipped for %s: %v", pl.InputPath, err), err, logging.Fields{
				"input_path": pl.InputPath,
			})
		}
	}

	return appliedResult(pl), nil
}

// appliedResult builds the Result shared by every applyOne return path once
// the main media move has succeeded -- an associated-file/cleanup failure
// downstream is still reported as this same "applied" Result, since the main
// move (the thing that actually matters for library correctness) already
// landed.
func appliedResult(pl Plan) Result {
	return Result{Plan: pl, Applied: true, Handled: true, Reason: "applied"}
}

// skipDuplicateResult logs and builds the graceful-skip Result shared by
// both duplicate-detection paths: the Plan-time check (pl.DupVerdict.Skip())
// and the Apply-time TOCTOU downgrade (transfer.IsDestinationExists). It also
// records pl.InputPath in duplicateSkippedByInput so the batch-level cleanup
// gate below won't trash a directory that still holds this un-moved file.
func skipDuplicateResult(p *processorImpl, pl Plan, duplicateSkippedByInput map[string]bool) Result {
	if pl.InputPath != "" && duplicateSkippedByInput != nil {
		duplicateSkippedByInput[pl.InputPath] = true
	}
	matchPath := pl.DupVerdict.Path
	if matchPath == "" {
		matchPath = pl.DestMainPath
	}
	// A DuplicateReviewHold verdict always satisfies Skip() -- so a review
	// plan short-circuits at the pl.DupVerdict.Skip() guard in applyOne and
	// never reaches the TOCTOU downgrade caller. Here it just selects the
	// wording. A hold arises in either direction (decideResolutionDuplicate):
	// an untagged incoming file against a tagged library copy, or a tagged
	// incoming file against an untagged one -- pl.Resolution, the same input
	// that decision keyed on, says which.
	isReview := pl.DupVerdict.Kind == DuplicateReviewHold
	reason := fmt.Sprintf("already in library: %s", matchPath)
	if isReview {
		if pl.Resolution != "" {
			reason = fmt.Sprintf("%s release, possible duplicate of untagged %s -- left for review", pl.Resolution, matchPath)
		} else {
			reason = fmt.Sprintf("untagged release, possible duplicate of %s -- left for review", matchPath)
		}
	}
	logHistoryInfo(p, logging.EventProcessorInputSkippedDuplicate, logging.Fields{
		"input_path":      pl.InputPath,
		"dest_path":       pl.DestMainPath,
		"match_path":      matchPath,
		"held_for_review": isReview,
	})
	return Result{Plan: pl, Applied: false, Handled: true, Reason: reason, NeedsReview: isReview}
}

// handlePostMoveError warns about a problem that arose after dst was finalized
// (a source left behind, or permissions not set) and reports whether err was
// only that. The move itself succeeded, so the caller carries on.
func handlePostMoveError(p *processorImpl, err error, kind, src, dst string) bool {
	var ce *transfer.CleanupError
	var me *transfer.ModeError
	isCleanup := errors.As(err, &ce)
	isMode := errors.As(err, &me)

	if isCleanup {
		logSrc, logDst, logErr := src, dst, err
		if ce.Src != "" {
			logSrc = ce.Src
		}
		if ce.Dst != "" {
			logDst = ce.Dst
		}
		if ce.Err != nil {
			logErr = ce.Err
		}
		logWarn(p, logging.EventProcessorCleanupSourceFailed,
			fmt.Sprintf("WARNING  %s source not removed: %s -- %v", kind, logSrc, logErr),
			logErr,
			logging.Fields{"cleanup_kind": kind, "src": logSrc, "dst": logDst})
	}

	if isMode {
		logWarn(p, logging.EventProcessorMovePermissionsFailed,
			fmt.Sprintf("WARNING  permissions not set on %s (left at %04o); a media server may not be able to read it -- %v", dst, me.Mode, me.Err),
			me.Err,
			logging.Fields{"dst": dst, "mode": fmt.Sprintf("%04o", me.Mode)})
	}

	return isCleanup || isMode
}
