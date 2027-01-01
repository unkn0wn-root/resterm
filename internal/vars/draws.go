package vars

import (
	"slices"
	"sync"
	"time"

	"github.com/unkn0wn-root/resterm/internal/vars/dynamic"
)

// Draws caches random values and timestamps per placeholder. Re-evaluating
// the rest of the declaration lets scripts and patches change its inputs.
// The zero value disables caching.
type Draws struct {
	log  *drawLog
	keep bool
}

type drawLog struct {
	mu    sync.Mutex
	taken map[drawKey]*taken
}

type drawKey struct {
	variable variableKey
	off      int
}

type taken struct {
	texts []string
	times []time.Time
	keep  bool
}

func NewDraws() Draws {
	return Draws{log: &drawLog{taken: make(map[drawKey]*taken)}}
}

// Keep marks values read through the returned view for reuse across iterations.
func (d Draws) Keep() Draws {
	d.keep = true
	return d
}

// Next starts a new iteration with only the values marked by Keep.
func (d Draws) Next() Draws {
	next := NewDraws()
	d.log.mu.Lock()
	defer d.log.mu.Unlock()
	for key, t := range d.log.taken {
		if t.keep {
			next.log.taken[key] = &taken{texts: slices.Clone(t.texts), times: slices.Clone(t.times), keep: true}
		}
	}
	return next
}

func (d Draws) at(key drawKey) *Draw {
	if d.log == nil {
		return nil
	}
	return &Draw{log: d.log, key: key, keep: d.keep}
}

// Draw replays results in call order so uuid() + uuid() keeps the same
// two distinct IDs across evaluations. A nil Draw generates fresh values.
type Draw struct {
	log        *drawLog
	key        drawKey
	keep       bool
	text, time int
}

// Helper renders a dynamic helper such as $uuid.
func (d *Draw) Helper(name string) (string, error) {
	if d == nil {
		return dynamic.Resolve(name)
	}
	t := d.lock()
	defer d.log.mu.Unlock()
	return replay(&t.texts, &d.text, func() (string, error) { return dynamic.Resolve(name) })
}

func (d *Draw) UUID() (string, error) { return d.Helper("$uuid") }

func (d *Draw) Now() time.Time {
	if d == nil {
		return time.Now()
	}
	t := d.lock()
	defer d.log.mu.Unlock()
	now, _ := replay(&t.times, &d.time, func() (time.Time, error) { return time.Now(), nil })
	return now
}

func (d *Draw) lock() *taken {
	d.log.mu.Lock()
	t, ok := d.log.taken[d.key]
	if !ok {
		t = &taken{}
		d.log.taken[d.key] = t
	}
	t.keep = t.keep || d.keep
	return t
}

func replay[T any](vals *[]T, i *int, take func() (T, error)) (T, error) {
	if *i == len(*vals) {
		val, err := take()
		if err != nil {
			return val, err
		}
		*vals = append(*vals, val)
	}
	*i++
	return (*vals)[*i-1], nil
}
