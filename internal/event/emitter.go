// Package event provides a tiny, concurrency-safe event emitter used by the
// client to notify subscribers of connection and message events.
package event

import "sync"

// Handler receives emitted event payloads.
type Handler func(args ...interface{})

// Emitter dispatches named events to registered handlers.
type Emitter struct {
	mu       sync.RWMutex
	handlers map[string][]Handler
}

// NewEmitter creates an empty emitter.
func NewEmitter() *Emitter {
	return &Emitter{handlers: make(map[string][]Handler)}
}

// On registers a handler for the named event.
func (e *Emitter) On(name string, h Handler) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.handlers[name] = append(e.handlers[name], h)
}

// Emit invokes all handlers registered for name. Handlers run synchronously and
// in registration order.
func (e *Emitter) Emit(name string, args ...interface{}) {
	e.mu.RLock()
	hs := make([]Handler, len(e.handlers[name]))
	copy(hs, e.handlers[name])
	e.mu.RUnlock()
	for _, h := range hs {
		h(args...)
	}
}
