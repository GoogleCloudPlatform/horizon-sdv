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
	"net/http"

	"storage-mirror-module/internal/dispatch"
)

// SyncOptions are the optional settings of a sync body; they apply to the requested run only. A field that is absent (or
// null) leaves the mirror and module settings in force; "gc":"None" switches gc off whatever they say.
type SyncOptions struct {
	GC          *string `json:"gc,omitempty"`
	SyncTimeout *string `json:"syncTimeout,omitempty"`
}

// decodeSync reads a sync body into v and validates its options. It answers the request itself when it returns false.
func decodeSync(w http.ResponseWriter, r *http.Request, v interface{}, o *SyncOptions) (dispatch.RunOptions, bool) {
	if err := decode(r, v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return dispatch.RunOptions{}, false
	}
	opts, err := dispatch.ParseRunOptions(o.GC, o.SyncTimeout, "syncTimeout")
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return dispatch.RunOptions{}, false
	}
	return opts, true
}
