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

package server

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// routeSources returns the source the router is written in: routes.go (NewRouter,
// which builds the dependencies) followed by every per-family registration file
// (routes_*.go), in name order. The tests that pin how a route is registered read
// this, so a route is seen whichever family file holds it.
func routeSources(t *testing.T) []byte {
	t.Helper()
	families, err := filepath.Glob("routes_*.go")
	if err != nil {
		t.Fatalf("list routes_*.go: %v", err)
	}
	sort.Strings(families)
	var out bytes.Buffer
	for _, name := range append([]string{"routes.go"}, families...) {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		out.Write(src)
		out.WriteByte('\n')
	}
	return out.Bytes()
}
