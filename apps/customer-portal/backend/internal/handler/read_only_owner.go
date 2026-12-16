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
	"log/slog"
	"net/http"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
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

// refuseReadOnlyOwnerUnlessContact is refuseReadOnlyOwner for a write on one
// project. An account owner is read only everywhere except the projects they
// are a contact of, where they act as a customer, so a write there goes ahead
// and the project's own role checks decide the rest. Anything short of a
// confirmed active membership (including a failed contact read) refuses.
func refuseReadOnlyOwnerUnlessContact(w http.ResponseWriter, r *http.Request, lister projectContactLister, projectID, email string) bool {
	if !entity.ViewAllReadOnly(r.Context()) {
		return false
	}
	contacts, err := lister.ListProjectContacts(r.Context(), projectID)
	if err != nil {
		slog.WarnContext(r.Context(), "read-only owner write refused: project contacts unavailable", "projectID", projectID, "err", summarizeErr(err))
	} else if isActiveProjectMember(contacts, email) {
		return false
	}
	writeError(w, http.StatusForbidden, ErrMsgForbidden)
	return true
}
