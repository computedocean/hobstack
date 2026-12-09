package web

import (
	"fmt"
	"net/http"
	"time"

	"hobstack/internal/events"
)

func sseHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
}

// streamRun sends a run's events: the whole history, then live until the end.
func (s *Server) streamRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.runs.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming not supported")
		return
	}
	sseHeaders(w)

	replay, ch, done := run.Subscribe()
	for _, line := range replay {
		fmt.Fprintf(w, "data: %s\n\n", line)
	}
	flusher.Flush()
	if done {
		return
	}
	defer run.Unsubscribe(ch)

	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case line, ok := <-ch:
			if !ok {
				return
			}
			fmt.Fprintf(w, "data: %s\n\n", line)
			flusher.Flush()
		}
	}
}

// projectEvents sends a project's changes (task, message, agent, project).
// The UI reloads the full state on reconnect, so we do not send history.
func (s *Server) projectEvents(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	if _, err := s.st.GetProject(id); err != nil {
		fail(w, err)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming not supported")
		return
	}
	sseHeaders(w)
	ch, cancel := s.hub.Subscribe(id)
	defer cancel()
	s.streamLoop(w, r, flusher, ch)
}

// appEvents is the app-level stream (not tied to a project): changes of the project list,
// appearance, mods. Like projectEvents, the page reloads its state on reconnect.
func (s *Server) appEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming not supported")
		return
	}
	sseHeaders(w)
	ch, cancel := s.hub.Subscribe(events.AppStream)
	defer cancel()
	s.streamLoop(w, r, flusher, ch)
}

// streamLoop writes ": connected", then the hub's events and a ping every 15 s until the client leaves
// or the hub closes the channel (a subscriber that did not read).
func (s *Server) streamLoop(w http.ResponseWriter, r *http.Request, flusher http.Flusher, ch <-chan []byte) {
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			// a real event, not a comment: the browser sees it and knows the stream is alive
			// (without it, a connection dead in silence leaves the page without updates)
			fmt.Fprint(w, "data: {\"type\":\"ping\"}\n\n")
			flusher.Flush()
		case payload, ok := <-ch:
			if !ok {
				return
			}
			fmt.Fprintf(w, "data: %s\n\n", payload)
			flusher.Flush()
		}
	}
}
