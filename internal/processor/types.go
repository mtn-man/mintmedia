// internal/processor/types.go
package processor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Category represents Mintmedia's two canonical library targets.
type Category string

// The two canonical categories.
const (
	CategoryMovie Category = "Movies"
	CategoryShow  Category = "Shows"
)

// Request describes a single processing request. It is intentionally small.
// - InputPath can be a file or a directory.
// - CategoryHint is optional; if set, it should be CategoryMovie or CategoryShow.
type Request struct {
	InputPath    string
	CategoryHint Category
	// OnResult receives each processing result as soon as it is available.
	// It is optional and is ignored when nil.
	// Contract: callbacks are invoked synchronously by Process, in result order,
	// and complete before Process returns.
	OnResult func(Result)
}

// Move describes an intended file move.
type Move struct {
	Source string // absolute or input-resolved source path
	Dest   string // absolute destination path
	Kind   string // "main" or "associated"
}

// DuplicateKind classifies the outcome of duplicate detection for a Plan.
type DuplicateKind int

const (
	// DuplicateNone means not a duplicate -- the move proceeds normally.
	DuplicateNone DuplicateKind = iota
	// DuplicateExact means an existing library entry matches; Apply must skip.
	DuplicateExact
	// DuplicateReviewHold applies under resolution_aware, for movies and
	// shows alike -- a tagged/untagged resolution mismatch against the
	// target folder/identity, in either direction: an untagged incoming
	// release colliding with a resolution-tagged copy, or a tagged incoming
	// release colliding with an untagged copy. Skipped, but surfaced as a
	// WARNING/NeedsReview hold, not a silent skip.
	DuplicateReviewHold
	// DuplicateSortAlong applies under resolution_aware, for movies and shows
	// alike -- not a skip; sorts in beside an existing copy of the same
	// film/episode at a different resolution (both sides resolution-tagged).
	DuplicateSortAlong
)

// DuplicateVerdict is the outcome of duplicate detection for a Plan.
type DuplicateVerdict struct {
	Kind DuplicateKind
	// Path is the existing-library path associated with Kind. Empty for
	// DuplicateNone. Empty for DuplicateExact when the match IS
	// pl.DestMainPath (the literal-collision case needs no separate path).
	// Populated for DuplicateReviewHold and DuplicateSortAlong.
	Path string
}

// Skip reports whether Apply must not attempt this plan's move and should
// report a graceful skip instead.
func (v DuplicateVerdict) Skip() bool {
	return v.Kind == DuplicateExact || v.Kind == DuplicateReviewHold
}

// Plan is the deterministic result of analyzing an input.
// It should be stable and testable, and should not depend on global state.
type Plan struct {
	// Input
	InputPath    string
	CategoryHint Category

	// Category decision
	Category Category

	// Main media selection
	MainSourcePath string // chosen main media file (may equal InputPath if InputPath is a file)
	MainExt        string // includes leading dot, e.g. ".mkv"
	MainBaseName   string // basename of MainSourcePath

	// Parsed identity (one of Movie or Show fields will be populated based on Category)
	MovieTitle string // e.g. "Get Smart (2008)"

	ShowName    string // e.g. "Stranger Things"
	ShowYear    string // e.g. "2016" or "" if unknown/not used
	Season      int    // e.g. 5
	Episode     int    // e.g. 8
	EpisodeEnd  int    // e.g. 9 for a "S05E08-E09" range; 0 when not a range
	EpisodePart string // e.g. "a" for a "S05E08a" split-part episode; "" otherwise

	// EpisodeDate is the canonical "YYYY-MM-DD" air date for a date-
	// identified episode (the daily/talk-show naming convention -- no SxxEyy
	// token at all, e.g. "The Daily Show.July.30.2021..."), or "" otherwise.
	// When set, Season/Episode/EpisodeEnd/EpisodePart are always their zero
	// values -- see parseDatedShowFromName/resolveShowIdentity.
	EpisodeDate string

	// Destination computation
	DestDir      string // directory containing main file
	DestRadix    string // base filename without extension used for main and associated files
	DestMainPath string // full destination path for the main file (DestDir + DestRadix + MainExt)

	// Resolution is the release resolution detected from the source filename
	// (e.g. "1080p"), or "" when none was found or detection is disabled. When
	// Config.ResolutionAware is set it is appended to DestRadix as a
	// " - <res>" suffix.
	Resolution string

	// MetadataTitle is the resolution-free destination radix used for the
	// embedded container "title" tag, so an enabled ResolutionAware doesn't
	// push a "- 1080p" suffix into file metadata. Empty on plans built before
	// this field existed; Apply falls back to DestRadix then.
	//
	// For shows this deliberately never includes EpisodeTitle: it also
	// doubles as the identity string scanShowFolderForResolution/
	// showIdentityMatch compare on, and folding the episode title in would
	// break that comparison for an already-sorted episode whose title text
	// differs (or is absent). Apply appends EpisodeTitle on top of this when
	// building the actual embedded tag value.
	MetadataTitle string

	// EpisodeTitle is an already-clean trailing episode title recognized on
	// the source filename (e.g. "Bad Optics"), only ever set for
	// CategoryShow when Config.PreserveEpisodeTitles is on. Empty when the
	// feature is off or no clean title was found -- see
	// extractShowEpisodeTitle.
	EpisodeTitle string

	// Associated files to move (if any)
	Associated []Move

	// DupVerdict is the outcome of duplicate/sort-alongside detection for
	// this plan. The zero value (DuplicateNone) means "not a duplicate."
	// ReviewHold and SortAlong are only ever produced when Config.ResolutionAware
	// is true, for either category.
	DupVerdict DuplicateVerdict

	// Cleanup intent (optional; not all Apply implementations will honor this initially)
	DeleteEmptyInputDir bool
}

