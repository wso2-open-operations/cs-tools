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
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
)

// TestReadOnlyOwner_RefusedOnWritesServedOutsideEntityService pins that an
// account owner viewing every project read only cannot provision a license or
// import usage, which never reach entity-service's own read-only check.
func TestReadOnlyOwner_RefusedOnWritesServedOutsideEntityService(t *testing.T) {
	product := &fakeLicenseProductConsumptionClient{}
	entityClient := &fakeProjectAccessChecker{}

	license := authedRequest(http.MethodPost, "/projects/"+testLicenseProjectID+"/deployments/"+testLicenseDeploymentID+"/license", "")
	license = license.WithContext(entity.WithViewAllReadOnly(license.Context()))
	rec := httptest.NewRecorder()
	newLicenseMux(product, entityClient).ServeHTTP(rec, license)
	if rec.Code != http.StatusForbidden || product.calls != 0 {
		t.Errorf("license: status=%d calls=%d, want 403 and 0", rec.Code, product.calls)
	}

	usage := authedRequest(http.MethodPost, "/deployment-usages", "zip-data")
	usage.Header.Set("Content-Type", "application/zip")
	usage = usage.WithContext(entity.WithViewAllReadOnly(usage.Context()))
	rec = httptest.NewRecorder()
	newUsageMux(product, entityClient).ServeHTTP(rec, usage)
	if rec.Code != http.StatusForbidden || product.importCalls != 0 {
		t.Errorf("usage: status=%d importCalls=%d, want 403 and 0", rec.Code, product.importCalls)
	}
}

// TestReadOnlyOwner_ActsAsCustomerOnAContactProject: the same owner who is
// refused on every other project can write on one they are a contact of.
func TestReadOnlyOwner_ActsAsCustomerOnAContactProject(t *testing.T) {
	product := &fakeLicenseProductConsumptionClient{}
	entityClient := &fakeProjectAccessChecker{contacts: []entity.ProjectContact{{Email: "customer@example.com", RegistrationState: "REGISTERED", Roles: []string{"USER"}}}}

	license := authedRequest(http.MethodPost, "/projects/"+testLicenseProjectID+"/deployments/"+testLicenseDeploymentID+"/license", "")
	license = license.WithContext(entity.WithViewAllReadOnly(license.Context()))
	rec := httptest.NewRecorder()
	newLicenseMux(product, entityClient).ServeHTTP(rec, license)
	if rec.Code == http.StatusForbidden || product.calls != 1 {
		t.Errorf("contact project: status=%d calls=%d, want not 403 and 1", rec.Code, product.calls)
	}
}

func TestRefuseReadOnlyOwnerUnlessContact(t *testing.T) {
	member := &fakeRegistryEntity{contacts: []entity.ProjectContact{{Email: "me@example.com", RegistrationState: "REGISTERED"}}}
	stranger := &fakeRegistryEntity{contacts: []entity.ProjectContact{{Email: "other@example.com"}}}
	cases := []struct {
		name     string
		viewAll  bool
		lister   projectContactLister
		wantRefs bool
	}{
		{"not a read-only owner", false, stranger, false},
		{"read-only owner, contact", true, member, false},
		{"read-only owner, not a contact", true, stranger, true},
		{"read-only owner, invited only", true, &fakeRegistryEntity{contacts: []entity.ProjectContact{{Email: "me@example.com", RegistrationState: "INVITED"}}}, true},
		{"read-only owner, deactivated", true, &fakeRegistryEntity{contacts: []entity.ProjectContact{{Email: "me@example.com", RegistrationState: "DEACTIVATED"}}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			if tc.viewAll {
				req = req.WithContext(entity.WithViewAllReadOnly(req.Context()))
			}
			rec := httptest.NewRecorder()
			got := refuseReadOnlyOwnerUnlessContact(rec, req, tc.lister, "p1", "me@example.com")
			if got != tc.wantRefs || (got && rec.Code != http.StatusForbidden) {
				t.Fatalf("refused=%v code=%d; want refused=%v", got, rec.Code, tc.wantRefs)
			}
		})
	}
	failing := &fakeRegistryEntity{err: errors.New("boom")}
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req = req.WithContext(entity.WithViewAllReadOnly(req.Context()))
	if !refuseReadOnlyOwnerUnlessContact(httptest.NewRecorder(), req, failing, "p1", "me@example.com") {
		t.Fatal("an unreadable contact list must refuse")
	}
}
