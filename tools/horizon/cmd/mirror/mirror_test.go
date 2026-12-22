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
		got = append(got, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+string(b)))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	t.Setenv("HORIZON_API_BASE_URL", srv.URL)
	t.Setenv("KEYCLOAK_BASE", srv.URL)
	t.Setenv("HORIZON_ACCESS_TOKEN", "token")

	cmd := NewMirrorCmd()
	cmd.SetArgs(args)
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return got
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
		"create k --kind git --url https://e.com/k.git --sync-timeout 8h --gc Aggressive --timeout 30h": create +
			`{"firstRunSyncTimeout":"30h","gc":"Aggressive","git":{"url":"https://e.com/k.git"},"kind":"git","name":"k","syncTimeout":"8h"}`,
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
