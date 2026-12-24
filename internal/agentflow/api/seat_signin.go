package api

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// One Freebuff account may not work on two computers at once: that can get it closed.

// accountInUse says that a seat of another node runs under the account.
type accountInUse struct {
	Seat, Node string
}

func (e accountInUse) Error() string {
	return fmt.Sprintf("your paid account is in use elsewhere: seat %s on node %s holds it", e.Seat, e.Node)
}

// accountFree fails with accountInUse when another node uses the account. A node that does not answer counts as
// using it, unless force is set. Seats on one node may share an account.
func (m *SeatManager) accountFree(ctx context.Context, account string, force bool) error {
	if strings.TrimSpace(account) == "" || m.PeerKeyFunc == nil {
		return nil
	}
	peers, err := m.Store.ListPeers(ctx)
	if err != nil {
		return fmt.Errorf("cannot list peers: %w", err)
	}
	for _, p := range peers {
		if !p.Enabled {
			continue
		}
		if err := m.accountFreeOn(ctx, p, account, force); err != nil {
			return err
		}
	}
	return nil
}

func (m *SeatManager) accountFreeOn(ctx context.Context, p store.Peer, account string, force bool) error {
	silent := fmt.Errorf("your paid account is in use elsewhere: peer %s unreachable", p.Name)
	// Without a key this node is set up wrongly, which force does not excuse.
	key, err := m.peerKey(p.Name, ctx)
	if err != nil {
		return silent
	}
	var there peerSeatListResponse
	err = newPeerClient(p, 15*time.Second).Do(ctx, http.MethodGet, peerURL(p, "/api/peer/seats"), key, p.HostHeader, nil, &there)
	if err != nil && force {
		return nil
	}
	if err != nil {
		return silent
	}
	for _, s := range there.Seats {
		if s.Running && strings.EqualFold(strings.TrimSpace(s.AccountEmail), strings.TrimSpace(account)) {
			return accountInUse{Seat: s.Callsign, Node: p.Name}
		}
	}
	return nil
}

// signedIn ends a sign-in. The seats of the home open under the new account, or close when another node uses it.
func (m *SeatManager) signedIn(ctx context.Context, callsign string) (SeatLogin, error) {
	account, _ := m.seatAccount(ctx, callsign)
	seats, err := m.seatsOfHome(ctx, m.homeFor(ctx, callsign))
	if err != nil {
		return SeatLogin{}, err
	}
	used, inUse := m.accountFree(ctx, account, true).(accountInUse)
	for _, s := range seats {
		if inUse {
			_, err = m.Stop(ctx, "local", s.Callsign)
		} else {
			_, err = m.Start(ctx, "local", s.Callsign, true)
		}
		if err != nil {
			return SeatLogin{}, err
		}
	}
	if inUse {
		return SeatLogin{State: "in_use", Email: account, Node: used.Node}, nil
	}
	return SeatLogin{State: "signed_in", Email: account}, nil
}

// seatsOfHome lists the Freebuff seats that share a home on this node.
func (m *SeatManager) seatsOfHome(ctx context.Context, home string) ([]store.Seat, error) {
	seats, err := m.Store.ListSeats(ctx)
	if err != nil {
		return nil, err
	}
	var out []store.Seat
	for _, s := range seats {
		if isFreebuffSeat(s) && m.homeFor(ctx, s.Callsign) == home {
			out = append(out, s)
		}
	}
	return out, nil
}

// keepAccount notes which account a home is signed in with, unless the owner has said which one belongs to it. The
// next node then asks for that one: a home's account is known everywhere, its sign-in is not (M10).
func (a *API) keepAccount(ctx context.Context, home string, seats []homeSeat) error {
	if len(seats) == 0 {
		return nil
	}
	set, err := a.deps.Store.GetSettings(ctx)
	if err != nil {
		return err
	}
	account, _ := a.managedSeatManager().seatAccount(ctx, seats[0].Callsign)
	if account = cmp.Or(set.HomeAccounts[home], account); account == set.HomeAccounts[home] {
		return nil
	}
	return a.setHomeAccount(ctx, "system", home, account)
}
