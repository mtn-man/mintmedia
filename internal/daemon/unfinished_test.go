package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRetryUnfinished(t *testing.T) {
	t.Parallel()

	file := filepath.Join(t.TempDir(), "episode.mkv")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	d := &Daemon{SettleDuration: time.Minute}
	key := d.inFlight.Key(file)
	queue := make(chan workItem, 1)
	pending := map[string]unfinishedItem{key: {path: file, files: []string{file}}}

	d.retryUnfinished(context.Background(), queue, pending)
	if len(queue) != 0 || len(pending) != 1 {
		t.Fatalf("recent file: queued %d, pending %d, want it held", len(queue), len(pending))
	}

	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	d.inFlight.TryMark(key)
	d.retryUnfinished(context.Background(), queue, pending)
	if len(queue) != 0 || len(pending) != 1 {
		t.Fatalf("in flight: queued %d, pending %d, want it held", len(queue), len(pending))
	}

	d.inFlight.Clear(key)
	d.retryUnfinished(context.Background(), queue, pending)
	if len(queue) != 1 || len(pending) != 0 {
		t.Fatalf("quiet file: queued %d, pending %d, want it dispatched", len(queue), len(pending))
	}

	// An aria2 control file blocks for as long as it exists, however old.
	d.inFlight.Clear(key)
	marker := file + ".aria2"
	if err := os.WriteFile(marker, []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.Chtimes(marker, old, old); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	pending[key] = unfinishedItem{path: file, files: []string{file, marker}}
	d.retryUnfinished(context.Background(), queue, pending)
	if len(queue) != 1 || len(pending) != 1 {
		t.Fatalf("marker present: queued %d, pending %d, want it held", len(queue), len(pending))
	}

	<-queue
	if err := os.Remove(marker); err != nil {
		t.Fatalf("remove: %v", err)
	}
	d.retryUnfinished(context.Background(), queue, pending)
	if len(queue) != 1 || len(pending) != 0 {
		t.Fatalf("marker gone: queued %d, pending %d, want it dispatched", len(queue), len(pending))
	}

	d.inFlight.Clear(key)
	pending[key] = unfinishedItem{path: file + ".gone"}
	d.retryUnfinished(context.Background(), queue, pending)
	if len(queue) != 1 || len(pending) != 0 {
		t.Fatalf("missing input: queued %d, pending %d, want it forgotten", len(queue), len(pending))
	}
}
