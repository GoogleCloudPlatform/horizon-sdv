// Copyright (c) 2026 Accenture, All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//         http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package mirror

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"storage-mirror-sync/internal/catalog"
	"storage-mirror-sync/internal/progress"
	"storage-mirror-sync/internal/report"
	"storage-mirror-sync/internal/runner"
)

// TestHoldLockHelper is not a test: holdLock runs it in another process. It keeps the lock until stdin is closed.
func TestHoldLockHelper(t *testing.T) {
	path := os.Getenv("HOLD_LOCK")
	if path == "" {
		t.Skip("helper process")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o664)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	fmt.Println("locked")
	_, _ = io.Copy(io.Discard, os.Stdin)
	f.Close()
}

// holdLock locks the catalog from another process and returns the function that releases it.
func holdLock(t *testing.T, c *Config) func() {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHoldLockHelper$")
	cmd.Env = append(os.Environ(), "HOLD_LOCK="+filepath.Join(c.Root(), ".storage-mirror", "catalog.lock"))
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "locked\n" {
		t.Fatalf("helper: %q %v", line, err)
	}
	var once sync.Once
	release := func() { once.Do(func() { in.Close(); _ = cmd.Wait() }) }
	t.Cleanup(release)
	return release
}

// cancelSetup is a repo mirror that was synced before.
func cancelSetup(t *testing.T) Config {
	t.Helper()
	c := baseConfig(t)
	c.Kind, c.SyncJobs, c.RunID = "repo", 1, "run-1"
	if err := os.MkdirAll(filepath.Join(c.Path(), ".repo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Catalog().Update(context.Background(), func(d *catalog.Doc) error {
		d.Set("m", "name", "m", "type", "repo", "status", "ready", lastRunKey, "run-0")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return c
}

func lockFile(t *testing.T, c Config) string {
	t.Helper()
	p := filepath.Join(c.Path(), "packed-refs.lock")
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func status(t *testing.T, c Config) string {
	t.Helper()
	d, _, err := c.Catalog().Read()
	if err != nil {
		t.Fatal(err)
	}
	return d.Get("m", "status")
}

// TestSignalDuringFetch stops a real child process. The status must reach the controller before the walk that removes
// the lock files, which can take longer than the pod has left.
func TestSignalDuringFetch(t *testing.T) {
	c := cancelSetup(t)
	bin := t.TempDir()
	started := filepath.Join(bin, "started")
	if err := os.WriteFile(filepath.Join(bin, "repo"), []byte("#!/bin/sh\ntouch '"+started+"'\nexec sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	lock := lockFile(t, c)
	var mu sync.Mutex
	var reported, final string
	lockThere := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			MetadataYaml string
			Progress     progress.Progress
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/internal/v1/catalog" {
			reported = b.MetadataYaml
			lockThere = fileExists(lock)
		} else {
			final = b.Progress.State
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for !fileExists(started) {
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	a := &Agent{Cfg: c, Out: &bytes.Buffer{}, Run: runner.Run, Rep: &report.Reporter{ControllerURL: srv.URL, Token: "t", RunID: "run-1", Mirror: "m", HTTP: srv.Client()}}
	begin := time.Now()
	if err := a.Sync(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("sync: %v", err)
	}
	if d := time.Since(begin); d > 20*time.Second {
		t.Fatalf("took %s", d)
	}
	mu.Lock()
	defer mu.Unlock()
	if status(t, c) != "error" || !strings.Contains(reported, "status: error") || final != progress.StateCancelled {
		t.Fatalf("status %s, final state %s, reported:\n%s", status(t, c), final, reported)
	}
	if !lockThere || fileExists(lock) {
		t.Fatalf("lock file at the report %v, at the end %v", lockThere, fileExists(lock))
	}
}

// TestCancelWhileCatalogIsLocked: the status is written once the other process releases the lock, and the agent gives up
// in time when it does not.
func TestCancelWhileCatalogIsLocked(t *testing.T) {
	old := cancelLockWait
	t.Cleanup(func() { cancelLockWait = old })
	for name, tc := range map[string]struct {
		wait    time.Duration
		release bool
		want    string
	}{
		"released":       {30 * time.Second, true, "error"},
		"never released": {time.Second, false, "syncing"},
	} {
		t.Run(name, func(t *testing.T) {
			cancelLockWait = tc.wait
			c := cancelSetup(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			a := &Agent{Cfg: c, Out: &bytes.Buffer{}, Run: func(ctx context.Context, _ runner.Options, _ string, _ ...string) (runner.Result, error) {
				release := holdLock(t, &c)
				if tc.release {
					time.AfterFunc(time.Second, release)
				}
				cancel()
				return runner.Result{}, ctx.Err()
			}}
			begin := time.Now()
			if err := a.Sync(ctx); !errors.Is(err, context.Canceled) {
				t.Fatalf("sync: %v", err)
			}
			if d := time.Since(begin); d > 15*time.Second {
				t.Fatalf("took %s", d)
			}
			if got := status(t, c); got != tc.want {
				t.Fatalf("status %s, want %s", got, tc.want)
			}
		})
	}
}

// TestCancelEndsWaits: neither the pause between two attempts nor a wait for the catalog lock outlives the signal.
func TestCancelEndsWaits(t *testing.T) {
	old := cancelLockWait
	t.Cleanup(func() { cancelLockWait = old })
	cancelLockWait = time.Second
	t.Run("retry pause", func(t *testing.T) {
		c := cancelSetup(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		calls := 0
		a := &Agent{Cfg: c, Out: &bytes.Buffer{}, Run: func(context.Context, runner.Options, string, ...string) (runner.Result, error) {
			calls++
			time.AfterFunc(200*time.Millisecond, cancel)
			return runner.Result{}, errors.New("exit 1")
		}}
		begin := time.Now()
		err := a.Sync(ctx)
		if d := time.Since(begin); !errors.Is(err, context.Canceled) || d > 10*time.Second || calls != 1 {
			t.Fatalf("%v after %s and %d attempts", err, d, calls)
		}
		if got := status(t, c); got != "error" {
			t.Fatalf("status %s", got)
		}
	})
	t.Run("catalog lock", func(t *testing.T) {
		c := cancelSetup(t)
		holdLock(t, &c)
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		begin := time.Now()
		err := (&Agent{Cfg: c, Out: &bytes.Buffer{}}).Sync(ctx)
		if d := time.Since(begin); err == nil || d > 10*time.Second {
			t.Fatalf("%v after %s", err, d)
		}
	})
}

// TestCancelledRunLeavesNewerRunAlone: Argo starts the next run of the mirror before the stopped one has ended.
func TestCancelledRunLeavesNewerRunAlone(t *testing.T) {
	c := cancelSetup(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var lock string
	a := &Agent{Cfg: c, Out: &bytes.Buffer{}, Run: func(ctx context.Context, _ runner.Options, _ string, _ ...string) (runner.Result, error) {
		cancel()
		if _, err := c.Catalog().Update(context.Background(), func(d *catalog.Doc) error {
			d.Set("m", "status", "syncing", lastRunKey, "run-2")
			return nil
		}); err != nil {
			t.Error(err)
		}
		lock = lockFile(t, c)
		return runner.Result{}, ctx.Err()
	}}
	if err := a.Sync(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("sync: %v", err)
	}
	if got := status(t, c); got != "syncing" || !fileExists(lock) {
		t.Fatalf("status %s, lock file of the newer run left %v", got, fileExists(lock))
	}
}

// TestKilledGitCountsAsCancelled: a git command stopped by the signal returns no context error.
func TestKilledGitCountsAsCancelled(t *testing.T) {
	c := cancelSetup(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a := &Agent{Cfg: c, Out: &bytes.Buffer{}, Tracker: progress.NewTracker("repo", 1, nil)}
	a.before = "run-0"
	a.finish(ctx, errors.New("signal: killed"))
	if p := a.Tracker.Snapshot(); p.State != progress.StateCancelled || status(t, c) != "error" {
		t.Fatalf("state %s, status %s", p.State, status(t, c))
	}
}

// project adds a bare repository to the mirror.
func project(t *testing.T, c Config) string {
	t.Helper()
	p := filepath.Join(c.Path(), "platform", "x.git")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, p, "init", "-q", "--bare")
	return p
}

// TestCancelDuringGC: git gc starts git repack and git pack-objects, which keep the output of git open.
func TestCancelDuringGC(t *testing.T) {
	c := cancelSetup(t)
	c.GC = "aggressive"
	project(t, c)
	bin := t.TempDir()
	started := filepath.Join(bin, "started")
	for name, script := range map[string]string{
		"repo": "#!/bin/sh\n",
		"git":  "#!/bin/sh\nsleep 40 &\necho $! >'" + started + "'\nwait\n",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for !fileExists(started) {
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	begin := time.Now()
	err := (&Agent{Cfg: c, Out: &bytes.Buffer{}}).Sync(ctx)
	if d := time.Since(begin); !errors.Is(err, context.Canceled) || d > 15*time.Second {
		t.Fatalf("%v after %s", err, d)
	}
	if got := status(t, c); got != "error" {
		t.Fatalf("status %s", got)
	}
}

// TestLeftOverGCPid: the pod of the killed run had another host name, so git takes its gc.pid for a gc that runs.
func TestLeftOverGCPid(t *testing.T) {
	old := otherRunWait
	t.Cleanup(func() { otherRunWait = old })
	for name, tc := range map[string]struct {
		wait, other time.Duration
		ok          bool
	}{
		"no other run":     {time.Second, 0, true},
		"other run ends":   {20 * time.Second, time.Second, true},
		"other run active": {time.Second, time.Minute, false},
	} {
		t.Run(name, func(t *testing.T) {
			otherRunWait = tc.wait
			c := cancelSetup(t)
			c.GC = "aggressive"
			pid := filepath.Join(project(t, c), "gc.pid")
			if err := os.WriteFile(pid, []byte("7 another-pod"), 0o644); err != nil {
				t.Fatal(err)
			}
			if tc.other > 0 {
				other := &Agent{Cfg: c, Out: &bytes.Buffer{}}
				release := sync.OnceFunc(other.lockRun(context.Background()))
				time.AfterFunc(tc.other, release)
				t.Cleanup(release)
			}
			a := &Agent{Cfg: c, Out: &bytes.Buffer{}, Run: func(context.Context, runner.Options, string, ...string) (runner.Result, error) {
				return runner.Result{}, nil
			}}
			err := a.Sync(context.Background())
			if tc.ok && (err != nil || fileExists(pid) || status(t, c) != "ready") {
				t.Fatalf("%v, gc.pid %v, status %s", err, fileExists(pid), status(t, c))
			}
			if !tc.ok && (err == nil || !strings.Contains(err.Error(), "gc is already running") || !fileExists(pid)) {
				t.Fatalf("%v, gc.pid %v", err, fileExists(pid))
			}
		})
	}
}

// TestRunIsVisibleToOthers: the lock is held as long as the run lasts, also for a run without gc.
func TestRunIsVisibleToOthers(t *testing.T) {
	c := cancelSetup(t)
	other := &Agent{Cfg: c, Out: &bytes.Buffer{}}
	defer other.lockRun(context.Background())()
	alone := func() bool { return other.waitRunLock(context.Background(), syscall.LOCK_EX, 0) }
	a := &Agent{Cfg: c, Out: &bytes.Buffer{}, Run: func(context.Context, runner.Options, string, ...string) (runner.Result, error) {
		if alone() {
			t.Error("the run holds no lock")
		}
		return runner.Result{}, nil
	}}
	if err := a.Sync(context.Background()); err != nil || !alone() {
		t.Fatalf("%v, lock released %v", err, alone())
	}
}

// TestGCStaysInTheForeground: a gc in the background would escape the cancel.
func TestGCStaysInTheForeground(t *testing.T) {
	a := &Agent{Cfg: baseConfig(t)}
	if err := a.setupCredentials(); err != nil {
		t.Fatal(err)
	}
	if out, err := a.gitQuiet(context.Background(), t.TempDir(), "", "config", "--get", "gc.autoDetach"); err != nil || out != "false\n" {
		t.Fatalf("gc.autoDetach %q %v", out, err)
	}
}
