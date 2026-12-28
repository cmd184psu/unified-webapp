// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package agentflow

import (
	"context"
	"log"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// Stopping a command the watch found, and telling the seat that ran it.

// tellSeatTimeout bounds telling a seat, so a stuck terminal cannot hold up the memory guard.
const tellSeatTimeout = 5 * time.Second

// commandStop ends one command and everything it started. The program that ran it stays.
type commandStop struct {
	pid   int
	seat  string
	store *store.Store
}

func (s commandStop) cancel(cause error) {
	log.Printf("agentflow: command %d %v", s.pid, cause)
	ctx, done := context.WithTimeout(context.Background(), tellSeatTimeout)
	defer done()
	if table, err := processTable(ctx); err == nil {
		killTree(table, s.pid)
	}
	if s.seat != "" && s.store != nil {
		if err := s.tell(ctx, cause); err != nil {
			log.Printf("agentflow: tell seat %s: %v", s.seat, err)
		}
	}
}

// tell types why the command was stopped into the seat, only while its screen shows it working: at any other
// prompt an Enter could answer a question nobody asked AF to answer.
func (s commandStop) tell(ctx context.Context, cause error) error {
	set, err := s.store.GetSettings(ctx)
	if err != nil {
		return err
	}
	record, err := s.store.GetSeat(ctx, s.seat)
	if err != nil {
		return err
	}
	m, err := mux.New(set.SeatMux)
	if err != nil {
		return err
	}
	screen, err := m.Capture(ctx, record.Session, 0)
	if err != nil {
		return err
	}
	if seat.ReadScreenState(seatProfiles(set.SeatProfiles)[record.Profile], screen) != seat.ScreenStateWorking {
		return nil
	}
	line := "Your last command was " + cause.Error() + ". It used too much memory; run something that needs less."
	if err := m.SendText(ctx, record.Session, line); err != nil {
		return err
	}
	time.Sleep(200 * time.Millisecond) // some programs drop a key pressed in the same burst as a paste
	return m.SendKeys(ctx, record.Session, "Enter")
}