// resolutionSuffixSep is the exact separator Plan inserts between the radix
// and a detected resolution when Config.ResolutionAware folds it into
// DestRadix. plan.go's append sites and HasResolutionSuffix share this one
// literal so a future change to the suffix format can't silently desync the
// writer from the one place that reads it back.
const resolutionSuffixSep = " - "

// HasResolutionSuffix reports whether DestRadix actually carries the
// resolution suffix Plan appends when Config.ResolutionAware folds a
// detected resolution into the sorted name. Resolution is detected on every
// plan regardless of the setting (see the Resolution field doc), so a caller
// checking whether the toggle actually took effect can't just test
// Resolution != "" -- it has to confirm the suffix landed on DestRadix too.
func (pl Plan) HasResolutionSuffix() bool {
	return pl.Resolution != "" && strings.HasSuffix(pl.DestRadix, resolutionSuffixSep+pl.Resolution)
}

// IsEpisodeRange reports whether this plan covers a multi-episode file (e.g.
// "S01E08-E09") rather than a single episode.
func (pl Plan) IsEpisodeRange() bool {
	return pl.EpisodeEnd > 0
}

// IsDatedEpisode reports whether this plan identifies its episode by air
// date (the daily/talk-show convention) rather than a season/episode number.
func (pl Plan) IsDatedEpisode() bool {
	return pl.EpisodeDate != ""
}

// EpisodeLabel formats Season/Episode for display, folding in EpisodeEnd
// and EpisodePart independently of each other rather than picking one --
// the two are set by construction as mutually exclusive today, but a
// display helper that assumes so silently drops one if that ever changes.
func (pl Plan) EpisodeLabel() string {
	label := fmt.Sprintf("%d/%d%s", pl.Season, pl.Episode, pl.EpisodePart)
	if pl.IsEpisodeRange() {
		label += fmt.Sprintf("-%d", pl.EpisodeEnd)
	}
	return label
}

// Result reports the outcome of applying a plan.
type Result struct {
	Plan    Plan
	Applied bool

	// Handled indicates the processor intentionally handled the item without producing a library move
	// (e.g., ignored unsupported items, inputs with no main media, etc.).
	Handled bool
	Reason  string

	// NeedsReview marks a skip that left a file in place awaiting a human
	// decision -- an untagged-release review hold, an ambiguous show folder,
	// or an unparseable filename -- as distinct from a benign duplicate skip
	// where the file's content is already safely in the library. Only
	// meaningful when Applied is false.
	NeedsReview bool

	// FolderNeedsReview reports that the source folder was kept for a human to
	// inspect. It is about the folder, not this file, so it can accompany an
	// applied result, and at most one result per input folder sets it.
	FolderNeedsReview bool

	// Unfinished marks a file left in place because it, or other media in its
	// folder, may still be being written.
	Unfinished bool

	// WaitingOn lists the files that made this result Unfinished. Its input is
	// worth trying again once StillUnfinished is false for all of them.
	WaitingOn []string

	// Repeat marks an Unfinished result for an input already reported by this
	// processor, so callers can avoid printing it again.
	Repeat bool
}

// PlanIssue captures a skipped path and the associated error.
type PlanIssue struct {
	Path string
	Err  error
}

// PartialPlanError indicates that some items were skipped but planning succeeded for others.
type PartialPlanError struct {
	Issues []PlanIssue
}

func (e *PartialPlanError) Error() string {
	return fmt.Sprintf("partial plan: %d item(s) skipped", len(e.Issues))
}

// ParseShowError indicates a failure to parse show info from names.
type ParseShowError struct {
	BaseName string
	FileName string
}

func (e *ParseShowError) Error() string {
	return fmt.Sprintf("failed to parse show info from %q or %q", e.BaseName, e.FileName)
}

// ParseMovieError indicates a failure to parse movie info from names.
type ParseMovieError struct {
	BaseName string
	FileName string
}

func (e *ParseMovieError) Error() string {
	return fmt.Sprintf("failed to parse movie info from %q or %q", e.BaseName, e.FileName)
}

// SortError records a path excluded from SortCandidates because its filename
// could not be parsed as a recognizable media title.
type SortError struct {
	Path string
	Err  error
}

// Candidate is a drop-folder entry handed to SortCandidates. IsDir is the
// caller's already-known directory fact, so SortCandidates never has to infer
// it from the name (dotted release-folder names have "extensions").
type Candidate struct {
	Path  string
	IsDir bool
}

