//go:build linux || darwin

package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/koltyakov/quant/internal/index"
	"github.com/koltyakov/quant/internal/watch"
	"golang.org/x/sys/unix"
)

func TestIndexerSkipsNamedPipeWithoutWriter(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "stream.log")
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := index.NewStore(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	idx := revisionIndexer(t, root, store, nil)
	ctx := t.Context()
	idx.HandleWatchEvent(ctx, watch.Event{Path: path, Op: watch.Create})
	if len(idx.live.Jobs) != 0 {
		t.Error("watch event queued a FIFO")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if report, err := idx.InitialSyncWithReport(ctx); err != nil || report.HadIndexFailures {
			t.Errorf("scan: %+v, %v", report, err)
		}
		if action, err := idx.IndexFile(ctx, path, time.Now()); err != nil || action != IndexNoop {
			t.Errorf("direct sync: %s, %v", action, err)
		}
		_, _, _, cleanup, err := snapshotSource(ctx, path)
		cleanup()
		if err == nil {
			t.Error("snapshot accepted a FIFO")
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		// Unblock a regressed reader so it can finish before test cleanup.
		fd, err := unix.Open(path, unix.O_RDWR|unix.O_NONBLOCK, 0)
		if err != nil {
			t.Fatal(err)
		}
		<-done
		_ = unix.Close(fd)
		t.Fatal("indexing waited for a FIFO writer")
	}
}
