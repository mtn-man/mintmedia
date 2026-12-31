package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mtn-man/mintmedia/internal/jobrunner"
	"github.com/mtn-man/mintmedia/internal/logging"
	"github.com/mtn-man/mintmedia/internal/notify"
	"github.com/mtn-man/mintmedia/internal/paths"
	"github.com/mtn-man/mintmedia/internal/processor"
	"github.com/mtn-man/mintmedia/internal/resultformat"
	"github.com/mtn-man/mintmedia/internal/shutdown"
	"github.com/mtn-man/mintmedia/internal/transmission"
	"github.com/mtn-man/mintmedia/internal/watch"
)

// ErrShutdownTimedOut indicates the daemon did not finish shutting down within its grace/force timeout.
var ErrShutdownTimedOut = errors.New("daemon shutdown timed out")

var newDaemonCaffeinate = func() notify.CaffeinateController {
	return notify.NewCaffeinate()
}

// Daemon wires together the watcher + processor + optional Transmission client.
type Daemon struct {
	Watcher *watch.DropFolderWatcher
	Proc    processor.Processor

	// Optional: if nil, Transmission cleanup is disabled.
	Tx *transmission.Client

	// Optional: unified operational logger.
	Logger logging.Logger

	// Destination directories (resolved absolute paths)
	MoviesDir string
	ShowsDir  string

	// If true, daemon will defer processing until destination
	// directories exist and are writable.
	DeferDestinationChecks bool

	// SettleDuration is how long an unfinished media file must go unmodified
	// before its input is tried again.
	SettleDuration time.Duration

	// Sounds (best-effort; empty disables)
	SoundDone string // played after successful APPLIED processing based on DoneNotificationMode
	// done notification policy: per_file | per_job | off
	DoneNotificationMode string

	// Minimum spacing between done-sound plays. Per-file mode on a fast,
	// same-filesystem batch can trigger many done signals within
	// milliseconds of each other; without coalescing they'd overlap into a
	// cacophony rather than distinct dings. If <= 0, defaults to 3s.
	SoundDoneCooldown time.Duration

	// internal: coalesces rapid-fire done-sound triggers (see SoundDoneCooldown).
	soundDebounce notify.Debouncer

	// Time to wait for in-flight processing jobs to finish after shutdown is requested.
	ShutdownGraceDuration time.Duration

	// Additional time to wait after force-canceling in-flight jobs.
	ShutdownForceTimeout time.Duration

	// If true, after any successful APPLIED processing, attempt to remove all completed torrents from Transmission.
	AutoCleanupCompletedTorrents bool

	// Cooldown between Transmission cleanup attempts. If <= 0, defaults to 120s.
	CleanupCooldown time.Duration

	// internal: coalesces rapid-fire Transmission cleanup attempts (see CleanupCooldown).
	cleanupDebounce notify.Debouncer

	// internal: tracks in-flight paths to suppress duplicate processing.
	// See inFlightSet (inflight.go) for the concurrency-safe state this wraps.
	inFlight inFlightSet

	// internal: tracks which destination categories (Movies/Shows) are
	// currently refusing writes (disk full, over quota, permission denied).
	// See processor.DestDegradedTracker for the concurrency-safe state this wraps.
	destDegraded processor.DestDegradedTracker

	// internal: hands a path back to Run's main loop for deferred retry once
	// its destination becomes writable again. Written by the runWorker
	// goroutine, read by the main loop goroutine.
	deferredRetry chan retryItem

	// internal: hands inputs with unfinished files back to Run's main loop, to
	// be tried again once quiet. Written by runWorker, read by the main loop.
	unfinishedRetry chan unfinishedItem

	// internal test seam; defaults to paths.DirWritable when nil.
	dirWritableFn func(string) bool

	// internal test seam; defaults to notify.PlaySound when nil.
	playSoundFn func(context.Context, string) error
}

// retryItem is a path deferred because its destination category was
// degraded at the time it was dequeued or attempted.
type retryItem struct {
	path     string
	category processor.Category
}

// unfinishedItem is an input waiting on files that may still be being written.
type unfinishedItem struct {
	path  string
	files []string
}

// workItem is a unit of work queued for the single processing worker.
type workItem struct {
	path        string
	inFlightKey string
}

