package events

import (
	"encoding/json"
	"testing"
	"time"
)

func TestPublishOnlyToProjectSubscribers(t *testing.T) {
	h := NewHub()
	a, cancelA := h.Subscribe(1)
	defer cancelA()
	b, cancelB := h.Subscribe(2)
	defer cancelB()

	h.Publish(1, "task", map[string]int{"id": 7})

	select {
	case raw := <-a:
		var ev struct {
			Type string         `json:"type"`
			Data map[string]int `json:"data"`
		}
		if err := json.Unmarshal(raw, &ev); err != nil || ev.Type != "task" || ev.Data["id"] != 7 {
			t.Fatalf("event = %s (%v)", raw, err)
		}
	case <-time.After(time.Second):
		t.Fatal("the subscriber of project 1 received nothing")
	}
	select {
	case raw := <-b:
		t.Fatalf("the subscriber of project 2 received %s", raw)
	default:
	}
}

func TestCancelClosesChannel(t *testing.T) {
	h := NewHub()
	ch, cancel := h.Subscribe(1)
	cancel()
	cancel() // the second time it must not panic
	if _, ok := <-ch; ok {
		t.Fatal("the channel should have been closed")
	}
	h.Publish(1, "task", nil) // without subscribers: it must not panic
}

func TestSlowSubscriberDoesNotBlock(t *testing.T) {
	h := NewHub()
	ch, cancel := h.Subscribe(1)
	defer cancel()
	finished := make(chan struct{})
	go func() {
		for i := 0; i < buffer*3; i++ { // nobody reads
			h.Publish(1, "message", i)
		}
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("Publish blocked because of a slow subscriber")
	}
	// the slow subscriber receives what was in the buffer, then the channel closes (the SSE stream ends,
	// the browser reconnects and reloads everything); a new subscriber works normally
	n := 0
	for range ch {
		n++
	}
	if n != buffer {
		t.Fatalf("in buffer: %d, want %d", n, buffer)
	}
	fresh, cancelFresh := h.Subscribe(1)
	defer cancelFresh()
	h.Publish(1, "task", 1)
	if len(fresh) != 1 {
		t.Fatal("the new subscriber did not receive the event")
	}
}

func TestPublishAppReachesOnlyStreamZero(t *testing.T) {
	h := NewHub()
	app, cancelApp := h.Subscribe(AppStream)
	defer cancelApp()
	proj, cancelProj := h.Subscribe(1)
	defer cancelProj()

	h.PublishApp("mods", map[string]int{"n": 1})

	select {
	case raw := <-app:
		var ev struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &ev); err != nil || ev.Type != "mods" {
			t.Fatalf("event = %s (%v)", raw, err)
		}
	case <-time.After(time.Second):
		t.Fatal("the app stream received nothing")
	}
	select {
	case raw := <-proj:
		t.Fatalf("a project subscriber received %s", raw)
	default:
	}
}

func TestProjectsEventCoalesced(t *testing.T) {
	h := NewHub()
	h.projectsDelay = 200 * time.Millisecond
	app, cancel := h.Subscribe(AppStream)
	defer cancel()

	// three changes of project 5 in a short time -> a single "projects" event
	for i := 0; i < 3; i++ {
		h.Publish(5, "task", map[string]int{"id": i})
		time.Sleep(30 * time.Millisecond)
	}
	// a type that is not in the list does not schedule anything
	h.Publish(6, "message", nil)

	var got []string
	timeout := time.After(1500 * time.Millisecond)
	quiet := time.After(700 * time.Millisecond)
loop:
	for {
		select {
		case raw := <-app:
			got = append(got, string(raw))
		case <-quiet:
			break loop
		case <-timeout:
			break loop
		}
	}
	if len(got) != 1 {
		t.Fatalf("got %d events on the app stream: %v", len(got), got)
	}
	var ev struct {
		Type string `json:"type"`
		Data struct {
			ProjectID int64 `json:"projectId"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(got[0]), &ev); err != nil || ev.Type != "projects" || ev.Data.ProjectID != 5 {
		t.Fatalf("event = %s (%v)", got[0], err)
	}

	// after it fired, a new change schedules a new event
	h.Publish(5, "agent", nil)
	select {
	case <-app:
	case <-time.After(time.Second):
		t.Fatal("no second projects event after the first one fired")
	}
}

// The requests that change the "needs you" count (a mod, a linked project's work, a library card) also
// reach the app stream as a coalesced "projects" event.
func TestNeedsYouTypesScheduleProjects(t *testing.T) {
	for _, typ := range []string{"mod_request", "project_request", "library"} {
		h := NewHub()
		h.projectsDelay = 20 * time.Millisecond
		app, cancel := h.Subscribe(AppStream)
		h.Publish(3, typ, nil)
		select {
		case raw := <-app:
			var ev struct {
				Type string `json:"type"`
				Data struct {
					ProjectID int64 `json:"projectId"`
				} `json:"data"`
			}
			if err := json.Unmarshal(raw, &ev); err != nil || ev.Type != "projects" || ev.Data.ProjectID != 3 {
				t.Fatalf("%s: event = %s (%v)", typ, raw, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s: no projects event", typ)
		}
		cancel()
	}
}
