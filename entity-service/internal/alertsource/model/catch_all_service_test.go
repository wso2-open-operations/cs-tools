// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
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

package model

import (
	"strings"
	"testing"
)

func TestIsCatchAllService(t *testing.T) {
	for _, name := range []string{"managed_services", "Managed Services", "  MANAGED_SERVICES ", "managed-services", "managed  services"} {
		if !IsCatchAllService(name) {
			t.Errorf("IsCatchAllService(%q) = false, want true: a source fills it in for an alert that names no service", name)
		}
	}
	for _, name := range []string{"", "checkout-api", "managed services api", "managed", "services"} {
		if IsCatchAllService(name) {
			t.Errorf("IsCatchAllService(%q) = true, want false", name)
		}
	}
}

// CatchAllServices is what the smart incident creator's query compares a normalised service name with, so each entry
// must already be in that form.
func TestCatchAllServices(t *testing.T) {
	names := CatchAllServices()
	if len(names) == 0 {
		t.Fatal("no catch-all services")
	}
	for i, n := range names {
		if !IsCatchAllService(n) || n != strings.Join(strings.Fields(n), " ") || n != strings.ToLower(n) {
			t.Errorf("CatchAllServices()[%d] = %q, want a lower-case, single-spaced catch-all name", i, n)
		}
		if i > 0 && names[i-1] >= n {
			t.Errorf("CatchAllServices() = %v, want it sorted", names)
		}
	}
}
