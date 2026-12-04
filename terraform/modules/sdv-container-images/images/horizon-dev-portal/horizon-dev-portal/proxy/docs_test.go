// Copyright (c) 2026 Accenture, All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func docsFixture() fstest.MapFS {
	return fstest.MapFS{
		"bundled-docs/manifest.json":                   {Data: []byte(`{"files":["docs/guide.md"]}`)},
		"bundled-docs/docs/guide.md":                   {Data: []byte("# Guide\n")},
		"bundled-docs/docs/notes.txt":                  {Data: []byte("not served")},
		"docs-images/shot.png":                         {Data: []byte("png")},
		"docs-images/diagram.svg":                      {Data: []byte("<svg/>")},
		"docs-images/architecture/images/overview.jpg": {Data: []byte("jpg")},
		"docs-images/readme.txt":                       {Data: []byte("not served")},
		"index.html":                                   {Data: []byte("<html></html>")},
	}
}

func docsGet(t *testing.T, mux *http.ServeMux, target, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestDocsRoutes(t *testing.T) {
	v := &stubVerifier{}
	mux := http.NewServeMux()
	registerDocsRoutes(mux, docsFixture(), v)

	t.Run("requires token", func(t *testing.T) {
		if rec := docsGet(t, mux, "/api/docs/v1/files/manifest.json", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("missing token status %d", rec.Code)
		}
		v.err = errors.New("bad signature")
		defer func() { v.err = nil }()
		if rec := docsGet(t, mux, "/api/docs/v1/images/shot.png", "nope"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("bad token status %d", rec.Code)
		}
	})

	t.Run("serves files", func(t *testing.T) {
		cases := []struct {
			target, body, contentType string
		}{
			{"/api/docs/v1/files/manifest.json", `{"files":["docs/guide.md"]}`, "application/json; charset=utf-8"},
			{"/api/docs/v1/files/docs/guide.md", "# Guide\n", "text/markdown; charset=utf-8"},
			{"/api/docs/v1/images/shot.png", "png", "image/png"},
			{"/api/docs/v1/images/diagram.svg", "<svg/>", "image/svg+xml"},
			{"/api/docs/v1/images/architecture/images/overview.jpg", "jpg", "image/jpeg"},
		}
		for _, c := range cases {
			rec := docsGet(t, mux, c.target, "good")
			if rec.Code != http.StatusOK || rec.Body.String() != c.body {
				t.Fatalf("%s status %d body %q", c.target, rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Content-Type") != c.contentType || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatalf("%s headers %#v", c.target, rec.Header())
			}
		}
		if csp := docsGet(t, mux, "/api/docs/v1/images/diagram.svg", "good").Header().Get("Content-Security-Policy"); csp == "" {
			t.Fatal("svg served without content security policy")
		}
	})

	t.Run("rejects other paths", func(t *testing.T) {
		for _, target := range []string{
			"/api/docs/v1/files/docs/notes.txt",
			"/api/docs/v1/files/docs/missing.md",
			"/api/docs/v1/files/docs/../manifest.json",
			"/api/docs/v1/files/docs/%2e%2e/manifest.json",
			"/api/docs/v1/files/docs//guide.md",
			"/api/docs/v1/files/./docs/guide.md",
			"/api/docs/v1/images/readme.txt",
			"/api/docs/v1/images/%2e%2e/index.html",
		} {
			// ServeMux redirects non-clean paths to their clean form, which is again behind requireBearer.
			rec := docsGet(t, mux, target, "good")
			switch rec.Code {
			case http.StatusNotFound:
			case http.StatusMovedPermanently, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
				if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/api/docs/v1/") || strings.Contains(loc, "..") {
					t.Fatalf("%s redirected to %q", target, loc)
				}
			default:
				t.Fatalf("%s status %d", target, rec.Code)
			}
		}
	})
}

func TestCleanDocsPath(t *testing.T) {
	for _, p := range []string{"", "/docs/a.md", "docs/../a.md", "..", "docs/./a.md", "docs//a.md", "docs\\a.md", "docs/"} {
		if _, ok := cleanDocsPath(p); ok {
			t.Fatalf("accepted %q", p)
		}
	}
	if got, ok := cleanDocsPath("docs/guides/README.md"); !ok || got != "docs/guides/README.md" {
		t.Fatalf("rejected valid path: %q %v", got, ok)
	}
}

func TestSpaHandlerHidesDocs(t *testing.T) {
	h := spaHandler("")
	for _, target := range []string{
		"/bundled-docs/manifest.json",
		"/bundled-docs/docs/deployment_guide.md",
		"/docs-images/shot.png",
		"/docs-images",
		"/assets/../bundled-docs/manifest.json",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s status %d", target, rec.Code)
		}
	}
}

