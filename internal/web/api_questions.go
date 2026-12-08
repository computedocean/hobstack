package web

import (
	"errors"
	"net/http"
	"strings"

	"hobstack/internal/store"
)

func (s *Server) answerQuestion(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	var in struct {
		Text string `json:"text"`
	}
	if err := decode(r, &in); err != nil {
		fail(w, err)
		return
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		fail(w, badRequest("the answer is empty"))
		return
	}
	if err := maxLen("answer", text, 4000); err != nil {
		fail(w, err)
		return
	}
	before, err := s.st.GetQuestion(id)
	if err != nil {
		fail(w, err)
		return
	}
	if err := s.team.AnswerQuestion(id, text); err != nil {
		questionDone(w, err)
		return
	}
	// a question asked in chat became a task when it was answered: the UI says where the conversation continues
	if q, err := s.st.GetQuestion(id); err == nil && before.TaskID == nil && q.TaskID != nil {
		if task, err := s.st.GetTask(*q.TaskID); err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"taskId": task.ID, "taskRef": task.Ref()})
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) dismissQuestion(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, err)
		return
	}
	questionDone(w, s.team.DismissQuestion(id))
}

// questionDone turns the result of closing a question into the HTTP response.
func questionDone(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, store.ErrConflict):
		writeErr(w, http.StatusConflict, "the question was already answered or dismissed")
	default:
		fail(w, err)
	}
}
