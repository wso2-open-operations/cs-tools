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

package repository

import (
	"strings"
	"testing"
)

func TestViewerProjectIDsStatement(t *testing.T) {
	t.Run("a read-only caller gets its owned projects and a read-only transaction in one statement", func(t *testing.T) {
		sql, args := viewerProjectIDsStatement(SearchScope{ReadOnly: true, ProjectIDs: []string{"a", "b"}})
		if !strings.Contains(sql, "transaction_read_only") {
			t.Errorf("sql = %q, want it to make the transaction read only", sql)
		}
		if len(args) != 1 || args[0] != "{a,b}" {
			t.Errorf("args = %v, want the owned project list", args)
		}
	})
	t.Run("a read-only caller who owns nothing sees nothing", func(t *testing.T) {
		_, args := viewerProjectIDsStatement(SearchScope{ReadOnly: true})
		if args[0] != "{}" {
			t.Errorf("args = %v, want an empty list", args)
		}
	})
	t.Run("nobody else is made read only", func(t *testing.T) {
		for name, scope := range map[string]SearchScope{
			"customer": {ViewerEmail: "a@customer.example", ProjectIDs: []string{"a"}},
			"staff":    {Unrestricted: true},
		} {
			if sql, _ := viewerProjectIDsStatement(scope); strings.Contains(sql, "transaction_read_only") {
				t.Errorf("%s: sql = %q, must not be read only", name, sql)
			}
		}
	})
}
