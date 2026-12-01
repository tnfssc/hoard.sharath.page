package db

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// A Go thread that exits (a goroutine ending while locked with
// runtime.LockOSThread, which is how edge.launch retires the Landlock thread
// whenever edge-runtime exits) must not crash the process after tursogo's
// native library is loaded. With purego < v0.11 and cgo enabled (the default
// for `go build`), it segfaulted: every e2e run died on SIGTERM, and any
// edge-runtime restart would take hoard down. The scenario runs in a child
// process so a crash fails this test instead of the whole package.
func TestThreadExitAfterTurso(t *testing.T) {
	if dir := os.Getenv("HOARD_THREAD_EXIT_DIR"); dir != "" {
		threadExitChild(t, dir)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestThreadExitAfterTurso$", "-test.count=1")
	cmd.Env = append(os.Environ(), "HOARD_THREAD_EXIT_DIR="+t.TempDir())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child process: %v\n%s", err, out)
	}
}

func threadExitChild(t *testing.T, dir string) {
	// Threads locked before the native library is loaded, released after.
	release := make(chan struct{})
	var ready, exited sync.WaitGroup
	for range 4 {
		ready.Add(1)
		exited.Add(1)
		go func() {
			defer exited.Done()
			runtime.LockOSThread() // never unlocked: the thread exits with the goroutine
			ready.Done()
			<-release
		}()
	}
	ready.Wait()

	ctx := context.Background()
	db, err := Open(ctx, DriverTurso, "file:"+filepath.Join(dir, "hoard.db"), dir)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 20 {
				var n int
				if err := db.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
	close(release)
	exited.Wait()
	// Threads that did run turso calls, locked and retired one by one.
	for range 8 {
		done := make(chan struct{})
		go func() {
			runtime.LockOSThread()
			var n int
			_ = db.QueryRowContext(ctx, `SELECT 1`).Scan(&n)
			close(done)
		}()
		<-done
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// Thread teardown happens after the goroutine is gone; give it time.
	time.Sleep(300 * time.Millisecond)
}
