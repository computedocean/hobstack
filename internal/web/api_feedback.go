package web

import (
	"net/http"
	"runtime"
	"time"

	"hobstack/internal/appprefs"
	"hobstack/internal/config"
)

// feedbackEvery: how often the feedback popup asks (and how long Later / Send put it off).
const feedbackEvery = 7 * 24 * time.Hour

// feedbackDue decides whether the popup shows now. The first check only sets the next date (nothing on day one);
// next is what to save (nil = unchanged).
func feedbackDue(p appprefs.Prefs, now time.Time) (due bool, next *time.Time) {
	if p.FeedbackNext == nil {
		n := now.Add(feedbackEvery)
		return false, &n
	}
	ask := p.FeedbackAsk == nil || *p.FeedbackAsk
	return ask && !now.Before(*p.FeedbackNext), nil
}

// getFeedback: GET /api/feedback {due, ask, repo, version, os}
func (s *Server) getFeedback(w http.ResponseWriter, r *http.Request) {
	root := s.prefsRoot()
	if root == "" {
		writeErr(w, http.StatusServiceUnavailable, "feedback is not available")
		return
	}
	p := appprefs.Load(root)
	due, next := feedbackDue(p, time.Now())
	if next != nil {
		if err := appprefs.Update(root, func(p *appprefs.Prefs) {
			if p.FeedbackNext == nil {
				p.FeedbackNext = next
			}
		}); err != nil {
			fail(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"due":     due,
		"ask":     p.FeedbackAsk == nil || *p.FeedbackAsk,
		"repo":    config.UpdateRepo,
		"version": config.Version,
		"os":      runtime.GOOS,
	})
}

// putFeedback: PUT /api/feedback {ask?, snooze?}: turns the weekly prompt on / off; snooze = ask again in a week.
func (s *Server) putFeedback(w http.ResponseWriter, r *http.Request) {
	root := s.prefsRoot()
	if root == "" {
		writeErr(w, http.StatusServiceUnavailable, "feedback is not available")
		return
	}
	var in struct {
		Ask    *bool `json:"ask"`
		Snooze bool  `json:"snooze"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	err := appprefs.Update(root, func(p *appprefs.Prefs) {
		if in.Ask != nil {
			p.FeedbackAsk = in.Ask
		}
		if in.Snooze {
			n := time.Now().Add(feedbackEvery)
			p.FeedbackNext = &n
		}
	})
	if err != nil {
		fail(w, err)
		return
	}
	s.getFeedback(w, r)
}
