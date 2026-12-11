package seat

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// BuildStageMessage is the per-stage message handed to a seat: it names the effort,
// the task, the role and the queue file the stage's block lives in.
func BuildStageMessage(req runner.Request, result string) string {
	task := strings.TrimSpace(req.Job.Task)
	if task == "" {
		task = strings.TrimSpace(req.Message)
	}
	if task == "" {
		task = "(task)"
	}
	role := strings.TrimSpace(req.Role)
	if role == "" {
		role = "worker"
	}
	return fmt.Sprintf("agentflow stage: effort %d, task %s, role %s; queue file %s",
		req.Job.Effort, task, role, result)
}

// Shape normalises a message so two messages can be compared by template: case and
// runs of whitespace are collapsed, nothing else is stripped.
func Shape(text string) string {
	return strings.Join(strings.Fields(strings.ToLower(text)), " ")
}

// messageMemory is what the adapter remembers of the message shapes it has sent to each
// seat. It is kept across restarts through the adapter's Load/Save hooks.
type messageMemory struct {
	Loaded bool                `json:"-"`
	Shapes map[string][]string `json:"shapes"`
}

const messageShapesKept = 10

var messageMu sync.Mutex

var messageStates = map[*Adapter]*messageMemory{}

func (a *Adapter) messageState() *messageMemory {
	if st, ok := messageStates[a]; ok {
		return st
	}
	st := &messageMemory{Shapes: map[string][]string{}}
	messageStates[a] = st
	return st
}

func (a *Adapter) messageLoad() {
	st := a.messageState()
	if st.Loaded {
		return
	}
	st.Loaded = true
	if st.Shapes == nil {
		st.Shapes = map[string][]string{}
	}
	if a.NudgeLoad == nil {
		return
	}
	if b, err := a.NudgeLoad(); err == nil && len(b) > 0 {
		var m messageMemory
		if json.Unmarshal(b, &m) == nil && m.Shapes != nil {
			st.Shapes = m.Shapes
		}
	}
}

func (a *Adapter) messageSave() {
	if a.NudgeSave == nil {
		return
	}
	st := a.messageState()
	if b, err := json.Marshal(st); err == nil {
		_ = a.NudgeSave(b)
	}
}

// AllowMessage reports whether a message of the given shape may be sent to session: a
// shape seen among the last ten for that seat is refused.
func (a *Adapter) AllowMessage(session, text string) bool {
	shape := Shape(text)
	messageMu.Lock()
	defer messageMu.Unlock()
	a.messageLoad()
	st := a.messageState()
	recent := st.Shapes[session]
	for _, s := range recent {
		if s == shape {
			return false
		}
	}
	recent = append(recent, shape)
	if len(recent) > messageShapesKept {
		recent = recent[len(recent)-messageShapesKept:]
	}
	st.Shapes[session] = recent
	a.messageSave()
	return true
}