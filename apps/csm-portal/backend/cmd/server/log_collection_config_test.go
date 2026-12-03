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

import "testing"

func TestLoadLogCollectionConfig_UnsetIsOff(t *testing.T) {
	_, enabled, err := loadLogCollectionConfig(aiEnv(map[string]string{}))
	if err != nil || enabled {
		t.Errorf("enabled = %v, err = %v; want off without an error", enabled, err)
	}
}

func TestLoadLogCollectionConfig_ReadsTheCatalogItem(t *testing.T) {
	cfg, enabled, err := loadLogCollectionConfig(aiEnv(map[string]string{
		"LOG_COLLECTION_CATALOG_ITEM_ID": " 9d48f18f-0ae3-466b-b0ab-fdd14038864b ",
	}))
	if err != nil || !enabled {
		t.Fatalf("enabled = %v, err = %v", enabled, err)
	}
	if cfg.CatalogItemID != "9d48f18f-0ae3-466b-b0ab-fdd14038864b" {
		t.Errorf("config = %+v", cfg)
	}
}

func TestLoadLogCollectionConfig_RejectsAnItemIDThatIsNotAUUID(t *testing.T) {
	_, _, err := loadLogCollectionConfig(aiEnv(map[string]string{"LOG_COLLECTION_CATALOG_ITEM_ID": "component-log-request"}))
	if err == nil {
		t.Fatal("want an error")
	}
}
