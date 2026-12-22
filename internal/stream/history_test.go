package stream

import (
	"context"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/bytesize"
)

func payload(n int) *Event {
	return &Event{Payload: make([]byte, n)}
}

func TestHistoryEvictsToStayWithinItsByteBudget(t *testing.T) {
	h := history{maxEvents: 16, maxBytes: 100}
	for range 8 {
		h.add(payload(30))
	}

	if got := len(h.events); got != 3 {
		t.Fatalf("count = %d, want 3", got)
	}
	if h.bytes > 100 {
		t.Fatalf("bytes = %d, want at most 100", h.bytes)
	}
	if h.evicted != 5 {
		t.Fatalf("evicted = %d, want 5", h.evicted)
	}
}

func TestHistoryKeepsAnEventLargerThanTheBudget(t *testing.T) {
	h := history{maxEvents: 16, maxBytes: 100}
	h.add(payload(50))
	h.add(payload(4096))

	if got := len(h.events); got != 1 {
		t.Fatalf("count = %d, want 1", got)
	}
	if got := len(h.snapshot()[0].Payload); got != 4096 {
		t.Fatalf("kept an event of %d bytes, want the newest", got)
	}
}

func TestHistoryWithoutAByteBudgetKeepsEverythingItHolds(t *testing.T) {
	h := history{maxEvents: 4}
	for range 4 {
		h.add(payload(1 << 20))
	}
	if got := len(h.events); got != 4 {
		t.Fatalf("count = %d, want 4", got)
	}
}

func TestHistoryStillEvictsOnCount(t *testing.T) {
	h := history{maxEvents: 2}
	for i := range 5 {
		h.add(&Event{Payload: []byte{byte(i)}})
	}
	snap := h.snapshot()
	if len(snap) != 2 || snap[0].Payload[0] != 3 || snap[1].Payload[0] != 4 {
		t.Fatalf("snapshot = %v, want the last two events", snap)
	}
}

func TestHistoryWithoutLimitsKeepsEverything(t *testing.T) {
	var h history
	for i := range 5000 {
		h.add(&Event{Sequence: uint64(i), Payload: []byte("x")})
	}
	snap := h.snapshot()
	if len(snap) != 5000 || snap[0].Sequence != 0 || h.evicted != 0 {
		t.Fatalf("kept %d events, evicted %d, want all 5000", len(snap), h.evicted)
	}
}

func TestSessionCountsEachDirection(t *testing.T) {
	s := NewSession(t.Context(), KindWebSocket, Config{MaxEvents: 2})
	for _, dir := range []Direction{DirNA, DirSend, DirReceive, DirReceive, DirSend, DirReceive, DirNA} {
		s.Publish(&Event{Direction: dir})
	}
	got := s.StatsSnapshot()
	if got.Sent != 2 || got.Received != 3 || got.EventsTotal != 7 || got.Evicted != 5 {
		t.Fatalf("stats = %+v, want 2 sent, 3 received, 7 in all and 5 evicted", got)
	}
}

func TestSessionReportsEvictedEvents(t *testing.T) {
	s := NewSession(context.Background(), KindSSE, Config{MaxEvents: 8, MaxBytes: bytesize.Of(100)})
	for range 8 {
		s.Publish(payload(40))
	}
	if got := s.StatsSnapshot().Evicted; got == 0 {
		t.Fatal("Evicted = 0, want the discarded events to be counted")
	}
}

func TestSessionByteBudgetDefaultsAndOptsOut(t *testing.T) {
	tests := []struct {
		name string
		raw  bytesize.Budget
		want int64
	}{
		{name: "unset takes the default", want: DefaultMaxBytes},
		{name: "explicit budget", raw: bytesize.Of(4096), want: 4096},
		{name: "an unlimited budget removes it", raw: bytesize.Unlimited(), want: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.raw.Or(DefaultMaxBytes); got != tt.want {
				t.Fatalf("MaxBytes = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestHistoryKeepsAnOversizedEventBehindAWeightlessOne(t *testing.T) {
	h := history{maxEvents: 16, maxBytes: 100}
	h.add(payload(4096))
	h.add(&Event{Kind: KindSSE})

	snap := h.snapshot()
	if len(snap) != 2 {
		t.Fatalf("snapshot holds %d events, want both", len(snap))
	}
	if got := len(snap[0].Payload); got != 4096 {
		t.Fatalf("the oversized event kept %d bytes, want 4096", got)
	}
	if h.evicted != 0 {
		t.Fatalf("evicted = %d, want a payload-free event to evict nothing", h.evicted)
	}
}

func TestHistoryCountsEventsThatCarryNoPayload(t *testing.T) {
	comment := func(n int) *Event {
		return &Event{Kind: KindSSE, SSE: SSEMetadata{Comment: strings.Repeat("x", n)}}
	}

	h := history{maxEvents: 64, maxBytes: 100}
	for range 8 {
		h.add(comment(30))
	}

	if len(h.events) != 3 {
		t.Fatalf("count = %d, want the buffer to evict down to its budget", len(h.events))
	}
	if h.bytes > 100 {
		t.Fatalf("bytes = %d, want at most 100", h.bytes)
	}
	if h.evicted != 5 {
		t.Fatalf("evicted = %d, want 5", h.evicted)
	}
}

func TestEventSizeCountsEveryRetainedField(t *testing.T) {
	evt := &Event{
		Payload:  []byte("ab"),
		Metadata: map[string]string{"k": "vv"},
		SSE:      SSEMetadata{Name: "nnn", ID: "i", Comment: "cccc"},
		WS:       WSMetadata{Reason: "rr"},
	}
	if got := evt.Size(); got != 15 {
		t.Fatalf("Size() = %d, want 15", got)
	}
	if got := (*Event)(nil).Size(); got != 0 {
		t.Fatalf("nil Size() = %d, want 0", got)
	}
}
