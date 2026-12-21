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
	"bufio"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-ai-integration-service/internal/smartincidents"
)

// openAPISchemaProperties reads the property names of each schema under
// components.schemas in openapi.yaml. The file is read as text, as
// openAPIOperations does: a schema is a line "    Name:", its properties the
// lines "        name:" under its "      properties:".
func openAPISchemaProperties(t *testing.T) map[string][]string {
	t.Helper()
	f, err := os.Open("../../openapi.yaml")
	if err != nil {
		t.Fatalf("open openapi.yaml: %v", err)
	}
	defer f.Close()
	props := map[string][]string{}
	inSchemas, inProps, schema := false, false, ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		indent := len(line) - len(strings.TrimLeft(line, " "))
		name := strings.TrimSuffix(strings.TrimSpace(line), ":")
		switch {
		case line == "  schemas:":
			inSchemas = true
		case !inSchemas || strings.TrimSpace(line) == "":
		case indent < 4:
			inSchemas = false
		case indent == 4:
			schema, inProps = name, false
		case indent == 6:
			inProps = line == "      properties:"
		case indent == 8 && inProps && strings.HasSuffix(line, ":"):
			props[schema] = append(props[schema], name)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("read openapi.yaml: %v", err)
	}
	return props
}

// jsonFields is the JSON names of v's struct fields.
func jsonFields(v any) []string {
	typ := reflect.TypeOf(v)
	var names []string
	for i := range typ.NumField() {
		if name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ","); name != "" && name != "-" {
			names = append(names, name)
		}
	}
	return names
}

// TestSmartIncidentSchemasMatchTheCode: the smart incident schemas in
// openapi.yaml name the same fields as the types the handler decodes and
// writes. The handler rejects unknown request fields, so a field the spec
// lists but the code does not is a 400 for a client that follows the spec.
func TestSmartIncidentSchemasMatchTheCode(t *testing.T) {
	spec := openAPISchemaProperties(t)
	for schema, v := range map[string]any{
		"SmartIncidentAnalyseRequest":  smartincidents.Request{},
		"SmartIncidentAlert":           smartincidents.Alert{},
		"SmartIncidentAnalyseResponse": smartincidents.Result{},
		"SmartIncidentGroup":           smartincidents.Group{},
		"SmartIncidentRootCause":       smartincidents.RootCause{},
		"Usage":                        smartincidents.Usage{},
	} {
		got, want := append([]string(nil), spec[schema]...), jsonFields(v)
		sort.Strings(got)
		sort.Strings(want)
		if len(got) == 0 {
			t.Errorf("openapi.yaml has no properties for %s", schema)
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s in openapi.yaml = %v, the code's %T = %v", schema, got, v, want)
		}
	}
}