// Run starts the daemon loop. The caller is responsible for creating and starting the Watcher and Poller.
// However, for convenience and symmetry with the current approach, Run() will Start() them if not started yet.
//
// Recommended usage from main:
//
//	w := watch.NewDropFolderWatcher(...)
//	d := &daemon.Daemon{Watcher:w, Proc:proc, Tx:tx, ...}
//	return d.Run(ctx)
func (d *Daemon) Run(ctx context.Context) error {
	if d.Watcher == nil {
		return fmt.Errorf("daemon: Watcher is nil")
	}
	if d.Proc == nil {
		return fmt.Errorf("daemon: Proc is nil")
	}

	// Prevent macOS idle sleep for the lifetime of the daemon (best-effort).
	stop := notify.StartCaffeinate(newDaemonCaffeinate, d.caffeinateHooks())
	defer stop()

	// Defaults
	if d.CleanupCooldown <= 0 {
		d.CleanupCooldown = 120 * time.Second
	}
	if d.SoundDoneCooldown <= 0 {
		// afplay on the default done sound runs ~2s; add a 1s margin so back-
		// to-back plays don't clip into each other's tail.
		d.SoundDoneCooldown = 3 * time.Second
	}
	if strings.TrimSpace(d.DoneNotificationMode) == "" {
		d.DoneNotificationMode = notify.DoneNotificationPerFile
	}
	policy := shutdown.ResolvePolicy(d.ShutdownGraceDuration, d.ShutdownForceTimeout)
	d.ShutdownGraceDuration = policy.Grace
	d.ShutdownForceTimeout = policy.Force

	hooks := shutdown.Hooks{
		OnWaitStart: func(grace time.Duration) {
			d.logConsoleWarn(
				logging.EventSystemShutdownRequested,
				"\n"+resultformat.ShutdownWaitMessage("jobs", grace),
				nil,
				logging.Fields{"grace": shutdown.FormatDurationCompact(grace)},
			)
			d.logHistoryInfo(logging.EventSystemShutdownRequested, logging.Fields{
				"grace": shutdown.FormatDurationCompact(grace),
			})
		},
		OnGraceElapsed: func(force time.Duration) {
			d.logWarn(
				logging.EventSystemShutdownGraceElapsed,
				"\n"+resultformat.ShutdownGraceElapsedMessage("jobs", force),
				nil,
				logging.Fields{"force": shutdown.FormatDurationCompact(force)},
			)
		},
	}

	d.inFlight.Reset()
	d.destDegraded.Reset()
	if d.dirWritableFn == nil {
		d.dirWritableFn = paths.DirWritable
	}
	d.deferredRetry = make(chan retryItem, 128)
	d.unfinishedRetry = make(chan unfinishedItem, 128)

	// Wire media-aware ordering into the watcher's settle batch. The closure
	// captures ctx so sorting respects daemon shutdown cancellation.
	d.Watcher.SetSortFunc(func(entries []watch.Entry) []string {
		candidates := make([]processor.Candidate, len(entries))
		paths := make([]string, len(entries))
		for i, e := range entries {
			candidates[i] = processor.Candidate{Path: e.Path, IsDir: e.IsDir}
			paths[i] = e.Path
		}
		sorted, errs, sortErr := d.Proc.SortCandidates(ctx, candidates)
		if sortErr != nil {
			return paths // context canceled; preserve original order
		}
		for _, se := range errs {
			d.logSortParseError(se.Path, se.Err)
		}
		return sorted
	})

	// Start watcher (safe to call even if already running in your design).
	if err := d.Watcher.Start(ctx); err != nil {
		return fmt.Errorf("start watcher: %w", err)
	}
	defer func() {
		if err := d.Watcher.Close(); err != nil {
			d.logConsoleWarn(logging.EventSystemShutdownComplete, fmt.Sprintf("WARNING  watcher close: %v", err), err, nil)
		}
	}()

	workQueue := make(chan workItem, 128)
	outcome := make(chan workerOutcome, 1)
	go d.runWorker(ctx, policy, hooks, workQueue, outcome)

	d.logConsoleInfo(logging.EventSystemStartup, "STARTED  mintmedia daemon\n", nil)
	if d.Tx != nil {
		d.logConsoleInfo(logging.EventSystemStartup, "Transmission cleanup enabled.", nil)
	}
	d.logConsoleInfo(logging.EventSystemStartup, "Press Ctrl+C to stop.\n", nil)
	d.logHistoryInfo(logging.EventSystemStartup, logging.Fields{
		"schema": logging.SchemaV1,
		"mode":   "daemon",
	})

	// pending is keyed by inFlight's normalized identity, not the raw path, so
	// two spellings of the same real file (a symlink, or a case difference on
	// macOS) collapse to one entry instead of double-counting; the raw path is
	// the value since dispatch needs it, not the normalized form.
	pending := make(map[string]string)
	// degradedPending is likewise keyed by normalized identity; retryItem.path
	// already carries the raw path for dispatch.
	degradedPending := make(map[string]retryItem)
	var lastWaitLog time.Time
	unfinished := make(map[string]unfinishedItem)

	retryTick := time.NewTicker(5 * time.Second)
	defer retryTick.Stop()

runLoop:
	for {
		select {
		case <-ctx.Done():
			// Stop accepting new work; exit the event loop and drain below.
			break runLoop

		case <-retryTick.C:
			if err := d.retryDeferredDestinationChecks(ctx, workQueue, pending); err != nil {
				return err
			}
			d.recoverDegradedDestinations(ctx, workQueue, degradedPending)
			d.retryUnfinished(ctx, workQueue, unfinished)

		case item := <-d.unfinishedRetry:
			unfinished[d.inFlight.Key(item.path)] = item

		case item := <-d.deferredRetry:
			degradedPending[d.inFlight.Key(item.path)] = item

		// --- Watcher errors ---
		case err, ok := <-d.Watcher.Errors():
			if !ok {
				return nil
			}
			if err != nil {
				d.logError(logging.EventDaemonWatchError, fmt.Sprintf("ERROR    watcher: %v", err), err, nil)
			}

		// --- Stable filesystem events ---
		case path, ok := <-d.Watcher.Events():
			if !ok {
				return nil
			}
			path = strings.TrimSpace(path)
			if path == "" {
				continue
			}
			path = filepath.Clean(path)
			key := d.inFlight.Key(path)
			if key == "" {
				return fmt.Errorf("empty in-flight key for path: %s", path)
			}

			if d.DeferDestinationChecks && !d.destinationsReady() {
				if d.inFlight.Is(key) {
					d.logHistoryInfo(logging.EventDaemonPathDuplicate, logging.Fields{"path": path})
					continue
				}
				pending[key] = path
				if lastWaitLog.IsZero() || time.Since(lastWaitLog) > time.Minute {
					d.logInfo(
						logging.EventSystemDestinationsWaiting,
						"INFO     destination library unavailable; waiting...",
						logging.Fields{"pending": len(pending)},
					)
					lastWaitLog = time.Now()
				}
				continue
			}

			if d.dispatchToQueue(ctx, workQueue, path, key) {
				break runLoop
			}
		}
	}

	return d.awaitShutdown(outcome)
}

