package engine

import (
	"context"
	"slices"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// The Projects page: one card for each set of requirements, over all projects, and what needs the owner.

// finishedShown is how many finished cards the page keeps, newest first.
const finishedShown = 8

// WorkCard is one set of requirements on its way from documents to merged code.
type WorkCard struct {
	Project      string `json:"project"`
	Effort       int64  `json:"effort,omitempty"` // 0 for a project without requirements yet
	Title        string `json:"title"`
	Phase        Phase  `json:"phase"`
	Percent      int    `json:"percent"`
	MinutesLeft  int    `json:"minutes_left"`
	LastProgress int64  `json:"last_progress,omitempty"`
	Waiting      string `json:"waiting,omitempty"`
	Step         string `json:"step,omitempty"` // what is still done when every file is finished
	Busy         int    `json:"busy"`           // files being written or checked now
	Needs        []Need `json:"needs"`
	Finished     int64  `json:"finished,omitempty"`
}

// WorkBoard is everything the Projects page shows.
type WorkBoard struct {
	Needs []Need     `json:"needs"`
	Cards []WorkCard `json:"cards"`
}

// WorkBoard reads every project's work. Unfinished cards come in the order they may claim seats.
func (e *Engine) WorkBoard(ctx context.Context) (WorkBoard, error) {
	board := WorkBoard{Cards: []WorkCard{}}
	needs, err := e.OwnerNeeds(ctx)
	if err != nil {
		return board, err
	}
	board.Needs = needs
	projects, err := e.deps.Store.ListProjects(ctx)
	if err != nil {
		return board, err
	}
	var open []seatClaim
	var finished []model.Effort
	efforts := map[int64]model.Effort{}
	for _, p := range projects {
		list, err := e.deps.Store.ListEfforts(ctx, p.Slug)
		if err != nil {
			return board, err
		}
		if !slices.ContainsFunc(list, isShown) {
			board.Cards = append(board.Cards, WorkCard{Project: p.Slug, Phase: PhaseDocuments, Needs: []Need{}})
		}
		for _, ef := range list {
			if ef.Status == model.EffortComplete {
				finished = append(finished, ef)
			} else if isShown(ef) {
				claim, err := e.claimOf(ctx, ef)
				if err != nil {
					return board, err
				}
				open, efforts[ef.ID] = append(open, claim), ef
			}
		}
	}
	for _, c := range inSeatOrder(open) {
		card, err := e.workCard(ctx, efforts[c.effort], needs)
		if err != nil {
			return board, err
		}
		board.Cards = append(board.Cards, card)
	}
	slices.SortFunc(finished, newestFirst)
	for _, ef := range finished[:min(len(finished), finishedShown)] {
		board.Cards = append(board.Cards, WorkCard{Project: ef.Project, Effort: ef.ID, Title: ef.Title, Phase: PhaseDone, Percent: 100, Needs: []Need{}, Finished: ef.Updated})
	}
	return board, nil
}

func isShown(ef model.Effort) bool { return ef.Status != model.EffortAbandoned }

func newestFirst(a, b model.Effort) int { return int(b.ID - a.ID) }

func (e *Engine) workCard(ctx context.Context, ef model.Effort, needs []Need) (WorkCard, error) {
	v, err := e.buildViewOf(ctx, ef.Project, ef, needsOf(needs, ef.ID))
	if err != nil {
		return WorkCard{}, err
	}
	return WorkCard{Project: ef.Project, Effort: ef.ID, Title: ef.Title, Phase: v.Phase, Percent: v.Percent, MinutesLeft: v.MinutesLeft,
		LastProgress: v.LastProgress, Waiting: v.Waiting, Step: v.Step, Busy: busyFiles(v.Files), Needs: v.Needs}, nil
}
