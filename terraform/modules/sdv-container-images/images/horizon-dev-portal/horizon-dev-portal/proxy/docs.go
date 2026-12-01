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
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
)

// Bundled documentation lives in the embedded SPA tree (written there by scripts/bundle-docs.mjs).
// It is only reachable through the authenticated /api/docs routes, never as a static file.
const (
	docsFilesDir  = "bundled-docs"
	docsImagesDir = "docs-images"
)

var docsImageTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".svg":  "image/svg+xml",
	".webp": "image/webp",
}

func isDocsStaticPath(p string) bool {
	return p == docsFilesDir || p == docsImagesDir ||
		strings.HasPrefix(p, docsFilesDir+"/") || strings.HasPrefix(p, docsImagesDir+"/")
}

// cleanDocsPath accepts only already-normalized relative paths, so "..", "." and empty
// segments are rejected instead of being resolved.
func cleanDocsPath(p string) (string, bool) {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") {
		return "", false
	}
	if path.Clean(p) != p {
		return "", false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." {
			return "", false
		}
	}
	return p, true
}

// hasUnsafeDocsChar reports whitespace, control characters and backslashes, which are never valid in
// a repository URL or branch name.
func hasUnsafeDocsChar(s string) bool {
	for _, r := range s {
		if r <= ' ' || r == 0x7f || r == '\\' {
			return true
		}
	}
	return false
}

// validDocsGitRef accepts a branch (or tag) name that is safe to put in a repository link: no "..",
// no empty or "." segments (so a leading, trailing or doubled "/" is out), no whitespace,
// control characters or backslashes. A "/" inside the name, as in "feature/x", is fine.
func validDocsGitRef(ref string) bool {
	if ref == "" || strings.Contains(ref, "..") || hasUnsafeDocsChar(ref) {
		return false
	}
	for _, seg := range strings.Split(ref, "/") {
		if seg == "" || seg == "." {
			return false
		}
	}
	return true
}

// docsRepoConfig validates the repository the guides link to for files that are not bundled
// (the chart's scm_repo_url and scm_repo_branch). Both unset is valid and means "use the
// portal's built-in default". Otherwise both must be set; the URL must be https without
// credentials, query or fragment, and the branch must pass validDocsGitRef. The returned URL has
// no trailing "/" or ".git". Errors never include the rejected values, because a URL may carry
// credentials and the result is logged.
func docsRepoConfig(rawURL, rawRef string) (repoURL, gitRef string, err error) {
	rawURL, rawRef = strings.TrimSpace(rawURL), strings.TrimSpace(rawRef)
	if rawURL == "" && rawRef == "" {
		return "", "", nil
	}
	if rawURL == "" || rawRef == "" {
		return "", "", errors.New("SCM_REPO_URL and SCM_REPO_BRANCH must both be set")
	}
	u, perr := url.Parse(rawURL)
	if perr != nil || u.Scheme != "https" || u.Hostname() == "" || hasUnsafeDocsChar(rawURL) {
		return "", "", errors.New("SCM_REPO_URL must be an https URL")
	}
	if u.User != nil {
		return "", "", errors.New("SCM_REPO_URL must not contain credentials")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", "", errors.New("SCM_REPO_URL must not contain a query or fragment")
	}
	repoPath := strings.TrimSuffix(strings.TrimRight(u.EscapedPath(), "/"), ".git")
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == "." || seg == ".." {
			return "", "", errors.New("SCM_REPO_URL must not contain relative path segments")
		}
	}
	if !validDocsGitRef(rawRef) {
		return "", "", errors.New("SCM_REPO_BRANCH is not a valid branch name")
	}
	return "https://" + u.Host + repoPath, rawRef, nil
}

// docsRepoFromEnv reads SCM_REPO_URL and SCM_REPO_BRANCH. A rejected value is logged once at
// startup and published as unset, so the SPA falls back to its default repository.
func docsRepoFromEnv() (repoURL, gitRef string) {
	repoURL, gitRef, err := docsRepoConfig(os.Getenv("SCM_REPO_URL"), os.Getenv("SCM_REPO_BRANCH"))
	if err != nil {
		log.Printf("docs repository links use the default repository: %v", err)
		return "", ""
	}
	return repoURL, gitRef
}

func registerDocsRoutes(mux *http.ServeMux, spa fs.FS, v bearerVerifier) {
	mux.Handle("GET /api/docs/v1/files/{path...}", requireBearer(v, func(w http.ResponseWriter, r *http.Request) {
		p, ok := cleanDocsPath(r.PathValue("path"))
		var contentType string
		switch {
		case !ok:
		case p == "manifest.json":
			contentType = "application/json; charset=utf-8"
		case strings.HasSuffix(p, ".md"):
			contentType = "text/markdown; charset=utf-8"
		default:
			ok = false
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		serveDocsFile(w, r, spa, docsFilesDir+"/"+p, contentType)
	}))
	mux.Handle("GET /api/docs/v1/images/{path...}", requireBearer(v, func(w http.ResponseWriter, r *http.Request) {
		p, ok := cleanDocsPath(r.PathValue("path"))
		contentType := docsImageTypes[strings.ToLower(path.Ext(p))]
		if !ok || contentType == "" {
			http.NotFound(w, r)
			return
		}
		serveDocsFile(w, r, spa, docsImagesDir+"/"+p, contentType)
	}))
}

func serveDocsFile(w http.ResponseWriter, r *http.Request, spa fs.FS, name, contentType string) {
	b, err := fs.ReadFile(spa, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if contentType == "image/svg+xml" {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	}
	_, _ = w.Write(b)
}