// retryDeferredDestinationChecks drains items held in pending (deferred at
// watch-time because defer_destination_checks was set and destinations
// weren't ready yet) once destinationsReady() reports they now are.
func (d *Daemon) retryDeferredDestinationChecks(ctx context.Context, workQueue chan<- workItem, pending map[string]string) error {
	if len(pending) == 0 || !d.DeferDestinationChecks || !d.destinationsReady() {
		return nil
	}

	pendingPaths := make([]string, 0, len(pending))
	for _, pth := range pending {
		pendingPaths = append(pendingPaths, pth)
	}
	sortedPaths, sortErrs, sortErr := d.Proc.SortCandidates(ctx, candidatesForPaths(pendingPaths))
	if sortErr != nil {
		sortedPaths = pendingPaths // context canceled; fall back to arbitrary order
	}
	for _, se := range sortErrs {
		// Leave parse-error paths in pending; they will be retried on the next tick.
		d.logSortParseError(se.Path, se.Err)
	}

	fileCount, _ := processor.SumMainMediaCounts(ctx, d.Proc, sortedPaths)
	noun := resultformat.Pluralize(fileCount, "file", "files")
	d.logInfo(
		logging.EventSystemDestinationsReady,
		fmt.Sprintf("INFO     destinations ready; processing %d pending %s.", fileCount, noun),
		logging.Fields{"pending": fileCount},
	)
	for _, pth := range sortedPaths {
		key := d.inFlight.Key(pth)
		if key == "" {
			return fmt.Errorf("empty in-flight key for path: %s", pth)
		}
		delete(pending, key)
		d.dispatchToQueue(ctx, workQueue, pth, key)
	}
	return nil
}

