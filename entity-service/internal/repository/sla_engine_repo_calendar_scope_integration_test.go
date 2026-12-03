package repository_test

import (
	"testing"
	"time"
)

// The CS calendars ("CS 12x5 IST", "CS 24x7") are computed on the Go calendar
// path only for product-discussion policies (sla_policy.applies_to set); the
// same schedule on a policy with applies_to NULL stays on the flat SQL path.
func TestSLACalendarScope_CompleteRoutesByPolicyFamily(t *testing.T) {
	const dur = 48 * time.Hour
	for _, schedule := range []string{"CS 12x5 IST", "CS 24x7"} {
		t.Run(schedule+"/applies_to NULL is flat", func(t *testing.T) {
			e := newSLACharEnv(t)
			p := e.policy("RESOLUTION", dur, schedule)
			e.register(p)
			e.startAgo(p, 30*time.Hour)
			if ok, err := e.repo.CompleteClock(e.ctx, e.workItemID, "RESOLUTION"); err != nil || !ok {
				t.Fatalf("CompleteClock = %v, %v", ok, err)
			}
			r := e.one(p)
			chkStage(t, "complete", r, "ACHIEVED", false)
			chkSecs(t, "business_duration (flat wall clock)", r.BusinessDur, 30*time.Hour, slaCharTolerance)
			chkNull(t, "business_pause_duration (flat path writes none)", r.BusinessPauseDur)
		})
		t.Run(schedule+"/applies_to NULL pauses flat", func(t *testing.T) {
			e := newSLACharEnv(t)
			p := e.policy("RESOLUTION", dur, schedule)
			e.register(p)
			// The calendar-only pause entry point leaves a flat clock alone.
			if ok, err := e.repo.SetPausedByPolicyAt(e.ctx, e.workItemID, "RESOLUTION", p.ID, true, time.Now()); err != nil || ok {
				t.Fatalf("SetPausedByPolicyAt on a flat clock = %v, %v; want false, nil", ok, err)
			}
			if ok, err := e.repo.SetPaused(e.ctx, e.workItemID, "RESOLUTION", true); err != nil || !ok {
				t.Fatalf("SetPaused = %v, %v; want the flat path to pause it", ok, err)
			}
			chkNull(t, "business_pause_duration", e.one(p).BusinessPauseDur)
		})
		t.Run(schedule+"/PRODUCT_DISCUSSION uses the calendar", func(t *testing.T) {
			e := newSLACharEnv(t)
			p := e.policy("RESOLUTION", dur, schedule)
			e.exec(`UPDATE sla_policy SET applies_to = 'PRODUCT_DISCUSSION' WHERE id = $1::uuid`, p.ID)
			e.register(p)
			e.startAgo(p, 30*time.Hour)
			if ok, err := e.repo.SetPausedByPolicyAt(e.ctx, e.workItemID, "RESOLUTION", p.ID, true, time.Now()); err != nil || !ok {
				t.Fatalf("SetPausedByPolicyAt on a calendar clock = %v, %v; want true, nil", ok, err)
			}
			if ok, err := e.repo.CompleteClock(e.ctx, e.workItemID, "RESOLUTION"); err != nil || !ok {
				t.Fatalf("CompleteClock = %v, %v", ok, err)
			}
			r := e.one(p)
			chkStage(t, "complete", r, "ACHIEVED", false)
			if r.BusinessPauseDur == nil {
				t.Error("business_pause_duration should be written by the calendar path")
			}
			if schedule == "CS 12x5 IST" && (r.BusinessDur == nil || *r.BusinessDur >= (29*time.Hour).Seconds()) {
				t.Errorf("business_duration = %v; want less than the 30h of flat wall-clock time", r.BusinessDur)
			}
		})
	}
}
