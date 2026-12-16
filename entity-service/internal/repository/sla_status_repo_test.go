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
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// fakeSLAStatusScanRow feeds scanSLAStatus fixed values without a real
// database connection, exercising the exact Scan destination order/types
// the query in SearchActiveSLAStatuses uses.
type fakeSLAStatusScanRow struct {
	id, workItemID, target            string
	elapsedPercent                    float64
	hasBreached                       bool
	stage                             string
	startedOn                         *time.Time
	pausedOn                          *time.Time
	pauseDurationSeconds              *int64
	durationSeconds                   int64
	schedule                          string
	businessPauseSeconds              float64
	caseNumber, wso2CaseID, caseTitle *string
	fixedCaseType                     string
	engagementType                    *string
	product, severity, state          *string
	team, onboardingStatus            *string
	isEvaluation                      bool
}

func (f fakeSLAStatusScanRow) Scan(dest ...any) error {
	*dest[0].(*string) = f.id
	*dest[1].(*string) = f.workItemID
	*dest[2].(*string) = f.target
	*dest[3].(*float64) = f.elapsedPercent
	*dest[4].(*bool) = f.hasBreached
	*dest[5].(*string) = f.stage
	*dest[6].(**time.Time) = f.startedOn
	*dest[7].(**time.Time) = f.pausedOn
	*dest[8].(**int64) = f.pauseDurationSeconds
	*dest[9].(*int64) = f.durationSeconds
	*dest[10].(*string) = f.schedule
	*dest[11].(*float64) = f.businessPauseSeconds
	*dest[12].(*bool) = false
	*dest[13].(**string) = f.caseNumber
	*dest[14].(**string) = f.wso2CaseID
	*dest[15].(**string) = f.caseTitle
	*dest[16].(*string) = f.fixedCaseType
	*dest[17].(**string) = f.engagementType
	*dest[18].(**string) = f.product
	*dest[19].(*string) = strOrEmpty(f.severity)
	*dest[20].(**string) = f.state
	*dest[21].(**string) = f.team
	*dest[22].(**string) = f.onboardingStatus
	*dest[23].(*bool) = f.isEvaluation
	return nil
}

func strOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func TestScanSLAStatus(t *testing.T) {
	now := time.Now()

	t.Run("normal row, all fields present", func(t *testing.T) {
		row := fakeSLAStatusScanRow{
			workItemID: "case-1", target: "RESOLUTION", elapsedPercent: 260.44, hasBreached: true, stage: "IN_PROGRESS",
			startedOn: &now, caseNumber: strPtr("CS0001"), wso2CaseID: strPtr("SUB-1"), caseTitle: strPtr("Title"),
			fixedCaseType: "CASE", product: strPtr("API Manager"), severity: strPtr("S1"),
			team: strPtr("Castor"), onboardingStatus: strPtr("IN_PROGRESS"), isEvaluation: true,
			durationSeconds: 172800,
		}
		got, err := scanSLAStatus(row)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.ClockType != "resolution" {
			t.Errorf("ClockType = %q, want %q", got.ClockType, "resolution")
		}
		if got.IsPaused {
			t.Error("IsPaused = true, want false for stage IN_PROGRESS")
		}
		if got.Priority != "CRITICAL" {
			t.Errorf("Priority = %q, want CRITICAL (from S1)", got.Priority)
		}
		if got.State != "" {
			t.Errorf("State = %q, want empty (nil state column)", got.State)
		}
		if got.Team != "Castor" {
			t.Errorf("Team = %q, want %q", got.Team, "Castor")
		}
		if got.ProjectOnboardingStatus != "IN_PROGRESS" {
			t.Errorf("ProjectOnboardingStatus = %q, want %q", got.ProjectOnboardingStatus, "IN_PROGRESS")
		}
		if !got.IsEvaluationAccount {
			t.Error("IsEvaluationAccount = false, want true")
		}
		if got.DurationSeconds != 172800 {
			t.Errorf("DurationSeconds = %d, want 172800", got.DurationSeconds)
		}
	})

	t.Run("no account/project row leaves team/onboarding/evaluation at zero value", func(t *testing.T) {
		row := fakeSLAStatusScanRow{workItemID: "case-5", target: "RESPONSE", fixedCaseType: "CASE"}
		got, err := scanSLAStatus(row)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.Team != "" || got.ProjectOnboardingStatus != "" || got.IsEvaluationAccount {
			t.Errorf("got Team=%q ProjectOnboardingStatus=%q IsEvaluationAccount=%v, want all zero values", got.Team, got.ProjectOnboardingStatus, got.IsEvaluationAccount)
		}
	})

	t.Run("business pause is carried through for a business-day clock", func(t *testing.T) {
		flat := int64(376055)
		row := fakeSLAStatusScanRow{
			workItemID: "case-3", target: "RESOLUTION", stage: "IN_PROGRESS", fixedCaseType: "CASE",
			schedule: slaScheduleWSO2BusinessDays, pauseDurationSeconds: &flat, businessPauseSeconds: 203255,
			durationSeconds: 432000, startedOn: &now,
		}
		got, err := scanSLAStatus(row)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.PauseDurationSeconds != flat {
			t.Errorf("PauseDurationSeconds = %d, want the flat total %d", got.PauseDurationSeconds, flat)
		}
		if got.BusinessPauseDurationSeconds != 203255 {
			t.Errorf("BusinessPauseDurationSeconds = %d, want 203255 (the weekday part, which excludes the weekend)", got.BusinessPauseDurationSeconds)
		}
	})

	t.Run("paused stage sets IsPaused", func(t *testing.T) {
		row := fakeSLAStatusScanRow{workItemID: "case-2", target: "RESPONSE", stage: "PAUSED", fixedCaseType: "CASE"}
		got, err := scanSLAStatus(row)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !got.IsPaused {
			t.Error("IsPaused = false, want true for stage PAUSED")
		}
	})

	t.Run("NULL state column (no case-like extension row) does not error", func(t *testing.T) {
		// Regression: staging has CASE-typed work items with no "case"/
		// engagement/etc. row at all, so caseLikeStateColumn's COALESCE
		// yields SQL NULL. An earlier version of this scan used a
		// non-pointer string destination for state and panicked on this.
		row := fakeSLAStatusScanRow{workItemID: "case-3", target: "RESPONSE", fixedCaseType: "ANNOUNCEMENT", state: nil}
		got, err := scanSLAStatus(row)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.State != "" {
			t.Errorf("State = %q, want empty for a NULL state column", got.State)
		}
	})

	t.Run("unknown severity label leaves Priority empty rather than guessing", func(t *testing.T) {
		row := fakeSLAStatusScanRow{workItemID: "case-4", target: "RESPONSE", fixedCaseType: "CASE", severity: strPtr("")}
		got, err := scanSLAStatus(row)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.Priority != "" {
			t.Errorf("Priority = %q, want empty for no severity", got.Priority)
		}
	})

	t.Run("currently paused: PausedOn set, PauseDurationSeconds is the already-completed total", func(t *testing.T) {
		pausedOn := now.Add(-10 * time.Minute)
		seconds := int64(3600)
		row := fakeSLAStatusScanRow{
			workItemID: "case-6", target: "WORKAROUND", fixedCaseType: "CASE", stage: "PAUSED",
			pausedOn: &pausedOn, pauseDurationSeconds: &seconds,
		}
		got, err := scanSLAStatus(row)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !got.IsPaused {
			t.Error("IsPaused = false, want true for stage PAUSED")
		}
		if got.PausedOn == nil || !got.PausedOn.Equal(pausedOn) {
			t.Errorf("PausedOn = %v, want %v", got.PausedOn, pausedOn)
		}
		if got.PauseDurationSeconds != 3600 {
			t.Errorf("PauseDurationSeconds = %d, want 3600", got.PauseDurationSeconds)
		}
	})

	t.Run("never paused: PausedOn nil, PauseDurationSeconds zero, not absent", func(t *testing.T) {
		row := fakeSLAStatusScanRow{workItemID: "case-7", target: "RESPONSE", fixedCaseType: "CASE"}
		got, err := scanSLAStatus(row)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.PausedOn != nil {
			t.Errorf("PausedOn = %v, want nil", got.PausedOn)
		}
		if got.PauseDurationSeconds != 0 {
			t.Errorf("PauseDurationSeconds = %d, want 0 for a NULL pause_duration column", got.PauseDurationSeconds)
		}
	})

	t.Run("live WSO2 Business days clock recomputes BusinessElapsedPercent instead of trusting sla_live's flat figure", func(t *testing.T) {
		// A Friday 09:00 start, read "now" at the following Monday 09:00:
		// flat wall-clock elapsed is 72h, but only one business day (Friday)
		// has actually elapsed -- sla_live's own live_elapsed_percentage (a
		// flat formula) can't know that, which is exactly the bug GetClockState
		// already corrects for and this bulk path must now match.
		friday := time.Date(2026, time.October, 30, 9, 0, 0, 0, time.UTC)
		row := fakeSLAStatusScanRow{
			workItemID: "case-8", target: "RESOLUTION", fixedCaseType: "CASE", stage: "IN_PROGRESS",
			startedOn: &friday, schedule: "WSO2 Business days",
			durationSeconds: int64((8 * time.Hour).Seconds()), elapsedPercent: 900, // sla_live's wrong flat figure
		}
		got, err := scanSLAStatus(row)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.BusinessElapsedPercent == 900 {
			t.Error("BusinessElapsedPercent = sla_live's flat figure unchanged, want the business-day-corrected value")
		}
	})

	t.Run("live 24x7 clock keeps sla_live's own flat figure untouched", func(t *testing.T) {
		row := fakeSLAStatusScanRow{
			workItemID: "case-9", target: "RESOLUTION", fixedCaseType: "CASE", stage: "IN_PROGRESS",
			startedOn: &now, schedule: "24 x 7", durationSeconds: 3600, elapsedPercent: 42,
		}
		got, err := scanSLAStatus(row)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.BusinessElapsedPercent != 42 {
			t.Errorf("BusinessElapsedPercent = %v, want unchanged 42 for a 24x7 schedule", got.BusinessElapsedPercent)
		}
	})

	t.Run("PAUSED WSO2 Business days clock keeps its frozen figure, not recomputed", func(t *testing.T) {
		row := fakeSLAStatusScanRow{
			workItemID: "case-10", target: "RESOLUTION", fixedCaseType: "CASE", stage: "PAUSED",
			startedOn: &now, schedule: "WSO2 Business days", durationSeconds: 3600, elapsedPercent: 55,
		}
		got, err := scanSLAStatus(row)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.BusinessElapsedPercent != 55 {
			t.Errorf("BusinessElapsedPercent = %v, want unchanged 55 for a PAUSED row", got.BusinessElapsedPercent)
		}
	})
}