// candidatesForPaths builds SortCandidates input from bare paths, which carry
// no directory fact of their own. A path that can't be stat'd is treated as a
// non-directory; Plan reports the real error when it is dispatched.
func candidatesForPaths(paths []string) []processor.Candidate {
	candidates := make([]processor.Candidate, len(paths))
	for i, p := range paths {
		st, err := os.Stat(p)
		candidates[i] = processor.Candidate{Path: p, IsDir: err == nil && st.IsDir()}
	}
	return candidates
}

// recoverDegradedDestinations probes any runtime-degraded destination for
// recovery, then flushes items held in degradedPending whose category has
// cleared -- independent of retryDeferredDestinationChecks (different
// trigger: a destination that was ready and later went degraded mid-run,
// rather than one deferred from watch-time).
func (d *Daemon) recoverDegradedDestinations(ctx context.Context, workQueue chan<- workItem, degradedPending map[string]retryItem) {
	for _, cat := range d.destDegraded.Degraded() {
		if !d.dirWritableFn(d.dirFor(cat)) {
			continue
		}
		if !d.destDegraded.Clear(cat) {
			continue
		}
		d.logInfo(
			logging.EventDaemonDestinationRecovered,
			fmt.Sprintf("INFO     %s destination available again; resuming pending items", cat),
			logging.Fields{"category": string(cat)},
		)
	}
	for key, item := range degradedPending {
		if d.destDegraded.IsDegraded(item.category) {
			continue
		}
		delete(degradedPending, key)
		// key is already item.path's normalized identity -- it was computed
		// once at insertion (see the deferredRetry case in Run), so unlike
		// retryDeferredDestinationChecks (which only has raw paths from
		// SortCandidates to work with) there's no fresh path to re-normalize
		// here.
		d.dispatchToQueue(ctx, workQueue, item.path, key)
	}
}

// retryUnfinished redispatches each input in unfinished once none of the files
// it is waiting on is still unfinished, and forgets inputs that are gone. A
// watcher event alone is not enough: one that arrives while the input is still
// being processed is dropped.
func (d *Daemon) retryUnfinished(ctx context.Context, workQueue chan<- workItem, unfinished map[string]unfinishedItem) {
	stillUnfinished := func(file string) bool {
		return processor.StillUnfinished(file, d.SettleDuration)
	}
	for key, item := range unfinished {
		if _, err := os.Stat(item.path); err != nil {
			delete(unfinished, key)
			continue
		}
		if d.inFlight.Is(key) || slices.ContainsFunc(item.files, stillUnfinished) {
			continue
		}
		delete(unfinished, key)
		d.dispatchToQueue(ctx, workQueue, item.path, key)
	}
}

// awaitShutdown blocks until runWorker fully stops, then reports how the
// shutdown went. jobrunner.Run (invoked per item inside processPath)
// guarantees runWorker returns within policy.Grace+policy.Force of ctx being
// canceled, even if the underlying processor ignores cancellation entirely,
// so this wait is bounded in practice despite having no explicit timeout here.
func (d *Daemon) awaitShutdown(outcome <-chan workerOutcome) error {
	result := <-outcome

	if !result.lastItemTimedOut {
		d.logInfo(logging.EventSystemShutdownComplete, "\nShutdown complete.", nil)
		return nil
	}
	d.logHistoryError(logging.EventSystemShutdownTimeout, ErrShutdownTimedOut, logging.Fields{
		"grace": shutdown.FormatDurationCompact(d.ShutdownGraceDuration),
		"force": shutdown.FormatDurationCompact(d.ShutdownForceTimeout),
	})

	return fmt.Errorf(
		"%w (grace=%s force=%s)",
		ErrShutdownTimedOut,
		shutdown.FormatDurationCompact(d.ShutdownGraceDuration),
		shutdown.FormatDurationCompact(d.ShutdownForceTimeout),
	)
}

