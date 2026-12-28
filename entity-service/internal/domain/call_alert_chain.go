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

package domain

import "time"

// CallAlertChainReport is a case's or an incident's call chain as
// csm-notification-service reports it (PUT /call-alert-chains/{chainId}).
// Names only, never an email or a phone number.
type CallAlertChainReport struct {
	TargetType string                `json:"targetType"`
	TargetID   string                `json:"targetId"`
	Ladder     string                `json:"ladder"`
	Reference  string                `json:"reference,omitempty"`
	Priority   string                `json:"priority,omitempty"`
	Channel    string                `json:"channel,omitempty"`
	Status     string                `json:"status"`
	EndReason  string                `json:"endReason,omitempty"`
	StartedAt  time.Time             `json:"startedAt"`
	EndedAt    *time.Time            `json:"endedAt,omitempty"`
	NextAt     *time.Time            `json:"nextAt,omitempty"`
	ReportedAt time.Time             `json:"reportedAt"`
	Levels     []CallAlertChainLevel `json:"levels"`
}

// CallAlertChainLevel is one level of a chain, as its ladder names it.
type CallAlertChainLevel struct {
	Level  string               `json:"level"`
	Role   string               `json:"role"`
	At     time.Time            `json:"at"`
	Calls  []CallAlertChainCall `json:"calls"`
	Issues []string             `json:"issues,omitempty"`
}

// CallAlertChainCall is one planned call and how it went.
type CallAlertChainCall struct {
	Name    string    `json:"name"`
	Attempt int       `json:"attempt"`
	At      time.Time `json:"at"`
	Outcome string    `json:"outcome"`
	Held    bool      `json:"held,omitempty"`
}

// CallAlertChain is a stored chain, as GET /call-alert-chains returns it.
// Status is the reported one, or "replaced" when a newer chain started for
// the same record on the same ladder while this one was still running.
type CallAlertChain struct {
	ChainID string `json:"chainId"`
	CallAlertChainReport
}

// CallAlertChainList is GET /call-alert-chains: newest first.
type CallAlertChainList struct {
	Chains []CallAlertChain `json:"chains"`
}
