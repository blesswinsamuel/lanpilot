package tsdb

import (
	"testing"
	"time"
)

func TestOverridesSchedulesAndAudit(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	now := time.Now()

	// 1. Overrides
	ovActive, err := db.CreateOverride(DeviceOverride{
		MAC:       "AA:BB:CC:DD:EE:01",
		Tag:       "paused",
		Action:    "add",
		Reason:    "bedtime",
		ExpiresAt: now.Add(1 * time.Hour),
		CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("CreateOverride active failed: %v", err)
	}
	if ovActive.MAC != "aa:bb:cc:dd:ee:01" {
		t.Errorf("expected lowercase mac, got %s", ovActive.MAC)
	}

	if _, err := db.CreateOverride(DeviceOverride{
		MAC:       "aa:bb:cc:dd:ee:02",
		Tag:       "paused",
		Action:    "add",
		ExpiresAt: now.Add(-1 * time.Minute),
		CreatedAt: now.Add(-10 * time.Minute),
	}); err != nil {
		t.Fatalf("CreateOverride expired failed: %v", err)
	}

	active, err := db.ListActiveOverrides(now)
	if err != nil {
		t.Fatalf("ListActiveOverrides failed: %v", err)
	}
	if len(active) != 1 || active[0].ID != ovActive.ID {
		t.Fatalf("expected 1 active override, got %+v", active)
	}

	purged, err := db.PurgeExpiredOverrides(now)
	if err != nil || purged != 1 {
		t.Fatalf("expected 1 purged override, got %d (err=%v)", purged, err)
	}

	if err := db.DeleteOverride(ovActive.ID); err != nil {
		t.Fatalf("DeleteOverride failed: %v", err)
	}

	// 2. Schedules
	sched, err := db.UpsertSchedule(TagSchedule{
		Name:        "Kids bedtime",
		TargetType:  "tag",
		TargetValue: "kids",
		Tag:         "paused",
		Action:      "add",
		DaysOfWeek:  []int{0, 1, 2, 3, 4}, // Sun-Thu nights
		StartTime:   "21:00",
		EndTime:     "07:00",
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("UpsertSchedule failed: %v", err)
	}

	// Sunday 22:30 -> active
	sunNight := time.Date(2026, 12, 20, 22, 30, 0, 0, time.Local)
	if !sched.IsActiveAt(sunNight) {
		t.Errorf("expected schedule active on Sunday 22:30")
	}
	// Monday 06:15 -> active (started Sunday night)
	monMorning := time.Date(2026, 12, 21, 6, 15, 0, 0, time.Local)
	if !sched.IsActiveAt(monMorning) {
		t.Errorf("expected schedule active on Monday 06:15")
	}
	// Monday 12:00 -> inactive
	monNoon := time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local)
	if sched.IsActiveAt(monNoon) {
		t.Errorf("expected schedule inactive on Monday 12:00")
	}
	// Friday 22:00 -> inactive (Friday=5 not in Sun-Thu)
	friNight := time.Date(2026, 12, 25, 22, 0, 0, 0, time.Local)
	if sched.IsActiveAt(friNight) {
		t.Errorf("expected schedule inactive on Friday 22:00")
	}

	list, err := db.ListSchedules()
	if err != nil || len(list) != 1 {
		t.Fatalf("expected 1 schedule, got %d (err=%v)", len(list), err)
	}

	// 3. Audit log
	if err := db.RecordAudit("admin", "pause_device", "aa:bb:cc:dd:ee:01", "Paused for 1h"); err != nil {
		t.Fatalf("RecordAudit failed: %v", err)
	}
	entries, err := db.ListAuditLog(10)
	if err != nil || len(entries) != 1 || entries[0].Action != "pause_device" {
		t.Fatalf("unexpected audit entries: %+v (err=%v)", entries, err)
	}
}