// workerOutcome reports how runWorker's item processing ended.
type workerOutcome struct {
	// lastItemTimedOut is true when the item runWorker was processing gave up
	// per its shutdown.Policy (see jobrunner.Run).
	lastItemTimedOut bool
}

func (d *Daemon) runWorker(runCtx context.Context, policy shutdown.Policy, hooks shutdown.Hooks, queue <-chan workItem, outcome chan<- workerOutcome) {
	for {
		// Give runCtx cancellation priority over dequeuing another item: once
		// shutdown has been observed, stop pulling from queue entirely rather
		// than racing the two select cases below. Without this, a canceled
		// runCtx and a non-empty queue are both permanently ready, so plain
		// select could keep "choosing" queue across iterations and run
		// jobrunner.Run's grace/force drain (and its hooks) again for every
		// additional item, instead of bounding the whole shutdown to one
		// grace+force window.
		select {
		case <-runCtx.Done():
			outcome <- workerOutcome{}
			return
		default:
		}

		select {
		case <-runCtx.Done():
			outcome <- workerOutcome{}
			return
		case item, ok := <-queue:
			if !ok {
				outcome <- workerOutcome{}
				return
			}
			if d.processPath(runCtx, policy, hooks, item.path, item.inFlightKey) {
				outcome <- workerOutcome{lastItemTimedOut: true}
				return
			}
		}
	}
}

// processPath runs one item through jobrunner.Run, applying policy/hooks so
// shutdown of the daemon's run context (ctx) is handled with a bounded
// graceful-then-forced drain. It reports timedOut=true when the item was
// abandoned per policy (see jobrunner.Run's late-callback-dropping guarantee).
func (d *Daemon) processPath(ctx context.Context, policy shutdown.Policy, hooks shutdown.Hooks, pth string, inFlightKey string) (timedOut bool) {
	defer d.inFlight.Clear(inFlightKey)

	// Fast path: if this item's category is already known degraded, defer it
	// rather than attempting a move that can only fail the same way.
	if cat, skip := d.destDegraded.ClassifyDegraded(ctx, d.Proc, pth); skip {
		d.logInfo(
			logging.EventDaemonDestinationDeferred,
			fmt.Sprintf("INFO     %s destination still unavailable, deferring: %s", cat, pth),
			logging.Fields{"path": pth, "category": string(cat)},
		)
		select {
		case d.deferredRetry <- retryItem{path: pth, category: cat}:
		case <-ctx.Done():
		}
		return false
	}

	start := time.Now()
	jobCtx := context.WithoutCancel(ctx)
	planner := notify.NewDoneSoundPlanner(d.DoneNotificationMode)
	var unfinishedFiles []string
	emit := func(r processor.Result) {
		dur := time.Since(start).Round(time.Second)
		start = time.Now()
		if r.Applied {
			d.logConsoleInfo(
				logging.EventProcessorMoveMainApplied,
				resultformat.CompactLine(r, resultformat.CleanName(r.Plan.MainSourcePath), dur),
				logging.Fields{"path": pth, "dest_path": r.Plan.DestMainPath, "duration": dur.String()},
			)
			d.playDoneCount(jobCtx, planner.OnAppliedMain())
			return
		}
		if processor.IsSuppressedResult(r) {
			return
		}
		if r.Unfinished {
			unfinishedFiles = append(unfinishedFiles, r.WaitingOn...)
			if !r.Repeat {
				d.logConsoleInfo(
					logging.EventProcessorInputSkippedUnfinished,
					resultformat.CompactLine(r, resultformat.CleanName(pth), dur),
					logging.Fields{"path": pth, "reason": r.Reason},
				)
			}
			return
		}
		d.logConsoleInfo(
			logging.EventProcessorInputSkippedParseError,
			resultformat.CompactLine(r, resultformat.CleanName(pth), dur),
			logging.Fields{"path": pth, "reason": r.Reason, "duration": dur.String()},
		)
	}

	_, err := jobrunner.Run(ctx, policy, hooks, d.Proc, pth, emit)
	if errors.Is(err, jobrunner.ErrAbandoned) {
		return true
	}

	if len(unfinishedFiles) > 0 {
		select {
		case d.unfinishedRetry <- unfinishedItem{path: pth, files: unfinishedFiles}:
		case <-ctx.Done():
		}
	}

	dur := time.Since(start).Round(time.Second)

	var destErr *processor.DestinationUnavailableError
	if errors.As(err, &destErr) {
		if d.destDegraded.Mark(destErr.Category) {
			d.logError(
				logging.EventDaemonDestinationDegraded,
				resultformat.DestinationDegradedLine(
					destErr.Category, destErr.Err, "pausing new %s items until it recovers", d.dirFor(destErr.Category), 0,
				),
				destErr.Err,
				logging.Fields{"category": string(destErr.Category), "dir": d.dirFor(destErr.Category), "path": pth},
			)
		}
		select {
		case d.deferredRetry <- retryItem{path: pth, category: destErr.Category}:
		case <-ctx.Done():
		}
		return false
	}

	if err != nil {
		d.logError(
			logging.EventDaemonProcessError,
			resultformat.ErrorLine(pth, err, dur),
			err,
			logging.Fields{"path": pth, "duration": dur.String()},
		)
		return false
	}

	d.playDoneCount(jobCtx, planner.OnJobComplete())

	if planner.HasAppliedMain() {
		d.cleanupCompletedTorrents(jobCtx)
	}
	return false
}

