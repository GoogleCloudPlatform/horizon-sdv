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

// Package runner runs tools in their own process group with a hard timeout, optionally under a pseudo-terminal
// (repo and git only draw progress on a TTY), and hands every output line to a callback.
package runner

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// ErrTimeout is returned when the hard timeout stopped the command (parity with timeout(1) exit 124).
var ErrTimeout = errors.New("timed out")

const (
	defaultGrace = 30 * time.Second
	// killWait bounds the wait after KILL; a process that waits for the file server cannot end.
	killWait = 5 * time.Second
	// outputWait bounds the wait for the end of the output after the command has exited.
	outputWait = 5 * time.Second
)

// Options configure one command.
type Options struct {
	Dir     string
	Env     []string
	TTY     bool
	Timeout time.Duration
	// Grace between TERM and KILL (30 s in utils.sh cleanup_repo_sync_process_group).
	Grace  time.Duration
	OnLine func(string)
	// Out receives the (masked) output; defaults to os.Stdout.
	Out io.Writer
}

// Result is the outcome of one command.
type Result struct {
	ExitCode int
	// Tail is the last 64 KiB of output (for error detection such as git lock errors).
	Tail string
}

var userinfoRe = regexp.MustCompile(`(https?://)[^/@\s:]+(:[^/@\s]*)?@`)

// Mask removes credentials from URLs in text.
func Mask(s string) string { return userinfoRe.ReplaceAllString(s, "${1}***@") }

// ChildEnv is the environment of a child process: the agent's own without SM_CONTROLLER_* (controller URL, CA file
// and token are for the agent only), plus extra.
func ChildEnv(extra ...string) []string {
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "SM_CONTROLLER_") {
			env = append(env, e)
		}
	}
	return append(env, extra...)
}

// Run executes name with args.
func Run(ctx context.Context, opts Options, name string, args ...string) (Result, error) {
	if opts.Grace == 0 {
		opts.Grace = defaultGrace
	}
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}
	runCtx := ctx
	var cancel context.CancelFunc
	if opts.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}
	cmd := command(opts, name, args...)
	fmt.Fprintf(out, "+ %s %s\n", name, Mask(strings.Join(args, " ")))

	var reader io.ReadCloser
	var written func()
	if opts.TTY {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
		f, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 50, Cols: 250})
		if err != nil {
			return Result{ExitCode: -1}, err
		}
		// The pty package leaves the file in blocking mode, in which Close does not end a Read.
		_ = syscall.SetNonblock(int(f.Fd()), true)
		reader, written = f, func() {}
	} else {
		pr, pw := io.Pipe()
		cmd.Stdout, cmd.Stderr = pw, pw
		if err := cmd.Start(); err != nil {
			return Result{ExitCode: -1}, err
		}
		reader, written = pr, func() { pw.Close() }
	}

	tail := &tailBuffer{max: 64 << 10}
	read := make(chan struct{})
	go func() {
		defer close(read)
		sc := bufio.NewScanner(reader)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		sc.Split(splitCRLF)
		for sc.Scan() {
			line := Mask(sc.Text())
			_, _ = tail.Write([]byte(line + "\n"))
			fmt.Fprintln(out, line)
			if opts.OnLine != nil {
				opts.OnLine(line)
			}
		}
	}()

	code, stopped := waitOrStop(runCtx, cmd, opts.Grace, written)
	res := Result{ExitCode: code}
	timedOut := stopped && errors.Is(runCtx.Err(), context.DeadlineExceeded)
	// The end of the output is still in the terminal when the command has exited. Closing it at once would lose that,
	// but a process that left the group can keep it open.
	select {
	case <-read:
	case <-time.After(outputWait):
	}
	reader.Close()
	<-read
	res.Tail = tail.String()
	if timedOut {
		return res, ErrTimeout
	}
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	if res.ExitCode != 0 {
		return res, fmt.Errorf("%s exited with %d", name, res.ExitCode)
	}
	return res, nil
}

// Output runs a command like Run, without terminal, timeout and log, and returns its stdout.
func Output(ctx context.Context, opts Options, stdin string, name string, args ...string) (string, error) {
	if opts.Grace == 0 {
		opts.Grace = defaultGrace
	}
	cmd := command(opts, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	stdout, stderr := &tailBuffer{}, &tailBuffer{max: 4 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Start(); err != nil {
		return "", err
	}
	code, _ := waitOrStop(ctx, cmd, opts.Grace, func() {})
	if err := ctx.Err(); err != nil {
		return stdout.String(), err
	}
	if code != 0 {
		return stdout.String(), fmt.Errorf("%s exited with %d: %s", name, code, Mask(strings.TrimSpace(stderr.String())))
	}
	return stdout.String(), nil
}

// command prepares a command that leads its own process group.
func command(opts Options, name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Dir = opts.Dir
	cmd.Env = ChildEnv(opts.Env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = outputWait
	return cmd
}

// waitOrStop waits for a started command, or stops its process group when ctx is done. The exit code is -1 when a signal
// ended the command or when it cannot be stopped. exited is called when Wait has returned.
func waitOrStop(ctx context.Context, cmd *exec.Cmd, grace time.Duration, exited func()) (code int, stopped bool) {
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		exited()
		close(done)
	}()
	select {
	case <-done:
		return cmd.ProcessState.ExitCode(), false
	case <-ctx.Done():
	}
	stopGroup(cmd.Process.Pid, grace)
	select {
	case <-done:
		return cmd.ProcessState.ExitCode(), true
	case <-time.After(outputWait + time.Second):
		return -1, true
	}
}

// stopGroup sends TERM to the process group, then KILL when a process of it is still there after grace. The leader can
// end before its children, so it is not enough to wait for the leader.
func stopGroup(pgid int, grace time.Duration) {
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	if groupEnds(pgid, grace) {
		return
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	groupEnds(pgid, killWait)
}

func groupEnds(pgid int, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for groupAlive(pgid) {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
	return true
}

// groupAlive reports whether the group has a process that still runs. Zombies do not count: orphans become children of
// the first process of the container, and the Argo executor collects only one per second.
func groupAlive(pgid int) bool {
	if syscall.Kill(-pgid, 0) != nil {
		return false
	}
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, p := range stats {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		// pid (comm) state ppid pgrp ...; comm can contain spaces and parentheses.
		f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
		if len(f) > 2 && f[0] != "Z" && f[0] != "X" && f[2] == strconv.Itoa(pgid) {
			return true
		}
	}
	return len(stats) == 0
}

func splitCRLF(data []byte, atEOF bool) (int, []byte, error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// tailBuffer keeps the last max bytes, or everything when max is 0.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if t.max > 0 && len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}
