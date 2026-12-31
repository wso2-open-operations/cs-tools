// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package main

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
)

// readRouteSources returns the source the route tests scan: main.go followed
// by every routes_*.go file of this package, in name order. The routes are
// registered in those files, one per feature area, and main.go holds the
// registrars and the values the conditional routes depend on.
func readRouteSources() ([]byte, error) {
	files, err := filepath.Glob("routes_*.go")
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, errors.New("found no routes_*.go file next to main.go")
	}
	sort.Strings(files)
	var src []byte
	for _, name := range append([]string{"main.go"}, files...) {
		b, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		src = append(src, b...)
		src = append(src, '\n')
	}
	return src, nil
}