// playDoneCount plays d.SoundDone up to count times, debounced against
// d.soundDebounce/d.SoundDoneCooldown, fire-and-forget -- the daemon process
// keeps running after this returns, so there's nothing to join.
func (d *Daemon) playDoneCount(ctx context.Context, count int) {
	player := notify.DoneSoundPlayer{
		Debounce: &d.soundDebounce,
		Cooldown: d.SoundDoneCooldown,
		Play:     d.playSoundFn,
	}
	player.PlayCount(ctx, d.SoundDone, count)
}

func (d *Daemon) cleanupCompletedTorrents(ctx context.Context) {
	// Only run when Transmission is enabled and the feature is turned on.
	if d.Tx == nil || !d.AutoCleanupCompletedTorrents {
		return
	}

	// Cooldown gate
	if !d.cleanupDebounce.Allow(time.Now(), d.CleanupCooldown) {
		return
	}

	// RemoveCompleted obeys caller context. Detach from shutdown cancellation,
	// but keep a hard timeout so cleanup cannot hang indefinitely.
	base := context.WithoutCancel(ctx)
	tctx, cancel := context.WithTimeout(base, 30*time.Second)
	defer cancel()

	removed, err := d.Tx.RemoveCompleted(tctx)
	if err != nil {
		d.logError(logging.EventDaemonTxCleanupError, fmt.Sprintf("ERROR    torrent cleanup: %v", err), err, nil)
		return
	}
	if removed > 0 {
		noun := resultformat.Pluralize(removed, "torrent", "torrents")
		d.logInfo(
			logging.EventDaemonTxCleanupRemoved,
			fmt.Sprintf("REMOVED  %d completed %s", removed, noun),
			logging.Fields{"removed": removed},
		)
	}
}

// dispatchToQueue marks pth (already resolved to key by the caller, since
// some callers need the key for an earlier check too) in-flight and enqueues
// it on workQueue, logging and skipping if it's already in-flight. It reports
// whether ctx was done before the enqueue could complete.
func (d *Daemon) dispatchToQueue(ctx context.Context, workQueue chan<- workItem, pth, key string) (canceled bool) {
	if !d.inFlight.TryMark(key) {
		d.logHistoryInfo(logging.EventDaemonPathDuplicate, logging.Fields{"path": pth})
		return false
	}
	select {
	case workQueue <- workItem{path: pth, inFlightKey: key}:
		return false
	case <-ctx.Done():
		d.inFlight.Clear(key)
		return true
	}
}

// dirFor maps a processor.Category to its configured destination directory.
func (d *Daemon) dirFor(cat processor.Category) string {
	return processor.DirFor(cat, d.MoviesDir, d.ShowsDir)
}

// destinationsReady returns true when both destination directories are present and writable.
func (d *Daemon) destinationsReady() bool {
	if strings.TrimSpace(d.MoviesDir) == "" || strings.TrimSpace(d.ShowsDir) == "" {
		return false
	}
	return paths.DirWritable(d.MoviesDir) && paths.DirWritable(d.ShowsDir)
}