func TestSlaElapsedBucketMatches(t *testing.T) {
	tests := []struct {
		bucket string
		pct    float64
		want   bool
	}{
		{"", 999, true}, // no filter requested: always matches
		{domain.SLAElapsedBucketUnder10, 9.99, true},
		{domain.SLAElapsedBucketUnder10, 10, false},
		{domain.SLAElapsedBucket10To20, 10, true},
		{domain.SLAElapsedBucket10To20, 19.99, true},
		{domain.SLAElapsedBucket10To20, 20, false},
		{domain.SLAElapsedBucket50To60, 49.99, false},
		{domain.SLAElapsedBucket50To60, 50, true},
		{domain.SLAElapsedBucket50To60, 59.99, true},
		{domain.SLAElapsedBucket90To100, 90, true},
		{domain.SLAElapsedBucket90To100, 100, true}, // inclusive of exactly 100
		{domain.SLAElapsedBucket90To100, 100.01, false},
		{domain.SLAElapsedBucketOver100, 100, false}, // exclusive of exactly 100
		{domain.SLAElapsedBucketOver100, 100.01, true},
		{"not-a-real-bucket", 50, true}, // unrecognized bucket fails open, same as ""
	}
	for _, tt := range tests {
		if got := slaElapsedBucketMatches(tt.bucket, tt.pct); got != tt.want {
			t.Errorf("slaElapsedBucketMatches(%q, %v) = %v, want %v", tt.bucket, tt.pct, got, tt.want)
		}
	}
}

func TestSlaStatusMatches(t *testing.T) {
	tests := []struct {
		name                  string
		status                string
		isPaused, hasBreached bool
		want                  bool
	}{
		{"no filter always matches", "", false, false, true},
		{"in progress row matches in_progress", domain.SLAStatusInProgress, false, false, true},
		{"paused row does not match in_progress", domain.SLAStatusInProgress, true, false, false},
		{"breached row does not match in_progress", domain.SLAStatusInProgress, false, true, false},
		{"paused row matches paused", domain.SLAStatusPaused, true, false, true},
		{"non-paused row does not match paused", domain.SLAStatusPaused, false, false, false},
		{"breached row matches breached", domain.SLAStatusBreached, false, true, true},
		{"non-breached row does not match breached", domain.SLAStatusBreached, false, false, false},
		// A clock can be paused after its own wall-clock time already ran
		// out -- the UI renders both chips together for it, so it must
		// match either filter if selected, not just one.
		{"paused-and-breached row matches paused", domain.SLAStatusPaused, true, true, true},
		{"paused-and-breached row matches breached", domain.SLAStatusBreached, true, true, true},
		{"paused-and-breached row does not match in_progress", domain.SLAStatusInProgress, true, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := slaStatusMatches(tt.status, tt.isPaused, tt.hasBreached); got != tt.want {
				t.Errorf("slaStatusMatches(%q, isPaused=%v, hasBreached=%v) = %v, want %v", tt.status, tt.isPaused, tt.hasBreached, got, tt.want)
			}
		})
	}
}
