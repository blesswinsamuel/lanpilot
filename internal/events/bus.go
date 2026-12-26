package events

import (
	"sync"
	"time"
)

// Severity describes the urgency of a system or network event.
type Severity string

const (
	SeverityInfo  Severity = "info"
	SeverityWarn  Severity = "warn"
	SeverityError Severity = "error"
)

// Kind identifies the category of an event emitted on the bus.
type Kind string

const (
	KindDeviceJoined  Kind = "device_joined"
	KindWanTransition Kind = "wan_transition"
	KindDDNSUpdate    Kind = "ddns_update"
	KindPolicyReload  Kind = "policy_reload"
	KindSystemAlert   Kind = "system_alert"
)

// Event represents a notable control-plane or network occurrence.
type Event struct {
	ID        int64     `json:"id"`
	Timestamp time.Time `json:"timestamp"`
	Kind      Kind      `json:"kind"`
	Severity  Severity  `json:"severity"`
	Title     string    `json:"title"`
	Message   string    `json:"message"`
	Target    string    `json:"target,omitempty"`
}

// Recorder persists emitted events.
type Recorder interface {
	RecordEvent(ev Event) (int64, error)
}

// Bus is a lightweight, non-blocking in-process pub/sub bus for Event notifications.
type Bus struct {
	mu       sync.RWMutex
	subs     map[uint64]chan Event
	nextID   uint64
	recorder Recorder
}

// NewBus creates a new Event Bus.
func NewBus() *Bus {
	return &Bus{
		subs: make(map[uint64]chan Event),
	}
}

// SetRecorder attaches an optional persistent store for emitted events.
func (b *Bus) SetRecorder(r Recorder) {
	b.mu.Lock()
	b.recorder = r
	b.mu.Unlock()
}

// Subscribe returns a buffered channel receiving future events and an unsubscribe function.
func (b *Bus) Subscribe(buffer int) (<-chan Event, func()) {
	if buffer <= 0 {
		buffer = 32
	}
	ch := make(chan Event, buffer)
	b.mu.Lock()
	id := b.nextID
	b.nextID++
	b.subs[id] = ch
	b.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			b.mu.Lock()
			if c, ok := b.subs[id]; ok {
				delete(b.subs, id)
				close(c)
			}
			b.mu.Unlock()
		})
	}
	return ch, unsub
}

// Publish records (if configured) and broadcasts an event to all subscribers without blocking.
func (b *Bus) Publish(ev Event) Event {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}
	if ev.Severity == "" {
		ev.Severity = SeverityInfo
	}

	b.mu.RLock()
	rec := b.recorder
	b.mu.RUnlock()

	if rec != nil {
		if id, err := rec.RecordEvent(ev); err == nil {
			ev.ID = id
		}
	}

	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, ch := range b.subs {
		select {
		case ch <- ev:
		default:
			// Drop oldest-unread? Non-blocking drop keeps producers fast.
		}
	}
	return ev
}
