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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package service

import "github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"

// snIncidentStateKeyMap maps domain IncidentState enums to SN numeric state keys.
var snIncidentStateKeyMap = map[domain.IncidentState]int{
	domain.IncidentStateNew:        1,
	domain.IncidentStateInProgress: 2,
	domain.IncidentStateOnHold:     3,
	domain.IncidentStateResolved:   6,
	domain.IncidentStateClosed:     7,
	domain.IncidentStateCancelled:  8,
}

// snIncidentSubcategoryKeyMap maps domain IncidentSubcategory enums to SN subcategory string values.
var snIncidentSubcategoryKeyMap = map[domain.IncidentSubcategory]string{
	domain.IncidentSubcategoryDHCP:                  "dhcp",
	domain.IncidentSubcategoryOracle:                "oracle",
	domain.IncidentSubcategoryCPU:                   "cpu",
	domain.IncidentSubcategoryKeyboard:              "keyboard",
	domain.IncidentSubcategoryDOSDDOS:               "DOS/ DDOS",
	domain.IncidentSubcategoryPrivilegeEscalations:  "Privilege escalations",
	domain.IncidentSubcategoryThreatIntelligence:    "Threat intelligence",
	domain.IncidentSubcategoryScansAndProbes:        "Scans and Probes",
	domain.IncidentSubcategoryApplicationSecurity:   "Application Security",
	domain.IncidentSubcategoryConfigChangeRequest:   "Config Change Request",
	domain.IncidentSubcategoryIPAddress:             "ip address",
	domain.IncidentSubcategoryFullOutage:            "Full Outage",
	domain.IncidentSubcategorySQLServer:             "sql server",
	domain.IncidentSubcategorySlowness:              "Slowness",
	domain.IncidentSubcategoryMemory:                "memory",
	domain.IncidentSubcategoryMouse:                 "mouse",
	domain.IncidentSubcategoryPrivacy:               "Privacy",
	domain.IncidentSubcategoryDataBreach:            "Data Breach",
	domain.IncidentSubcategorySystemCompromises:     "System Compromises",
	domain.IncidentSubcategoryDNS:                   "dns",
	domain.IncidentSubcategoryOS:                    "os",
	domain.IncidentSubcategoryDisk:                  "disk",
	domain.IncidentSubcategoryVPN:                   "vpn",
	domain.IncidentSubcategoryMalware:               "Malware",
	domain.IncidentSubcategoryVulnerability:         "Vulnerability",
	domain.IncidentSubcategoryUnauthorizedAccess:    "Unauthorized Access",
	domain.IncidentSubcategoryIdentityProtection:    "Identity Protection",
	domain.IncidentSubcategoryPhishing:              "Phishing",
	domain.IncidentSubcategoryImproperConfiguration: "Improper configuration",
	domain.IncidentSubcategoryInformationRequest:    "Information Request",
	domain.IncidentSubcategoryDB2:                   "db2",
	domain.IncidentSubcategoryPartialOutage:         "Partial Outage",
	domain.IncidentSubcategoryEmail:                 "email",
	domain.IncidentSubcategoryMonitor:               "monitor",
	domain.IncidentSubcategoryWireless:              "wireless",
}

// snCaseLikeStateLabels is the SN raw-label vocabulary this integration
// understands for every case-like work_item type (case/service_request/
// engagement/security_report_analysis) whose own state enum -- migrations
// 000018 (case_state_enum) and 000019 (service_request_state_enum,
// engagement_state_enum, security_report_analysis_state_enum) -- is spelled
// identically: WORK_IN_PROGRESS, AWAITING_INFO, SOLUTION_PROPOSED, CLOSED,
// OPEN, WAITING_ON_WSO2, REOPENED. ServiceNow's create-case response carries
// state as the same generic {label} shape regardless of case type (see
// CreateCase's shared stateLabel extraction above), so the raw label set
// SN can return is the same set snCaseStateMap already documents for "case".
// Deliberately its own map per type rather than one shared map, per this
// change's own design brief -- but the source of truth is identical to
// snCaseStateMap by construction: keep any future addition/edit to one in
// sync with the others (announcement is the one exception -- its state enum
// only has OPEN/CLOSE, see snAnnouncementStateMap).
//
// Unlike snCaseStateMap, "reopened" maps to its own literal (REOPENED) here
// rather than to WAITING_ON_WSO2 -- snCaseStateMap's mapping of "reopened" to
// WaitingOnWSO2 looks like a pre-existing bug in the case path, not
// intentional behavior worth propagating into these three new maps.
var snCaseLikeStateLabels = map[string]string{
	"open":              "OPEN",
	"work in progress":  "WORK_IN_PROGRESS",
	"waiting on wso2":   "WAITING_ON_WSO2",
	"awaiting info":     "AWAITING_INFO",
	"reopened":          "REOPENED",
	"solution proposed": "SOLUTION_PROPOSED",
	"closed":            "CLOSED",
}
