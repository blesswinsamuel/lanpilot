package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/blesswinsamuel/lanpilot/internal/events"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestTrafficExactDeltasAndTopTalkers(t *testing.T) {
	st := openTestStore(t)
	now := time.Now().Truncate(time.Minute)

	// Insert two exact delta batches in the same 5m bucket.
	if err := st.RecordTraffic(TrafficBatch{
		Timestamp:     now,
		ActiveDevices: 2,
		Router:        TrafficCounters{WanRxBytes: 1000, WanTxBytes: 200, LanRxBytes: 50, LanTxBytes: 50},
		Devices: []DeviceTrafficDelta{
			{IP: "10.100.10.1", WanRxBytes: 800, WanTxBytes: 100},
			{IP: "10.100.10.2", WanRxBytes: 200, WanTxBytes: 100, LanRxBytes: 50, LanTxBytes: 50},
		},
		Protocols: []DeviceProtoDelta{
			{IP: "10.100.10.1", Protocol: "TCP", RxBytes: 800, TxBytes: 100},
		},
	}); err != nil {
		t.Fatalf("RecordTraffic 1: %v", err)
	}
	if err := st.RecordTraffic(TrafficBatch{
		Timestamp:     now.Add(15 * time.Second),
		ActiveDevices: 3,
		Router:        TrafficCounters{WanRxBytes: 500, WanTxBytes: 100},
		Devices: []DeviceTrafficDelta{
			{IP: "10.100.10.1", WanRxBytes: 500, WanTxBytes: 100},
		},
		Protocols: []DeviceProtoDelta{
			{IP: "10.100.10.1", Protocol: "TCP", RxBytes: 500, TxBytes: 100},
		},
	}); err != nil {
		t.Fatalf("RecordTraffic 2: %v", err)
	}

	ov, err := st.GetOverviewUsage(now.Unix()-60, now.Unix()+60)
	if err != nil {
		t.Fatalf("GetOverviewUsage: %v", err)
	}
	if ov.WanRxBytes != 1500 || ov.WanTxBytes != 300 || ov.LanRxBytes != 50 {
		t.Fatalf("unexpected overview usage: %+v", ov)
	}

	// Verify burst-averaging rate math uses full bucket_seconds (60s for 1m tier).
	pts, err := st.QueryRouterTraffic(now.Unix()-60, now.Unix()+60, 60)
	if err != nil {
		t.Fatalf("QueryRouterTraffic: %v", err)
	}
	if len(pts) != 1 || pts[0].BucketSeconds != 60 || pts[0].WanRxBytes != 1500 || pts[0].ActiveDevices != 3 {
		t.Fatalf("unexpected router points: %+v", pts)
	}

	det, err := st.GetDeviceDetailUsage("10.100.10.1", now.Unix()-60, now.Unix()+60)
	if err != nil {
		t.Fatalf("GetDeviceDetailUsage: %v", err)
	}
	if det.WanRxBytes != 1300 || det.Protocols["TCP"].RxBytes != 1300 {
		t.Fatalf("unexpected device detail: %+v", det)
	}

	talkers, err := st.GetTopTalkers(now.Unix()-60, now.Unix()+60, 5, true)
	if err != nil {
		t.Fatalf("GetTopTalkers: %v", err)
	}
	if len(talkers) != 2 || talkers[0].IP != "10.100.10.1" {
		t.Fatalf("unexpected top talkers: %+v", talkers)
	}
}

func TestScheduleUpdatePreservesCreatedAt(t *testing.T) {
	st := openTestStore(t)
	created, err := st.UpsertSchedule(TagSchedule{
		Name:        "Bedtime",
		TargetType:  "tag",
		TargetValue: "kids",
		Tag:         "paused",
		Action:      "add",
		DaysOfWeek:  []int{0, 1, 2, 3, 4},
		StartTime:   "21:00",
		EndTime:     "07:00",
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}
	if created.CreatedAt.IsZero() {
		t.Fatal("expected non-zero CreatedAt")
	}

	updated, err := st.UpsertSchedule(TagSchedule{
		ID:          created.ID,
		Name:        "Bedtime Updated",
		TargetType:  "tag",
		TargetValue: "kids",
		Tag:         "paused",
		Action:      "add",
		DaysOfWeek:  []int{0, 1, 2, 3, 4, 5, 6},
		StartTime:   "22:00",
		EndTime:     "06:30",
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("update schedule: %v", err)
	}
	if updated.CreatedAt.Unix() != created.CreatedAt.Unix() {
		t.Fatalf("CreatedAt changed on update: got %v, want %v", updated.CreatedAt, created.CreatedAt)
	}
}

func TestSessionsAndEvents(t *testing.T) {
	st := openTestStore(t)
	now := time.Now()
	if err := st.RevokeSession("tok-123", now.Add(time.Hour)); err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}
	if !st.IsSessionRevoked("tok-123", now) {
		t.Fatal("expected tok-123 to be revoked")
	}
	if st.IsSessionRevoked("tok-123", now.Add(2*time.Hour)) {
		t.Fatal("expected tok-123 revocation to expire")
	}

	id, err := st.RecordEvent(events.Event{
		Timestamp: now,
		Kind:      events.KindWanTransition,
		Severity:  events.SeverityWarn,
		Title:     "WAN degraded",
		Message:   "packet loss",
		Target:    "wan",
	})
	if err != nil || id == 0 {
		t.Fatalf("RecordEvent failed: id=%d err=%v", id, err)
	}
	evs, err := st.ListEvents(10, string(events.KindWanTransition))
	if err != nil || len(evs) != 1 || evs[0].Title != "WAN degraded" {
		t.Fatalf("unexpected events: %+v err=%v", evs, err)
	}
}
