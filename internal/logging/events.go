package logging

// Event is the canonical identifier for a structured operational log event.
type Event string

// Canonical event identifiers logged across the daemon/CLI.
const (
	EventSystemStartup                   Event = "system.startup"
	EventSystemDestinationsReady         Event = "system.destinations.ready"
	EventSystemDestinationsWaiting       Event = "system.destinations.waiting"
	EventSystemShutdownRequested         Event = "system.shutdown.requested"
	EventSystemShutdownGraceElapsed      Event = "system.shutdown.grace.elapsed"
	EventSystemShutdownComplete          Event = "system.shutdown.complete"
	EventSystemShutdownTimeout           Event = "system.shutdown.timeout"
	EventSystemMetadataTaggerUnavailable Event = "system.metadata.tagger.unavailable"

	EventDaemonPathDuplicate    Event = "daemon.path.duplicate"
	EventDaemonWatchError       Event = "daemon.watch.error"
	EventDaemonProcessError     Event = "daemon.process.error"
	EventDaemonTxCleanupError   Event = "daemon.tx.cleanup.error"
	EventDaemonTxCleanupRemoved Event = "daemon.tx.cleanup.removed"

	EventDaemonDestinationDegraded  Event = "daemon.destination.degraded"
	EventDaemonDestinationRecovered Event = "daemon.destination.recovered"
	EventDaemonDestinationDeferred  Event = "daemon.destination.deferred"

	EventProcessorMoveMainApplied                 Event = "processor.move.main.applied"
	EventProcessorMoveAssociatedApplied           Event = "processor.move.associated.applied"
	EventProcessorMoveAssociatedFailed            Event = "processor.move.associated.failed"
	EventProcessorCleanupSkippedAssociatedFailed  Event = "processor.cleanup.skipped.associated.failed"
	EventProcessorCleanupSkippedDuplicate         Event = "processor.cleanup.skipped.duplicate"
	EventProcessorCleanupSkippedFailed            Event = "processor.cleanup.skipped.failed"
	EventProcessorCleanupSkippedIncomplete        Event = "processor.cleanup.skipped.incomplete"
	EventProcessorCleanupSkippedMaxDepth          Event = "processor.cleanup.skipped.max.depth"
	EventProcessorCleanupSourceFailed             Event = "processor.cleanup.source.failed"
	EventProcessorMovePermissionsFailed           Event = "processor.move.permissions.failed"
	EventProcessorInputMaxDepthNoMedia            Event = "processor.input.max.depth.no.media"
	EventProcessorInputSkippedInputMissing        Event = "processor.input.skipped.input.missing"
	EventProcessorInputSkippedParseError          Event = "processor.input.skipped.parse.error"
	EventProcessorInputSkippedNotMedia            Event = "processor.input.skipped.not.media"
	EventProcessorInputSkippedNoMainMedia         Event = "processor.input.skipped.no.main.media"
	EventProcessorInputSkippedDuplicate           Event = "processor.input.skipped.duplicate"
	EventProcessorInputSkippedUnfinished          Event = "processor.input.skipped.unfinished"
	EventProcessorMoviePackSkipUnparseable        Event = "processor.movie.pack.skip.unparseable"
	EventProcessorMovieDuplicateNotice            Event = "processor.movie.duplicate.notice"
	EventProcessorShowFolderQualifiedGuess        Event = "processor.show.folder.qualified.guess"
	EventProcessorShowFolderExtraQualifierMatch   Event = "processor.show.folder.extra.qualifier.match"
	EventProcessorShowPossibleDuplicateFolder     Event = "processor.show.folder.duplicate.possible"
	EventProcessorShowDuplicateResolutionMismatch Event = "processor.show.duplicate.resolution.mismatch"
	EventProcessorShowDuplicateNotice             Event = "processor.show.duplicate.notice"
	EventProcessorShowFileSkipUnparseable         Event = "processor.show.file.skip.unparseable"
	EventProcessorMetadataTitleWriteStarted       Event = "processor.metadata.title.write.started"
	EventProcessorMetadataTitleWriteApplied       Event = "processor.metadata.title.write.applied"
	EventProcessorMetadataTitleWriteFailed        Event = "processor.metadata.title.write.failed"
)

// AllOperationalEvents returns the complete set of production event constants.
func AllOperationalEvents() []Event {
	return []Event{
		EventSystemStartup,
		EventSystemDestinationsReady,
		EventSystemDestinationsWaiting,
		EventSystemShutdownRequested,
		EventSystemShutdownGraceElapsed,
		EventSystemShutdownComplete,
		EventSystemShutdownTimeout,
		EventSystemMetadataTaggerUnavailable,
		EventDaemonPathDuplicate,
		EventDaemonWatchError,
		EventDaemonProcessError,
		EventDaemonTxCleanupError,
		EventDaemonTxCleanupRemoved,
		EventDaemonDestinationDegraded,
		EventDaemonDestinationRecovered,
		EventDaemonDestinationDeferred,
		EventProcessorMoveMainApplied,
		EventProcessorMoveAssociatedApplied,
		EventProcessorMoveAssociatedFailed,
		EventProcessorCleanupSkippedAssociatedFailed,
		EventProcessorCleanupSkippedDuplicate,
		EventProcessorCleanupSkippedFailed,
		EventProcessorCleanupSkippedIncomplete,
		EventProcessorCleanupSkippedMaxDepth,
		EventProcessorCleanupSourceFailed,
		EventProcessorMovePermissionsFailed,
		EventProcessorInputMaxDepthNoMedia,
		EventProcessorInputSkippedInputMissing,
		EventProcessorInputSkippedParseError,
		EventProcessorInputSkippedNotMedia,
		EventProcessorInputSkippedNoMainMedia,
		EventProcessorInputSkippedDuplicate,
		EventProcessorInputSkippedUnfinished,
		EventProcessorMoviePackSkipUnparseable,
		EventProcessorMovieDuplicateNotice,
		EventProcessorShowFolderQualifiedGuess,
		EventProcessorShowFolderExtraQualifierMatch,
		EventProcessorShowPossibleDuplicateFolder,
		EventProcessorShowDuplicateResolutionMismatch,
		EventProcessorShowDuplicateNotice,
		EventProcessorShowFileSkipUnparseable,
		EventProcessorMetadataTitleWriteStarted,
		EventProcessorMetadataTitleWriteApplied,
		EventProcessorMetadataTitleWriteFailed,
	}
}

// DefaultHistoryInfoAllowlist returns info events that are persisted when
// history level is WARN.
func DefaultHistoryInfoAllowlist() []Event {
	return []Event{
		EventSystemStartup,
		EventSystemShutdownRequested,
		EventSystemShutdownComplete,
		EventSystemShutdownTimeout,
		EventSystemDestinationsWaiting,
		EventSystemDestinationsReady,
		EventProcessorMoveMainApplied,
		EventProcessorMoveAssociatedApplied,
		EventProcessorMetadataTitleWriteApplied,
		EventProcessorInputSkippedNotMedia,
		EventProcessorInputSkippedNoMainMedia,
		EventProcessorInputSkippedInputMissing,
		EventProcessorInputSkippedParseError,
		EventProcessorInputSkippedDuplicate,
		EventProcessorInputSkippedUnfinished,
		EventDaemonTxCleanupRemoved,
		EventDaemonPathDuplicate,
		EventDaemonDestinationRecovered,
		EventDaemonDestinationDeferred,
	}
}
