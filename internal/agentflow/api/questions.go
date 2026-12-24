package api

import (
	"net/http"
	"strconv"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
)

// listQuestions lists what AF needs settled about an effort's requirements, oldest first, answered ones included.
func (a *API) listQuestions(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	qs, err := a.deps.Store.ListQuestions(r.Context(), ef.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, qs)
}

// answerQuestion takes the owner's answer: the proposed wording, the lines as they are, or their own words.
func (a *API) answerQuestion(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.loadEffort(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("q"), 10, 64)
	if err != nil {
		badRequest(w, "q", "not a question id")
		return
	}
	var body engine.QuestionAnswer
	if !decodeBody(w, r, &body, false) {
		return
	}
	if err := a.deps.Engine.AnswerQuestion(r.Context(), actorOf(r), ef.ID, id, body); err != nil {
		writeErr(w, err)
		return
	}
	a.emit("effort.update", map[string]any{"project": ef.Project, "effort": ef.ID})
	a.listQuestions(w, r)
}
