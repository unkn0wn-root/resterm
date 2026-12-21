package runtime

import (
	"runtime"
	"sync"
	"weak"

	"github.com/unkn0wn-root/resterm/internal/restfile"
)

type ConstKey struct {
	Name string
	Text string
}

// Constants keeps @const helper values per document, so a reparsed file gets new ones.
type Constants struct {
	mu   sync.Mutex
	docs map[weak.Pointer[restfile.Document]]map[ConstKey]string
}

func NewConstants() *Constants {
	return &Constants{docs: make(map[weak.Pointer[restfile.Document]]map[ConstKey]string)}
}

// The returned map is shared and must not be changed.
func (c *Constants) Helpers(doc *restfile.Document) (map[ConstKey]string, bool) {
	if c == nil || doc == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.docs[weak.Make(doc)]
	return v, ok
}

// The first values pinned win, so concurrent runs of a document agree.
func (c *Constants) PinHelpers(doc *restfile.Document, values map[ConstKey]string) map[ConstKey]string {
	if c == nil || doc == nil {
		return values
	}
	key := weak.Make(doc)
	c.mu.Lock()
	defer c.mu.Unlock()
	if kept, ok := c.docs[key]; ok {
		return kept
	}
	if c.docs == nil {
		c.docs = make(map[weak.Pointer[restfile.Document]]map[ConstKey]string)
	}
	c.docs[key] = values
	runtime.AddCleanup(doc, c.forget, key)
	return values
}

func (c *Constants) forget(key weak.Pointer[restfile.Document]) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.docs, key)
}
