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

import type {
  IdLabelRef,
  PaginationResponse,
  SearchRequestBase,
} from "@/types/common";
import type { FeedbackEmoji } from "@features/support/types/feedback";

// Item type for basic project definition returned in search list responses.
export type ProjectListItem = {
  id: string;
  name: string;
  key: string;
  createdOn: string;
  description: string;
  type?: IdLabelRef;
  closureState?: string | null;
  hasAgent: boolean;
  hasPdpSubscription?: boolean;
  hasKbReferences?: boolean;
  activeCasesCount: number;
  activeChatsCount: number;
  actionRequiredCount: number;
  outstandingCount?: number | null;
  slaStatus: string;
  startDate?: string | null;
  endDate?: string | null;
};

// Item type for account nested in project details response.
export type ProjectDetailsAccount = {
  id: string;
  hasAgent?: boolean;
  hasKbReferences?: boolean;
  name: string;
  activationDate?: string | null;
  deactivationDate?: string | null;
  supportTier?: string;
  region?: string | null;
  ownerEmail?: string | null;
  technicalOwnerEmail?: string | null;
};

// Response type for detailed project information including account/subscription details.
export type ProjectDetails = {
  id: string;
  key: string;
  name: string;
  description: string;
  createdOn: string;
  hasAgent?: boolean;
  hasKbReferences?: boolean;
  type: IdLabelRef;
  sfId?: string;
  closureState?: string | null;
  hasPdpSubscription?: boolean;
  hasSr: boolean;
  startDate?: string;
  endDate?: string;
  account?: ProjectDetailsAccount;
  totalQueryHours?: number;
  consumedQueryHours?: number;
  remainingQueryHours?: number;
  goLiveDate?: string | null;
  goLivePlanDate?: string | null;
  totalOnboardingHours?: number;
  consumedOnboardingHours?: number;
  remainingOnboardingHours?: number;
  onboardingExpiryDate?: string | null;
  onboardingStatus?: string | null;
  suspensionReasons?: string[];
  outstandingCount?: number | null;
  verificationEnabled?: boolean;
};

// Response type for project search responses.
export type SearchProjectsResponse = PaginationResponse & {
  projects: ProjectListItem[];
};

// Filter type for project search filters.
export type ProjectSearchFilters = {
  searchQuery?: string;
  // "mine" limits results to the projects the user is a contact of.
  scope?: "mine" | "all";
};

// Request type for searching projects.
export type SearchProjectsRequest = SearchRequestBase & {
  filters?: ProjectSearchFilters;
};

// Model type for time zone option for portal metadata.
export type TimeZoneOption = {
  id: string;
  label: string;
};

// Model type for feature flags for the portal.
export type PortalFeatureFlags = {
  usageMetricsEnabled: boolean;
};

// Response type for global metadata.
export type PortalMetadataResponse = {
  timeZones: TimeZoneOption[];
  featureFlags?: PortalFeatureFlags;
  feedbackEmojies?: FeedbackEmoji[];
};

// Response type for project support statistics.
export type ProjectSupportStats = {
  ongoingCases: number;
  resolvedPast30DaysCasesCount: number;
  resolvedChats: number;
  activeChats: number;
};

// Item type for core stats inside a project stats response.
export type ProjectStatsSummary = {
  openCases: number;
  activeChats: number;
  deployments: number;
  slaStatus: string;
  outstandingCaseCount: number;
  outstandingServiceRequestCount: number;
  outstandingEngagementCount: number;
  outstandingSraCount: number;
  outstandingChangeRequestCount: number;
  outstandingAnnouncementCount: number;
};

// Item type for recent activity inside a project stats response.
export type ProjectRecentActivity = {
  totalHours: number;
  billableHours: number;
  lastDeploymentOn: string;
  systemHealth?: string;
};

// Response type for project stats responses.
export type ProjectStatsResponse = {
  projectStats: ProjectStatsSummary;
  recentActivity: ProjectRecentActivity;
};

// Item type for accepted severity values returned by project feature access API.
export type ProjectFeatureSeverityValue = {
  id: string;
  label: string;
};

// Response type for project-specific feature and permission flags.
export type ProjectFeatures = {
  acceptedSeverityValues: ProjectFeatureSeverityValue[];
  hasServiceRequestWriteAccess: boolean;
  hasServiceRequestReadAccess: boolean;
  hasSraWriteAccess: boolean;
  hasSraReadAccess: boolean;
  hasChangeRequestReadAccess: boolean;
  hasEngagementsReadAccess: boolean;
  hasUpdatesReadAccess: boolean;
  hasTimeLogsReadAccess: boolean;
  hasDeploymentWriteAccess: boolean;
  hasDeploymentReadAccess: boolean;
  hasComponentAnalysisReadAccess: boolean;
  hasUsageMetricsReadAccess: boolean;
  defaultCaseProductCategories?: string[] | null;
  srProductCategories?: string[] | null;
};

// Request type for patching a project.
export type PatchProjectRequest = {
  hasAgent?: boolean;
  hasKbReferences?: boolean;
  verificationEnabled?: boolean;
};
