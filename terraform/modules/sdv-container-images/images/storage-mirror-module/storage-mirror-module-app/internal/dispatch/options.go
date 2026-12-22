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

package dispatch

// RunOptions are the settings a request overrides for its own run. An empty field was not given; an explicit value is
// never empty (the API refuses it), so "None" is a value like any other.
type RunOptions struct {
	GC          string
	SyncTimeout string
}

// NotIn names the given options that other does not carry with the same value.
func (o RunOptions) NotIn(other RunOptions) []string {
	var names []string
	if o.GC != "" && o.GC != other.GC {
		names = append(names, "gc")
	}
	if o.SyncTimeout != "" && o.SyncTimeout != other.SyncTimeout {
		names = append(names, "syncTimeout")
	}
	return names
}

// Given names the options that were given.
func (o RunOptions) Given() []string { return o.NotIn(RunOptions{}) }
