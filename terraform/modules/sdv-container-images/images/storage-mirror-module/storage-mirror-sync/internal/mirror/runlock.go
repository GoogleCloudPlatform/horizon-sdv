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
	"context"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// otherRunWait bounds the wait for another run on the mirror: a stopped one is killed at the end of its grace period
// (120 s, chart value).
var otherRunWait = 130 * time.Second

// lockRun takes a shared lock on a file of the mirror and returns the function that releases it. The kernel releases it
// when the agent is killed. Two runs can overlap, because Argo gives the mutex of a mirror free as soon as a run is
// stopped; the lock does not prevent that, it only shows it. The file stays when the mirror is deleted.
func (a *Agent) lockRun(ctx context.Context) func() {
	path := filepath.Join(a.Cfg.Root(), ".storage-mirror", "run-"+a.Cfg.Directory+".lock")
	err := os.MkdirAll(filepath.Dir(path), 0o2775)
	var f *os.File
	if err == nil {
		f, err = os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o664)
	}
	if err != nil {
		a.logf("run lock: %v", err)
		return func() {}
	}
	a.active = f
	// Another run has it exclusively only for the moment in which it removes a gc.pid.
	if !a.waitRunLock(ctx, syscall.LOCK_SH, 30*time.Second) {
		a.logf("run lock %s is taken; continuing without it", path)
	}
	return func() {
		a.active = nil
		f.Close()
	}
}

func (a *Agent) waitRunLock(ctx context.Context, how int, wait time.Duration) bool {
	fd := int(a.active.Fd())
	deadline := time.Now().Add(wait)
	for syscall.Flock(fd, how|syscall.LOCK_NB) != nil {
		if how == syscall.LOCK_EX {
			// The failed change to an exclusive lock can have dropped the shared one.
			_ = syscall.Flock(fd, syscall.LOCK_SH|syscall.LOCK_NB)
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
		case <-time.After(500 * time.Millisecond):
		}
	}
	return true
}

// removeStaleGCLock removes the gc.pid that a killed gc left in a repository. Git honours the file of another host for
// 12 hours, and every pod is another host. While another run is active on the mirror the file can be in use: then it
// stays, and git decides.
func (a *Agent) removeStaleGCLock(ctx context.Context, project string) {
	pid := filepath.Join(project, "gc.pid")
	if a.active == nil || !fileExists(pid) && !fileExists(pid+".lock") {
		return
	}
	if !a.waitRunLock(ctx, syscall.LOCK_EX, otherRunWait) {
		a.logf("another run is active on the mirror; %s stays", pid)
		return
	}
	for _, p := range []string{pid, pid + ".lock"} {
		if os.Remove(p) == nil {
			a.logf("removed %s of a killed gc", p)
		}
	}
	_ = syscall.Flock(int(a.active.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
}
