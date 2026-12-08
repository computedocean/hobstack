package team

import (
	"strings"
	"unicode/utf8"

	"hobstack/internal/store"
)

// questionTitleMax: the title of a task made from a chat question (the question's first line, clipped).
const questionTitleMax = 80

// questionTitle: the first non-empty line of the question, at most questionTitleMax characters.
func questionTitle(text string) string {
	title := ""
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			title = line
			break
		}
	}
	if utf8.RuneCountInString(title) > questionTitleMax {
		r := []rune(title)
		title = strings.TrimSpace(string(r[:questionTitleMax-1])) + "…"
	}
	if title == "" {
		title = "Question from chat"
	}
	return title
}

// taskFromQuestion: the user answered a question an agent asked in chat. The question becomes a Queued task
// for that agent (like start_task from chat: no creator, no stages, the user decides at the end), with the chat
// message that led to it as the "requested" step, the question as "asked" and the question tied to the task.
// The caller holds t.work, records the "answered" event and leaves the note with the answer on the task.
func (t *Team) taskFromQuestion(q store.Question, a store.Agent) (store.Task, error) {
	desc := a.Name + " asked in chat:\n\n" + q.Text
	if len(q.Options) > 0 {
		desc += "\n\nOptions it proposed:"
		for _, o := range q.Options {
			desc += "\n- " + o
		}
	}
	task := store.Task{ProjectID: q.ProjectID, Title: questionTitle(q.Text), Description: desc, AssigneeID: a.ID, ByUser: true}
	if err := t.st.CreateTask(&task); err != nil {
		return store.Task{}, err
	}
	if err := t.st.SetQuestionTask(q.ID, task.ID); err != nil {
		return store.Task{}, err
	}
	if m, ok, err := t.st.LastChatRequest(a.ID, q.CreatedAt); err == nil && ok {
		t.taskMsgAt(task, m.CreatedAt, "requested", actorUser, a.Name, "Asked in chat", m.Text)
	}
	body := q.Text
	for _, o := range q.Options {
		body += "\n- " + o
	}
	t.taskMsgAt(task, q.CreatedAt, "asked", a.Name, actorUser, a.Name+" asked you: "+q.Text, body)
	t.taskMsg(task, "created", actorHobStack, a.Name, "Created from "+a.Name+"'s question in chat", briefBody(task.Title, ""))
	t.emit(task.ProjectID, "task", task)
	return task, nil
}
