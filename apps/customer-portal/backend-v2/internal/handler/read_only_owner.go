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

package handler

import (
	"net/http"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/entity"
)

// refuseReadOnlyOwner answers 403 and returns true when the caller is an
// account owner viewing every project read only. Entity-service refuses their
// writes itself, but a write served by another upstream (the registry, the
// product-consumption service) never reaches it, so those handlers call this
// first. Customers and staff are untouched.
func refuseReadOnlyOwner(w http.ResponseWriter, r *http.Request) bool {
	if !entity.ViewAllReadOnly(r.Context()) {
		return false
	}
	writeError(w, http.StatusForbidden, ErrMsgForbidden)
	return true
}
