// Package events sends live notifications to the browsers open on a
// project: task changed, new message, agent started/stopped. The transport is SSE (in web).
package events

import (
	"encoding/json"
	"sync"
	"time"
)

// buffer: how many events a subscriber may have waiting before we lose any.
const buffer = 64

// AppStream is the stream id of the app-level stream (GET /api/events): events that
// are not about one project. Project ids start at 1, so 0 is free.
const AppStream int64 = 0

// projectsDelay is how long changes of one project are gathered into a single "projects" event.
const projectsDelay = time.Second

// projectChanges are the event types that change what the project list shows
// (status, counters, "needs you"); each one also feeds the coalesced "projects" event.
var projectChanges = map[string]bool{
	"project": true, "task": true, "agent": true, "access": true,
	"question": true, "mcp_request": true, "agent_request": true,
	"mod_request": true, "project_request": true, "library": true,
}

type Hub struct {
	mu   sync.Mutex
	subs map[int64]map[chan []byte]struct{}

	// pending holds the projects that already have a "projects" event scheduled.
	pending       map[int64]bool
	projectsDelay time.Duration // a field so tests can shorten it
}

func NewHub() *Hub {
	return &Hub{
		subs:          map[int64]map[chan []byte]struct{}{},
		pending:       map[int64]bool{},
		projectsDelay: projectsDelay,
	}
}

// PublishApp sends an event to the app-level stream only.
func (h *Hub) PublishApp(typ string, data any) {
	h.Publish(AppStream, typ, data)
}

// scheduleProjects makes sure one {"projects", projectId} event reaches the app stream within
// projectsDelay. Many changes of the same project in that time give a single event.
func (h *Hub) scheduleProjects(projectID int64) {
	h.mu.Lock()
	if h.pending[projectID] {
		h.mu.Unlock()
		return
	}
	h.pending[projectID] = true
	delay := h.projectsDelay
	h.mu.Unlock()
	// The timer runs without h.mu: PublishApp takes the lock itself.
	time.AfterFunc(delay, func() {
		h.mu.Lock()
		delete(h.pending, projectID)
		h.mu.Unlock()
		h.PublishApp("projects", map[string]int64{"projectId": projectID})
	})
}

// Publish sends {type, data} to the project's subscribers. It never blocks:
// a subscriber with a full buffer (a browser that no longer reads: dead connection, frozen tab) is removed and
// its channel closed, so the SSE stream ends; the browser reconnects and reloads the full
// state. Before, it lost the event silently and the chat was left with "queued" messages.
func (h *Hub) Publish(projectID int64, typ string, data any) {
	payload, err := json.Marshal(map[string]any{"type": typ, "data": data})
	if err != nil {
		return
	}
	h.mu.Lock()
	for ch := range h.subs[projectID] {
		select {
		case ch <- payload:
		default:
			h.remove(projectID, ch)
		}
	}
	h.mu.Unlock()
	if projectID > AppStream && projectChanges[typ] {
		h.scheduleProjects(projectID)
	}
}

// PublishAll sends {type, data} to the subscribers of every project (e.g. the appearance changed:
// each open page reloads it). Same rules as Publish: it never blocks.
func (h *Hub) PublishAll(typ string, data any) {
	payload, err := json.Marshal(map[string]any{"type": typ, "data": data})
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for pid, set := range h.subs {
		for ch := range set {
			select {
			case ch <- payload:
			default:
				h.remove(pid, ch)
			}
		}
	}
}

// remove removes the subscriber and closes its channel; called under h.mu.
// Only whoever finds it in the map closes it, so it is not closed twice.
func (h *Hub) remove(projectID int64, ch chan []byte) {
	if _, ok := h.subs[projectID][ch]; !ok {
		return
	}
	delete(h.subs[projectID], ch)
	if len(h.subs[projectID]) == 0 {
		delete(h.subs, projectID)
	}
	close(ch)
}

// Subscribe registers a subscriber. The returned function removes it and closes
// the channel; it is safe to call several times (also after Publish removed it).
func (h *Hub) Subscribe(projectID int64) (<-chan []byte, func()) {
	ch := make(chan []byte, buffer)
	h.mu.Lock()
	if h.subs[projectID] == nil {
		h.subs[projectID] = map[chan []byte]struct{}{}
	}
	h.subs[projectID][ch] = struct{}{}
	h.mu.Unlock()
	cancel := func() {
		h.mu.Lock()
		h.remove(projectID, ch)
		h.mu.Unlock()
	}
	return ch, cancel
}
