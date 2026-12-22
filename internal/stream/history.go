package stream

import "slices"

// history keeps the newest events of a session. A limit of 0 is no limit.
type history struct {
	maxEvents int
	maxBytes  int64

	events  []*Event
	bytes   int64
	evicted uint64
}

func (h *history) add(evt *Event) {
	size := evt.Size()
	h.events = append(h.events, evt)
	h.bytes += size
	if h.maxEvents > 0 && len(h.events) > h.maxEvents {
		h.evictOldest()
	}
	if size == 0 {
		return
	}
	// Keep the newest event even when it is larger than the byte limit.
	for h.maxBytes > 0 && h.bytes > h.maxBytes && len(h.events) > 1 {
		h.evictOldest()
	}
}

func (h *history) evictOldest() {
	h.bytes -= h.events[0].Size()
	h.events[0] = nil
	h.events = h.events[1:]
	h.evicted++
}

func (h *history) snapshot() []*Event {
	return slices.Clone(h.events)
}