func TestDocsRepoConfig(t *testing.T) {
	accepted := []struct{ name, url, ref, wantURL, wantRef string }{
		{"unset", "", "", "", ""},
		{"blank", "  ", "  ", "", ""},
		{"plain", "https://github.com/acme/horizon-sdv", "main", "https://github.com/acme/horizon-sdv", "main"},
		{"trims, drops .git and trailing slash", " https://github.com/acme/horizon-sdv.git/ ", " rel/5.0.9 ", "https://github.com/acme/horizon-sdv", "rel/5.0.9"},
		{"slash in branch is kept", "https://github.com/acme/horizon-sdv", "feature/TAA-1782-docs", "https://github.com/acme/horizon-sdv", "feature/TAA-1782-docs"},
		{"upper case scheme", "HTTPS://github.com/acme/horizon-sdv", "main", "https://github.com/acme/horizon-sdv", "main"},
		{"port and nested path", "https://gitlab.example:8443/group/sub/horizon-sdv", "main", "https://gitlab.example:8443/group/sub/horizon-sdv", "main"},
		{"dots inside a name", "https://github.com/acme/horizon-sdv", "HORIZON_RELEASE_5.0.9", "https://github.com/acme/horizon-sdv", "HORIZON_RELEASE_5.0.9"},
	}
	for _, tc := range accepted {
		t.Run(tc.name, func(t *testing.T) {
			gotURL, gotRef, err := docsRepoConfig(tc.url, tc.ref)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotURL != tc.wantURL || gotRef != tc.wantRef {
				t.Fatalf("got (%q, %q), want (%q, %q)", gotURL, gotRef, tc.wantURL, tc.wantRef)
			}
		})
	}

	refused := []struct{ name, url, ref string }{
		{"http", "http://github.com/acme/horizon-sdv", "main"},
		{"ssh", "ssh://git@github.com/acme/horizon-sdv", "main"},
		{"scp style", "git@github.com:acme/horizon-sdv.git", "main"},
		{"file", "file:///srv/horizon-sdv", "main"},
		{"javascript", "javascript:alert(1)", "main"},
		{"no scheme", "github.com/acme/horizon-sdv", "main"},
		{"no host", "https:///acme/horizon-sdv", "main"},
		{"backslash in url", `https://github.com\acme\horizon-sdv`, "main"},
		{"space in url", "https://github.com/acme/my repo", "main"},
		{"control character in url", "https://github.com/acme/horizon-sdv\x01", "main"},
		{"credentials", "https://user:secret@github.com/acme/horizon-sdv", "main"},
		{"user only", "https://token@github.com/acme/horizon-sdv", "main"},
		{"query", "https://github.com/acme/horizon-sdv?x=1", "main"},
		{"fragment", "https://github.com/acme/horizon-sdv#frag", "main"},
		{"dot dot in url path", "https://github.com/acme/../horizon-sdv", "main"},
		{"url without branch", "https://github.com/acme/horizon-sdv", ""},
		{"branch without url", "", "main"},
		{"dot dot branch", "https://github.com/acme/horizon-sdv", "feature/../main"},
		{"only dot dot", "https://github.com/acme/horizon-sdv", ".."},
		{"dot dot inside a name", "https://github.com/acme/horizon-sdv", "a..b"},
		{"leading slash", "https://github.com/acme/horizon-sdv", "/main"},
		{"trailing slash", "https://github.com/acme/horizon-sdv", "main/"},
		{"empty segment", "https://github.com/acme/horizon-sdv", "feature//x"},
		{"dot segment", "https://github.com/acme/horizon-sdv", "feature/./x"},
		{"backslash", "https://github.com/acme/horizon-sdv", `feature\x`},
		{"space", "https://github.com/acme/horizon-sdv", "my branch"},
		{"control character", "https://github.com/acme/horizon-sdv", "main\x00"},
	}
	for _, tc := range refused {
		t.Run("refuses "+tc.name, func(t *testing.T) {
			gotURL, gotRef, err := docsRepoConfig(tc.url, tc.ref)
			if err == nil {
				t.Fatalf("expected an error, got (%q, %q)", gotURL, gotRef)
			}
			if gotURL != "" || gotRef != "" {
				t.Fatalf("refused values must not be returned, got (%q, %q)", gotURL, gotRef)
			}
			// The error is logged, so it must not echo credentials from the URL.
			if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "token@") {
				t.Fatalf("error leaks the URL: %v", err)
			}
		})
	}
}

func TestDocsRepoFromEnv(t *testing.T) {
	t.Run("valid", func(t *testing.T) {
		t.Setenv("SCM_REPO_URL", "https://github.com/acme/horizon-sdv.git")
		t.Setenv("SCM_REPO_BRANCH", "feature/x")
		repo, ref := docsRepoFromEnv()
		if repo != "https://github.com/acme/horizon-sdv" || ref != "feature/x" {
			t.Fatalf("got (%q, %q)", repo, ref)
		}
	})
	t.Run("unset", func(t *testing.T) {
		t.Setenv("SCM_REPO_URL", "")
		t.Setenv("SCM_REPO_BRANCH", "")
		if repo, ref := docsRepoFromEnv(); repo != "" || ref != "" {
			t.Fatalf("got (%q, %q)", repo, ref)
		}
	})
	t.Run("refused values are not published, not even the valid half", func(t *testing.T) {
		t.Setenv("SCM_REPO_URL", "https://github.com/acme/horizon-sdv")
		t.Setenv("SCM_REPO_BRANCH", "a/../b")
		if repo, ref := docsRepoFromEnv(); repo != "" || ref != "" {
			t.Fatalf("got (%q, %q)", repo, ref)
		}
		t.Setenv("SCM_REPO_URL", "http://github.com/acme/horizon-sdv")
		t.Setenv("SCM_REPO_BRANCH", "main")
		if repo, ref := docsRepoFromEnv(); repo != "" || ref != "" {
			t.Fatalf("got (%q, %q)", repo, ref)
		}
	})
}
