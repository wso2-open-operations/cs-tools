// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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

package dashboard

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LoadDir and ParseDashboardsConfig put test definitions through the pipeline
// a definition goes through in production (finalize), several at a time so the
// rules that compare dashboards with each other can be tested too.

// LoadDir reads every *.json file in dir not starting with "_" as one
// definition, all of which must be typed.
func LoadDir(dir string) ([]Dashboard, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var loaded []sourced
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" || strings.HasPrefix(e.Name(), "_") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var d Dashboard
		if err := json.Unmarshal(raw, &d); err != nil {
			return nil, fmt.Errorf("parse %q: %w", path, err)
		}
		loaded = append(loaded, sourced{dashboard: d, source: path})
	}
	return finalize(loaded, true, nil, nil)
}

// ParseDashboardsConfig reads a JSON array of definitions, which may be
// untyped.
func ParseDashboardsConfig(raw string) ([]Dashboard, error) {
	if raw == "" {
		return nil, nil
	}
	var dashboards []Dashboard
	if err := json.Unmarshal([]byte(raw), &dashboards); err != nil {
		return nil, err
	}
	loaded := make([]sourced, 0, len(dashboards))
	for i, d := range dashboards {
		loaded = append(loaded, sourced{dashboard: d, source: fmt.Sprintf("definitions[%d]", i)})
	}
	return finalize(loaded, false, nil, nil)
}
