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
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	horizon "github.com/horizon-sdv/horizon/internal"
)

// runMirror runs "horizon mirror ARGS" against a fake Horizon API and returns "METHOD path body" of its requests.
func runMirror(t *testing.T, args ...string) []string {
	t.Helper()
	got, _, err := runMirrorWith(t, `{}`, args...)
	if err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return got
}

// runMirrorWith also sets the answer of the API and returns the output and the error of the command.
func runMirrorWith(t *testing.T, answer string, args ...string) ([]string, string, error) {
	t.Helper()
	dir := t.TempDir()
	for _, k := range []string{"APPDATA", "HOME", "USERPROFILE", "XDG_CONFIG_HOME"} {
		t.Setenv(k, dir)
	}
	for _, k := range []string{"HORIZON_DOMAIN", "KEYCLOAK_REALM", "KEYCLOAK_CLIENT_SECRET", "KEYCLOAK_CLIENT_ID"} {
		t.Setenv(k, "")
	}
	oldAPI, oldDomain := horizon.FlagAPI, horizon.FlagDomain
	t.Cleanup(func() { horizon.FlagAPI, horizon.FlagDomain = oldAPI, oldDomain })
	horizon.FlagAPI, horizon.FlagDomain = "", ""

	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(b)))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	t.Setenv("HORIZON_API_BASE_URL", srv.URL)
	t.Setenv("KEYCLOAK_BASE", srv.URL)
	t.Setenv("HORIZON_ACCESS_TOKEN", "token")

	cmd := NewMirrorCmd()
	cmd.SetArgs(args)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	err := cmd.Execute()
	return got, out.String(), err
}

func TestRunOptionFlags(t *testing.T) {
	const create = `POST /v1/storage-mirror/mirrors `
	for args, want := range map[string]string{
		"sync a":                        `POST /v1/storage-mirror/mirrors/a/sync`,
		"sync a --gc None --timeout 6h": `POST /v1/storage-mirror/mirrors/a/sync {"gc":"None","syncTimeout":"6h"}`,
		"sync a --gc=":                  `POST /v1/storage-mirror/mirrors/a/sync {"gc":""}`,
		"sync a b":                      `POST /v1/storage-mirror/syncs {"all":false,"mirrors":["a","b"]}`,
		"sync a b --timeout 90m":        `POST /v1/storage-mirror/syncs {"all":false,"mirrors":["a","b"],"syncTimeout":"90m"}`,
		"sync --all --gc Auto":          `POST /v1/storage-mirror/syncs {"all":true,"gc":"Auto"}`,
		"sync --all --kind repo":        `POST /v1/storage-mirror/syncs {"all":true,"kinds":["repo"]}`,
		"sync --all --kind repo,git":    `POST /v1/storage-mirror/syncs {"all":true,"kinds":["repo","git"]}`,
		"import a B_c":                  `POST /v1/storage-mirror/import {"mirrors":["a","B_c"]}`,
		"import --all":                  `POST /v1/storage-mirror/import {"all":true}`,
		"batch b1":                      `GET /v1/storage-mirror/syncs/b1`,
		"create k --kind git --url https://e.com/k.git --sync-timeout 8h --gc Aggressive --timeout 6h": create +
			`{"firstRunSyncTimeout":"6h","gc":"Aggressive","git":{"url":"https://e.com/k.git"},"kind":"git","name":"k","syncTimeout":"8h"}`,
	} {
		got := runMirror(t, strings.Fields(args)...)
		if len(got) != 1 || got[0] != want {
			t.Errorf("%s:\n got %q\nwant %q", args, got, want)
		}
	}
	if got := runMirror(t, "create", "k", "--kind", "git", "--url", "https://e.com/k.git"); len(got) != 1 ||
		strings.Contains(got[0], `"gc"`) || strings.Contains(got[0], "firstRunSyncTimeout") {
		t.Errorf("create without options: %q", got)
	}
}

func TestSyncKindNeedsAll(t *testing.T) {
	if got, _, err := runMirrorWith(t, `{}`, "sync", "a", "--kind", "repo"); err == nil || len(got) != 0 {
		t.Fatalf("error %v, requests %q", err, got)
	}
}

func TestImportNeedsSelection(t *testing.T) {
	for _, args := range [][]string{{"import"}, {"import", "a", "--all"}} {
		if got, _, err := runMirrorWith(t, `{}`, args...); err == nil || len(got) != 0 {
			t.Errorf("%v: error %v, requests %q", args, err, got)
		}
	}
}

func TestVolumeRecreate(t *testing.T) {
	got, out, err := runMirrorWith(t, `{"instance":"a&b","status":"recreating"}`, "volume", "recreate", "--confirm", "a&b")
	if err != nil || len(got) != 1 || got[0] != "POST /v1/storage-mirror/volume/recreate?confirm=a%26b" || !strings.HasPrefix(out, "volume a&b: recreate requested") {
		t.Fatalf("%v %q %q", err, got, out)
	}
	if got, _, err := runMirrorWith(t, `{}`, "volume", "recreate"); err == nil || len(got) != 0 {
		t.Fatalf("without --confirm: error %v, requests %q", err, got)
	}
	if got := runMirror(t, "volume"); len(got) != 1 || got[0] != "GET /v1/storage-mirror/volume" {
		t.Fatalf("volume: %q", got)
	}
}

func TestBatchOutput(t *testing.T) {
	const answer = `{"batchId":"b1","requestedAt":"2026-12-22T02:00:00Z",` +
		`"aggregate":{"state":"failed","total":3,"running":0,"succeeded":1,"failed":2,"missing":1},"mirrors":[` +
		`{"name":"aosp","requestId":"r1","runId":"sync-1","phase":"Succeeded","result":"succeeded"},` +
		`{"name":"kernel","phase":"Refused","result":"failed","message":"mirror is suspended"}]}`
	const want = `batch b1 (2026-12-22T02:00:00Z): failed, 3 mirrors: 0 running, 1 succeeded, 2 failed (1 not found: unknown name, deleted or not recorded)
NAME    PHASE      RUN     REQUEST  MESSAGE
aosp    Succeeded  sync-1  r1       
kernel  Refused                     mirror is suspended
`
	if _, out, err := runMirrorWith(t, answer, "batch", "b1"); err != nil || out != want {
		t.Fatalf("%v\n%s\nwant\n%s", err, out, want)
	}
}
