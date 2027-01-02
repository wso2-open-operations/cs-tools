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

package notifications

import "strings"

// CaseStateLabel is the wording an email uses for a case state. Publishers
// still send "Waiting on WSO2" (or "waiting_on_wso2"), which emails show as
// "Waiting on Choreo Labs"; every other value is returned unchanged. It is for
// rendering only: compare and match states on the value as received.
func CaseStateLabel(state string) string {
	switch strings.Join(strings.Fields(strings.ReplaceAll(strings.ToLower(state), "_", " ")), " ") {
	case "waiting on wso2":
		return "Waiting on Choreo Labs"
	}
	return state
}
