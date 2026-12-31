package processor

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mtn-man/mintmedia/internal/logging"
	"github.com/mtn-man/mintmedia/internal/metadata"
	"github.com/mtn-man/mintmedia/internal/paths"
)

// A folder is sorted whole or not at all while any of its media may still be
// being written: how a file is named depends on how many share its folder, so
// moving some now would change how the rest are named later.

// unfinishedFiles returns the files showing that pl's input is not ready to be
// sorted, or nil if it is. A folder is inspected once per batch, through cache,
// so the answer comes from before any of its files have moved.
func unfinishedFiles(p *processorImpl, pl Plan, cache map[string][]string) []string {
	if pl.InputPath == "" || pl.InputPath == pl.MainSourcePath {
		stamp, err := paths.StampFile(pl.MainSourcePath)
		// A stat failure is left for the move to report.
		if err == nil && stamp.ModifiedWithin(p.cfg.MinSourceAge) {
			return []string{pl.MainSourcePath}
		}
		return nil
	}

	if found, ok := cache[pl.InputPath]; ok {
		return found
	}
	found := unfinishedInFolder(p, pl.InputPath)
	cache[pl.InputPath] = found
	return found
}

// unfinishedInFolder returns the files under dir, to the depth media scanning
// reaches, that show its media is still being written: media files, including
// ones carrying an incomplete-download suffix, modified within MinSourceAge,
// and aria2 control files for media. It also checks for "<dir>.aria2", which
// marks the whole folder.
//
// An old suffixed file does not count: a client can leave one behind for a file
// that was never selected for download. It still keeps the folder from being
// trashed (see findCleanupBlockers).
func unfinishedInFolder(p *processorImpl, dir string) []string {
	var found []string

	control := filepath.Clean(dir) + aria2ControlSuffix
	if _, err := os.Lstat(control); err == nil {
		found = append(found, control)
	}

	// Unreadable entries are skipped, as they are when scanning for media.
	_ = filepath.WalkDir(dir, func(path string, de fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if de.IsDir() {
			if !paths.WithinMaxDepth(dir, path, paths.MaxDepth) {
				return filepath.SkipDir
			}
			return nil
		}

		name, _ := trimIncompleteDownloadSuffix(de.Name())
		if !isExtInSet(strings.ToLower(filepath.Ext(name)), p.mainExtSet) || isPromoFile(name) || metadata.IsTempFile(name) {
			return nil
		}
		if StillUnfinished(path, p.cfg.MinSourceAge) {
			found = append(found, path)
		}
		return nil
	})
	return found
}

// StillUnfinished reports whether path, a media file or one of a Result's
// WaitingOn files, still keeps its input from being sorted: an aria2 control
// file does for as long as it exists, and anything else until it has been quiet
// for window.
func StillUnfinished(path string, window time.Duration) bool {
	stamp, err := paths.StampFile(path)
	if err != nil {
		return false
	}
	return strings.EqualFold(filepath.Ext(path), aria2ControlSuffix) || stamp.ModifiedWithin(window)
}

// unfinishedResult builds the Result for a main file left in place because
// waitingOn may still be being written, and records pl.InputPath so the
// batch-level cleanup gate won't trash the folder that holds it. An input is
// reported once; later results for it are marked Repeat.
func unfinishedResult(p *processorImpl, pl Plan, waitingOn []string, unfinishedByInput map[string]bool) Result {
	if pl.InputPath != "" && unfinishedByInput != nil {
		unfinishedByInput[pl.InputPath] = true
	}

	key := pl.InputPath
	if key == "" {
		key = pl.MainSourcePath
	}
	reason := "may still be downloading"
	if key != waitingOn[0] {
		name, _ := trimIncompleteDownloadSuffix(filepath.Base(waitingOn[0]))
		reason = name + " " + reason
	}

	repeat := !p.firstSkipWarning("unfinished:" + key)
	if !repeat {
		logHistoryInfo(p, logging.EventProcessorInputSkippedUnfinished, logging.Fields{
			"input_path": pl.InputPath,
			"path":       waitingOn[0],
		})
	}
	return Result{Plan: pl, Handled: true, Reason: reason, Unfinished: true, WaitingOn: waitingOn, Repeat: repeat}
}
