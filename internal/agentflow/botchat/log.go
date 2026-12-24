package botchat

import (
	"context"
	"slices"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// LogLine is one line of an effort's build log: the same words the relay posts in the effort's room.
type LogLine struct {
	At   int64  `json:"at"` // Unix ms
	Who  string `json:"who"`
	Text string `json:"text"`
}

// EffortLog is the newest part of an effort's build log, newest first.
func EffortLog(ctx context.Context, s *store.Store, effort int64, limit int) ([]LogLine, error) {
	out := []LogLine{}
	stages, err := s.EffortFinishedStages(ctx, effort, limit)
	if err != nil {
		return out, err
	}
	for _, st := range stages {
		out = append(out, LogLine{At: st.Finished, Who: st.Role, Text: StageText(st)})
	}
	events, err := s.EffortEvents(ctx, effort, limit)
	if err != nil {
		return out, err
	}
	for _, ev := range events {
		if _, text, ok := EventText(ev); ok {
			out = append(out, LogLine{At: ev.At, Who: "AF", Text: text})
		}
	}
	slices.SortStableFunc(out, newerFirst)
	return out[:min(len(out), limit)], nil
}

func newerFirst(a, b LogLine) int { return int(b.At - a.At) }
