package web

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"hobstack/internal/appprefs"
)

func TestFeedbackDue(t *testing.T) {
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	off := false
	past, future := now.Add(-time.Minute), now.Add(time.Hour)

	// the first check only sets the date, a week ahead
	due, next := feedbackDue(appprefs.Prefs{}, now)
	if due || next == nil || !next.Equal(now.Add(feedbackEvery)) {
		t.Fatalf("first check: %v %v", due, next)
	}
	cases := []struct {
		name string
		p    appprefs.Prefs
		want bool
	}{
		{"not yet", appprefs.Prefs{FeedbackNext: &future}, false},
		{"due", appprefs.Prefs{FeedbackNext: &past}, true},
		{"exactly now", appprefs.Prefs{FeedbackNext: &now}, true},
		{"turned off", appprefs.Prefs{FeedbackNext: &past, FeedbackAsk: &off}, false},
	}
	for _, c := range cases {
		if due, next := feedbackDue(c.p, now); due != c.want || next != nil {
			t.Errorf("%s: %v %v", c.name, due, next)
		}
	}
}

func TestFeedbackAPI(t *testing.T) {
	e := setup(t)
	if code, _ := e.do(t, "GET", "/api/feedback", nil); code != http.StatusServiceUnavailable {
		t.Fatalf("without the app: %d", code)
	}
	e, _ = appEnv(t)
	get := func(method string, body any) map[string]any {
		t.Helper()
		code, raw := e.do(t, method, "/api/feedback", body)
		if code != http.StatusOK {
			t.Fatalf("%s: %d %s", method, code, raw)
		}
		var st map[string]any
		json.Unmarshal(raw, &st)
		return st
	}
	st := get("GET", nil)
	if st["due"] != false || st["ask"] != true || st["repo"] == "" {
		t.Fatalf("first: %v", st)
	}
	root := e.srv.prefsRoot()
	p := appprefs.Load(root)
	if p.FeedbackNext == nil || time.Until(*p.FeedbackNext) < 6*24*time.Hour {
		t.Fatalf("next not set a week ahead: %v", p.FeedbackNext)
	}
	// a week later it is due; snooze puts it off again
	past := time.Now().Add(-time.Minute)
	appprefs.Update(root, func(p *appprefs.Prefs) { p.FeedbackNext = &past })
	if st = get("GET", nil); st["due"] != true {
		t.Fatalf("due: %v", st)
	}
	if st = get("PUT", map[string]any{"snooze": true}); st["due"] != false {
		t.Fatalf("after snooze: %v", st)
	}
	// turned off: never due
	appprefs.Update(root, func(p *appprefs.Prefs) { p.FeedbackNext = &past })
	if st = get("PUT", map[string]any{"ask": false}); st["due"] != false || st["ask"] != false {
		t.Fatalf("off: %v", st)
	}
	if st = get("PUT", map[string]any{"ask": true}); st["due"] != true || st["ask"] != true {
		t.Fatalf("on again: %v", st)
	}
}
