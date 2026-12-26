package policy

import (
	"context"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/blesswinsamuel/lanpilot/internal/store"
)

// ComputeTagOverrides expands active SQLite overrides and currently active schedules
// into concrete TagOverride directives for the given configured devices.
func ComputeTagOverrides(
	now time.Time,
	configDevs []Device,
	schedules []store.TagSchedule,
	overrides []store.DeviceOverride,
) []TagOverride {
	var out []TagOverride

	for _, sched := range schedules {
		if !sched.IsActiveAt(now) {
			continue
		}
		if sched.TargetType == "device" {
			tv := strings.ToLower(strings.TrimSpace(sched.TargetValue))
			matched := false
			for _, d := range configDevs {
				if strings.ToLower(d.ID) == tv || strings.ToLower(d.MAC) == tv || d.IP == tv {
					out = append(out, TagOverride{MAC: d.MAC, IP: d.IP, Tag: sched.Tag, Action: sched.Action})
					matched = true
				}
			}
			if !matched {
				if _, err := net.ParseMAC(tv); err == nil {
					out = append(out, TagOverride{MAC: tv, Tag: sched.Tag, Action: sched.Action})
				} else {
					out = append(out, TagOverride{IP: tv, Tag: sched.Tag, Action: sched.Action})
				}
			}
		} else if sched.TargetType == "tag" {
			wantTag := strings.ToLower(strings.TrimSpace(sched.TargetValue))
			for _, d := range configDevs {
				for _, t := range d.Tags {
					if strings.ToLower(t) == wantTag {
						out = append(out, TagOverride{MAC: d.MAC, IP: d.IP, Tag: sched.Tag, Action: sched.Action})
						break
					}
				}
			}
		}
	}

	for _, ov := range overrides {
		out = append(out, TagOverride{MAC: ov.MAC, IP: ov.IP, Tag: ov.Tag, Action: ov.Action})
	}
	return out
}

// Scheduler wakes at the exact next override expiration or schedule transition boundary,
// eliminating unnecessary 30s polling loops.
type Scheduler struct {
	store  *store.Store
	mgr    *Manager
	wakeCh chan struct{}
}

func NewScheduler(st *store.Store, mgr *Manager) *Scheduler {
	return &Scheduler{
		store:  st,
		mgr:    mgr,
		wakeCh: make(chan struct{}, 1),
	}
}

// Notify forces immediate recalculation of the next wake time (e.g. after override/schedule edits).
func (sc *Scheduler) Notify() {
	select {
	case sc.wakeCh <- struct{}{}:
	default:
	}
}

func (sc *Scheduler) nextWake(now time.Time) time.Duration {
	const fallbackMax = 5 * time.Minute
	var earliest time.Time

	if exp := sc.store.NextOverrideExpiry(now); !exp.IsZero() {
		earliest = exp
	}
	if schedules, err := sc.store.ListSchedules(); err == nil {
		for _, s := range schedules {
			t := s.NextTransition(now)
			if !t.IsZero() && (earliest.IsZero() || t.Before(earliest)) {
				earliest = t
			}
		}
	}

	if earliest.IsZero() {
		return fallbackMax
	}
	// Small 200ms cushion so wall clock is cleanly past the transition edge when we wake.
	wait := time.Until(earliest) + 200*time.Millisecond
	if wait < 250*time.Millisecond {
		wait = 250 * time.Millisecond
	}
	if wait > fallbackMax {
		wait = fallbackMax
	}
	return wait
}

// Run loops until ctx is cancelled, purging expired overrides and applying policy changes on boundaries.
func (sc *Scheduler) Run(ctx context.Context) {
	if sc.store == nil || sc.mgr == nil {
		return
	}
	for {
		wait := sc.nextWake(time.Now())
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-sc.wakeCh:
			timer.Stop()
		case <-timer.C:
			now := time.Now()
			if sc.store.HasExpiredOverrides(now) {
				if n, err := sc.store.PurgeExpiredOverrides(now); err == nil && n > 0 {
					slog.Info("expired runtime overrides", "count", n)
				}
			}
			if err := sc.mgr.ApplyRuntimeChanges(); err != nil {
				slog.Warn("scheduled policy apply failed", "err", err)
			}
		}
	}
}
