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
	"net/http/httptest"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/entity"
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
