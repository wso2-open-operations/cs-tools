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

package repository

import (
	"fmt"
	"strings"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// projectLicenseDownloadedDay is the UTC day a project's licence (tracking) file
// was generated. UTC, as the usage days are, so a "last 30 days" window means
// the same days for both.
const projectLicenseDownloadedDay = "(p.consumption_tracking_file_generated_on AT TIME ZONE 'UTC')::date"

// projectUsageExistsSQL renders "this project has published usage" for alias p
// (project): a daily_usage_summary row for one of its nodes, inside
// req.UsagePublishedFrom/To and of req.UsageSource when those are set. A node
// belongs to a project by its reported project key; there is no foreign key,
// so a node whose key matches no project never counts for any.
//
// The match is exact, as every other read of nodes by project here is (the
// instance listing, the secret-key lookup). The ingest trims the key but keeps
// its case, so a node that reports a key in another case, or a key that is not
// a project's, is not found, and its project reads as "No usage published" with
// nothing marking it as a data problem. The unresolved-products report does not
// cover it either (it lists nodes by product, not by project). The check is
// whether nodes exist whose key matches no project:
//
//	SELECT DISTINCT project_key FROM deployment_node n
//	WHERE NOT EXISTS (SELECT 1 FROM project p WHERE p.key = n.project_key)
//
// It appends the bound arguments after args and returns the next free
// placeholder index.
//
// The EXISTS form never fans the project row out per usage row, so the count
// and the page of a search stay one row per project.
func projectUsageExistsSQL(req domain.SearchProjectsRequest, args []any, argIdx int) (string, []any, int) {
	var sb strings.Builder
	sb.WriteString("EXISTS (SELECT 1 FROM daily_usage_summary dus " +
		"JOIN deployment_node dn ON dn.id = dus.deployment_node_id WHERE dn.project_key = p.key")
	if req.UsagePublishedFrom != "" {
		fmt.Fprintf(&sb, " AND dus.summary_date >= $%d::date", argIdx)
		args = append(args, req.UsagePublishedFrom)
		argIdx++
	}
	if req.UsagePublishedTo != "" {
		fmt.Fprintf(&sb, " AND dus.summary_date <= $%d::date", argIdx)
		args = append(args, req.UsagePublishedTo)
		argIdx++
	}
	if req.UsageSource != "" {
		fmt.Fprintf(&sb, " AND dus.data_source = $%d::usage_data_source_enum", argIdx)
		args = append(args, req.UsageSource)
		argIdx++
	}
	sb.WriteString(")")
	return sb.String(), args, argIdx
}

// appendProjectConsumptionFilters adds the licence-download and usage
// conditions of req to a project search's WHERE clause (aliases p and a as
// buildProjectSearchWhere has them) and returns it with the arguments so far.
//
// The service has already refused these for a caller who is not internal and
// refused false combined with a licence window, so what is built here is only
// the filter itself.
func appendProjectConsumptionFilters(where string, args []any, argIdx int, req domain.SearchProjectsRequest) (string, []any, int) {
	if req.LicenseDownloaded != nil {
		if *req.LicenseDownloaded {
			where += " AND p.consumption_tracking_file_generated_on IS NOT NULL"
		} else {
			where += " AND p.consumption_tracking_file_generated_on IS NULL"
		}
	}
	// A project with no download time has no day, so a bound never matches it.
	if req.LicenseDownloadedFrom != "" {
		where += fmt.Sprintf(" AND %s >= $%d::date", projectLicenseDownloadedDay, argIdx)
		args = append(args, req.LicenseDownloadedFrom)
		argIdx++
	}
	if req.LicenseDownloadedTo != "" {
		where += fmt.Sprintf(" AND %s <= $%d::date", projectLicenseDownloadedDay, argIdx)
		args = append(args, req.LicenseDownloadedTo)
		argIdx++
	}

	// A window or a source with no usagePublished reads as "has usage there".
	wantUsage := req.UsagePublished
	if wantUsage == nil && (req.UsagePublishedFrom != "" || req.UsagePublishedTo != "" || req.UsageSource != "") {
		t := true
		wantUsage = &t
	}
	if wantUsage != nil {
		var exists string
		exists, args, argIdx = projectUsageExistsSQL(req, args, argIdx)
		if *wantUsage {
			where += " AND " + exists
		} else {
			where += " AND NOT " + exists
		}
	}
	return where, args, argIdx
}

// projectConsumptionGroup is the bucket key and label SQL of the two
// consumption groupings (domain.ProjectGroupByLicenseDownloaded and
// ProjectGroupByUsagePublished), with their bound arguments appended to args.
// ok is false for any other grouping.
//
// The groups are "yes" and "no", keys "true" and "false", and the label is the
// one the webapp shows. The licence grouping takes no filter of its own
// (the service refuses licenseDownloaded and a download window beside it). The
// usage grouping is defined by the request's usage window and source, which
// projectGroupingFilters takes out of the WHERE clause so they define the
// groups instead of also narrowing the projects counted; a group's own filter
// (usagePublished true or false plus the same window) reproduces it.
func projectConsumptionGroup(groupBy string, req domain.SearchProjectsRequest, args []any, argIdx int) (key, label string, outArgs []any, ok bool) {
	var cond, yes, no string
	switch groupBy {
	case domain.ProjectGroupByLicenseDownloaded:
		cond = "p.consumption_tracking_file_generated_on IS NOT NULL"
		yes, no = "License downloaded", "License not downloaded"
	case domain.ProjectGroupByUsagePublished:
		cond, args, _ = projectUsageExistsSQL(req, args, argIdx)
		yes, no = "Usage published", "No usage published"
	default:
		return "", "", args, false
	}
	return "((" + cond + "))::TEXT", "MIN(CASE WHEN " + cond + " THEN '" + yes + "' ELSE '" + no + "' END)", args, true
}

// projectGroupingFilters returns req with the filters the usage grouping is
// defined by (its window and source) cleared, so they define its groups instead
// of also narrowing the projects counted. Any other grouping keeps all.
func projectGroupingFilters(groupBy string, req domain.SearchProjectsRequest) domain.SearchProjectsRequest {
	if groupBy == domain.ProjectGroupByUsagePublished {
		req.UsagePublishedFrom, req.UsagePublishedTo, req.UsageSource = "", "", ""
	}
	return req
}
