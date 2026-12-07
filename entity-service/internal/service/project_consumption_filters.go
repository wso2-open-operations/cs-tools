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

package service

import (
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// errProjectConsumptionInternalOnly is the 403 for a caller who is not internal
// and used a licence-download or usage filter or grouping. Whether a project
// has downloaded its licence or published usage is product-consumption data,
// internal like the consumption routes themselves.
const errProjectConsumptionInternalOnly = "the licence download and usage filters are only available to internal callers"

// usesProjectConsumptionFilters reports whether req sets any licence-download
// or usage filter. The repository joins the usage tables only for these.
func usesProjectConsumptionFilters(req domain.SearchProjectsRequest) bool {
	return req.LicenseDownloaded != nil || req.LicenseDownloadedFrom != "" || req.LicenseDownloadedTo != "" ||
		req.UsagePublished != nil || req.UsagePublishedFrom != "" || req.UsagePublishedTo != "" ||
		req.UsageSource != ""
}

// validateProjectConsumptionFilters rejects, before any query, a licence-download
// or usage filter that is malformed or could never match. The date bounds are
// checked with the other project date ranges (projectDateRanges).
func validateProjectConsumptionFilters(req domain.SearchProjectsRequest) error {
	if req.UsageSource != "" && req.UsageSource != domain.UsageSourceAPICall && req.UsageSource != domain.UsageSourceFileUpload {
		return apierror.InvalidValue("usageSource", req.UsageSource, "usage source",
			[]string{domain.UsageSourceAPICall, domain.UsageSourceFileUpload})
	}
	// A project that never downloaded has no download time, so a window on it
	// matches nothing: refuse rather than answer an empty list that looks real.
	if req.LicenseDownloaded != nil && !*req.LicenseDownloaded && (req.LicenseDownloadedFrom != "" || req.LicenseDownloadedTo != "") {
		return &apierror.ValidationError{Msg: "licenseDownloaded false cannot be combined with licenseDownloadedFrom/licenseDownloadedTo"}
	}
	return nil
}

// rejectPostgresOnlyProjectConsumptionSearch is rejectPostgresOnlyProjectSearch's
// share for the licence-download and usage filters: the legacy data source has
// neither table, so the filters are refused instead of ignored. The date
// bounds are covered by the project date range loop.
func rejectPostgresOnlyProjectConsumptionSearch(req domain.SearchProjectsRequest) error {
	if req.LicenseDownloaded != nil {
		return &apierror.ValidationError{Msg: errProjectSearchUnsupported("licenseDownloaded")}
	}
	if req.UsagePublished != nil {
		return &apierror.ValidationError{Msg: errProjectSearchUnsupported("usagePublished")}
	}
	if req.UsageSource != "" {
		return &apierror.ValidationError{Msg: errProjectSearchUnsupported("usageSource")}
	}
	return nil
}

// validateProjectConsumptionGrouping refuses a consumption grouping beside the
// filters it already splits the projects by: a groupBy of licenseDownloaded
// beside licenseDownloaded (or a download window), or of usagePublished beside
// usagePublished. The count would drop the filter without saying so (a tile
// meant as "downloaded projects, by license" would show both groups), and a
// "not downloaded" group inside a download window means "never downloaded or
// downloaded outside it", which no search can reproduce. The usage window and
// source stay allowed: they define the usagePublished groups, and a group's
// own filter ("usagePublished": false plus the same window) reproduces it.
func validateProjectConsumptionGrouping(groupBy string, f domain.SearchProjectsRequest) error {
	switch groupBy {
	case domain.ProjectGroupByLicenseDownloaded:
		if f.LicenseDownloaded != nil || f.LicenseDownloadedFrom != "" || f.LicenseDownloadedTo != "" {
			return &apierror.ValidationError{Msg: "groupBy licenseDownloaded cannot be combined with licenseDownloaded, licenseDownloadedFrom or licenseDownloadedTo: the grouping already splits the projects by it"}
		}
	case domain.ProjectGroupByUsagePublished:
		if f.UsagePublished != nil {
			return &apierror.ValidationError{Msg: "groupBy usagePublished cannot be combined with usagePublished: the grouping already splits the projects by it (usagePublishedFrom/To and usageSource stay allowed)"}
		}
	}
	return nil
}