// Processor is the core media decision+execution engine.
// Plan should be deterministic and side-effect free except for filesystem reads (stat/list).
// Apply performs the actual filesystem modifications (moves, logging events).
// Process delivers each result via req.OnResult as it is produced; the return value is an error only.
type Processor interface {
	Plan(ctx context.Context, req Request) ([]Plan, error)
	Apply(ctx context.Context, plans []Plan) ([]Result, error)
	Process(ctx context.Context, req Request) error
	SortCandidates(ctx context.Context, candidates []Candidate) ([]string, []SortError, error)
	CountMainMedia(ctx context.Context, path string) (int, error)
}

// Transferer moves a file from src -> dst.
// Implementations should try rename first and fall back to copy+atomic finalize on cross-filesystem.
type Transferer interface {
	Move(ctx context.Context, src, dst string) error
}

// MetadataTagger produces a retitled remux of a media file.
//
// WriteTitleToFile remuxes src into a fresh sibling temp file (same
// directory, same filesystem) with its embedded container "title" tag set to
// title, and returns that temp file's path. src itself is never modified; on
// any failure the temp file is removed and "" is returned, and on success
// the caller owns the returned path and must move or remove it.
//
// Keeping the retitled bytes in a separate file -- rather than rewriting src
// in place -- is what lets Apply move that file into the library as a single
// step: a destination claimed by another process mid-remux downgrades to a
// duplicate skip with the drop-folder original still byte-for-byte
// untouched.
type MetadataTagger interface {
	WriteTitleToFile(ctx context.Context, src, title string) (tmpPath string, err error)
}

// Config contains the processor-relevant configuration.
// This is a "resolved" config: paths should be absolute and validated.
type Config struct {
	DropFolder string

	MoviesDir string
	ShowsDir  string

	MainMediaExtensions      []string // includes leading dots
	AssociatedFileExtensions []string // includes leading dots

	// Naming: patterns used to strip junk tags from release names.
	// These are regex patterns expressed as strings (ideally compiled once during processor init).
	MediaTagBlacklist []string

	// ResolutionAware, when true, appends a detected release resolution to the
	// sorted filename radix as a " - <res>" suffix (e.g. "Movie (2020) - 1080p").
	// Off by default; see naming.resolution_aware.
	ResolutionAware bool

	// PreserveEpisodeTitles, when true, keeps an already-clean episode title
	// trailing the season/episode token in a show's source filename instead
	// of discarding it. Off by default; see naming.preserve_episode_titles.
	PreserveEpisodeTitles bool

	// MinSourceAge is how long main media must have gone unmodified before
	// Apply will move it, or anything else from the same folder. Zero disables
	// the check.
	MinSourceAge time.Duration
}

// NoMainMediaFoundError wraps ErrNoMainMediaFound and carries depth context.
type NoMainMediaFoundError struct {
	Path     string
	MaxDepth int
	DepthHit bool
}

func (e *NoMainMediaFoundError) Error() string {
	return ErrNoMainMediaFound.Error()
}

func (e *NoMainMediaFoundError) Unwrap() error {
	return ErrNoMainMediaFound
}

// DestinationUnavailableError indicates an operation against a destination
// directory failed because the destination filesystem itself is the problem
// (full, read-only, disconnected, or permission denied) rather than an ordinary
// one-off failure. It can surface from either Plan (e.g. resolveShowFolder
// listing an inaccessible ShowsDir) or Apply (creating a destination
// directory, or moving a main or associated file). Category identifies which
// destination (Movies or Shows) is affected so callers can pause further
// writes to just that destination rather than the whole pipeline.
type DestinationUnavailableError struct {
	Category Category
	Err      error
}

func (e *DestinationUnavailableError) Error() string {
	return fmt.Sprintf("destination unavailable for %s: %v", e.Category, e.Err)
}

func (e *DestinationUnavailableError) Unwrap() error {
	return e.Err
}

// Sentinel errors used by Plan() so higher layers (worker/watch) can decide what to do.
var (
	// ErrNotMedia indicates the input is not a recognized main media type.
	ErrNotMedia = errors.New("not a main media file")

	// ErrNoMainMediaFound indicates a directory input did not contain a recognized main media file.
	ErrNoMainMediaFound = errors.New("no main media found in directory")

	// ErrInputMissing indicates the input path was removed before processing.
	ErrInputMissing = errors.New("input path no longer exists")

	// ErrUncategorized indicates the processor could not determine Movies vs Shows.
	ErrUncategorized = errors.New("unable to categorize media")

	// ErrAmbiguousShow indicates multiple possible show folders matched with no clear choice.
	ErrAmbiguousShow = errors.New("ambiguous show folder match")
)

// IsSuppressedResult reports whether r is an expected non-event that callers should
// silently ignore rather than surface as a SKIPPED item. Covers inputs that are not
// media files, directories with no media, and inputs that disappeared before processing.
func IsSuppressedResult(r Result) bool {
	return r.Reason == ErrNotMedia.Error() ||
		r.Reason == ErrNoMainMediaFound.Error() ||
		r.Reason == ErrInputMissing.Error()
}
