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

package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestMask(t *testing.T) {
	if got := Mask("fetch https://bob:s3cret@example.com/x.git"); got != "fetch https://***@example.com/x.git" {
		t.Fatal(got)
	}
}

func TestLinesAndExitCode(t *testing.T) {
	var lines []string
	var out bytes.Buffer
	res, err := Run(context.Background(), Options{Out: &out, OnLine: func(l string) { lines = append(lines, l) }}, "sh", "-c", `printf 'a\rb\nc\n'; exit 3`)
	if err == nil || res.ExitCode != 3 {
		t.Fatalf("exit: %v %+v", err, res)
	}
	if strings.Join(lines, ",") != "a,b,c" || !strings.Contains(res.Tail, "c") {
		t.Fatalf("lines %v tail %q", lines, res.Tail)
	}
}

func TestTTYAndTimeout(t *testing.T) {
	var got []string
	_, err := Run(context.Background(), Options{TTY: true, Out: &bytes.Buffer{}, OnLine: func(l string) { got = append(got, l) }}, "sh", "-c", `[ -t 1 ] && echo tty`)
	if err != nil || len(got) == 0 || got[0] != "tty" {
		t.Fatalf("pty: %v %v", err, got)
	}
	start := time.Now()
	_, err = Run(context.Background(), Options{Timeout: 200 * time.Millisecond, Grace: 100 * time.Millisecond, Out: &bytes.Buffer{}}, "sh", "-c", "sleep 30")
	if !errors.Is(err, ErrTimeout) || time.Since(start) > 10*time.Second {
		t.Fatalf("timeout: %v after %s", err, time.Since(start))
	}
}

// TestTTYKeepsTheLastOutput: the command has exited before its output is read.
func TestTTYKeepsTheLastOutput(t *testing.T) {
	for i := range 20 {
		var last string
		slow := func(l string) {
			if last == "" {
				time.Sleep(20 * time.Millisecond)
			}
			if l != "" {
				last = l
			}
		}
		if _, err := Run(context.Background(), Options{TTY: true, Out: &bytes.Buffer{}, OnLine: slow}, "sh", "-c", "seq 1 300; echo end"); err != nil || last != "end" {
			t.Fatalf("run %d: last line %q, %v", i, last, err)
		}
	}
}

// eachWay runs a script with a pipe, with a terminal and with Output.
func eachWay(t *testing.T, fn func(t *testing.T, run func(ctx context.Context, script string) error)) {
	opts := func(tty bool) Options { return Options{TTY: tty, Grace: 300 * time.Millisecond, Out: &bytes.Buffer{}} }
	for name, run := range map[string]func(ctx context.Context, script string) error{
		"pipe": func(ctx context.Context, script string) error {
			_, err := Run(ctx, opts(false), "sh", "-c", script)
			return err
		},
		"terminal": func(ctx context.Context, script string) error {
			_, err := Run(ctx, opts(true), "sh", "-c", script)
			return err
		},
		"output": func(ctx context.Context, script string) error {
			_, err := Output(ctx, opts(false), "", "sh", "-c", script)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) { fn(t, run) })
	}
}

// TestStopEndsTheWholeGroup: a child that outlives its parent and ignores TERM is killed too.
func TestStopEndsTheWholeGroup(t *testing.T) {
	eachWay(t, func(t *testing.T, run func(context.Context, string) error) {
		file := filepath.Join(t.TempDir(), "pid")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			for {
				if b, _ := os.ReadFile(file); strings.HasSuffix(string(b), "\n") {
					cancel()
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
		start := time.Now()
		err := run(ctx, fmt.Sprintf(`sh -c 'trap "" TERM HUP; echo $$ >%s; while :; do sleep 0.1; done' & wait`, file))
		if d := time.Since(start); !errors.Is(err, context.Canceled) || d > 4*time.Second {
			t.Fatalf("%v after %s", err, d)
		}
		b, _ := os.ReadFile(file)
		pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		if stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil && !strings.Contains(string(stat), ") Z ") {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("child %d still runs", pid)
		}
	})
}

// TestProcessOutsideTheGroupDoesNotBlock: a background process that keeps the output open delays the end only shortly.
func TestProcessOutsideTheGroupDoesNotBlock(t *testing.T) {
	eachWay(t, func(t *testing.T, run func(context.Context, string) error) {
		start := time.Now()
		if err := run(context.Background(), "setsid sleep 20 & sleep 0.2"); err != nil || time.Since(start) > 12*time.Second {
			t.Fatalf("%v after %s", err, time.Since(start))
		}
	})
}

func TestChildEnvDropsControllerVariables(t *testing.T) {
	t.Setenv("SM_CONTROLLER_TOKEN", "secret-token")
	t.Setenv("SM_CONTROLLER_URL", "https://controller")
	t.Setenv("SM_MIRROR", "aosp")
	var out bytes.Buffer
	if _, err := Run(context.Background(), Options{Out: &out, Env: []string{"EXTRA=1"}}, "sh", "-c", `echo "${SM_CONTROLLER_TOKEN:-unset} ${SM_CONTROLLER_URL:-unset} ${SM_MIRROR} ${EXTRA}"`); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "unset unset aosp 1") {
		t.Fatalf("child environment: %q", out.String())
	}
	for _, e := range ChildEnv() {
		if strings.HasPrefix(e, "SM_CONTROLLER_") {
			t.Fatalf("ChildEnv kept %s", e)
		}
	}
}
