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

package api

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/dispatch"
)

// SyncOptions are the optional settings of a sync body; they apply to the requested run only. A field that is absent (or
// null) leaves the mirror and module settings in force; "gc":"None" switches gc off whatever they say.
type SyncOptions struct {
	GC          *string `json:"gc,omitempty"`
	SyncTimeout *string `json:"syncTimeout,omitempty"`
}

// parseRunOptions validates the options of a request. timeoutField names the timeout in the message.
func parseRunOptions(gc, timeout *string, timeoutField string) (dispatch.RunOptions, error) {
	var o dispatch.RunOptions
	if gc != nil {
		if o.GC = normaliseEnum(*gc, "", smv1.GCNone, smv1.GCAuto, smv1.GCAggressive); o.GC == "" {
			return o, fmt.Errorf("gc: must be None, Auto or Aggressive")
		}
	}
	if timeout != nil {
		d, ok := parseTimeout(*timeout)
		if !ok {
			return o, fmt.Errorf("%s: must be a duration greater than zero, for example 6h or 90m", timeoutField)
		}
		// One spelling per duration, so 90m and 1h30m compare equal.
		o.SyncTimeout = d.String()
	}
	return o, nil
}

// parseTimeout reads what the agent accepts (ParseTimeout in storage-mirror-sync): a Go duration, or a number with an
// optional s, m, h or d. The agent falls back to its default for anything else, so that is refused here.
func parseTimeout(s string) (time.Duration, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	if d, err := time.ParseDuration(s); err == nil {
		return d, d > 0
	}
	unit := time.Second
	switch s[len(s)-1] {
	case 's':
		s = s[:len(s)-1]
	case 'm':
		unit, s = time.Minute, s[:len(s)-1]
	case 'h':
		unit, s = time.Hour, s[:len(s)-1]
	case 'd':
		unit, s = 24*time.Hour, s[:len(s)-1]
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	// The comparison is false for NaN and keeps the conversion in range.
	if n := f * float64(unit); n >= 1 && n < math.MaxInt64 {
		return time.Duration(n), true
	}
	return 0, false
}

// decodeSync reads a sync body into v and validates its options. It answers the request itself when it returns false.
func decodeSync(w http.ResponseWriter, r *http.Request, v interface{}, o *SyncOptions) (dispatch.RunOptions, bool) {
	if err := decode(r, v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return dispatch.RunOptions{}, false
	}
	opts, err := parseRunOptions(o.GC, o.SyncTimeout, "syncTimeout")
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return dispatch.RunOptions{}, false
	}
	return opts, true
}
