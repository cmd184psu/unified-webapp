package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// seatHomesRoot is where the terminal service keeps the seats' private homes: the homes
// directory beside its socket, which is how termd is installed on both nodes
// (data/termsvc/termd.sock and data/termsvc/homes). Empty when seats do not run on it.
func (m *SeatManager) seatHomesRoot(ctx context.Context) string {
	if m.Store == nil {
		return ""
	}
	set, err := m.Store.GetSettings(ctx)
	if err != nil {
		return ""
	}
	sock, ok := seatMuxSocket(set.SeatMux)
	if !ok {
		return ""
	}
	return filepath.Join(filepath.Dir(sock), "homes")
}

// seatAccount says who a seat is signed in as: the email and name in the login file of the
// seat's home (its profile's home when set, its callsign otherwise). It reads those two fields
// and nothing else, so the token never leaves the file. Both are empty when the seat has no
// home or no login there.
func (m *SeatManager) seatAccount(ctx context.Context, callsign string) (email, name string) {
	root := m.seatHomesRoot(ctx)
	home := m.homeFor(ctx, callsign)
	if root == "" || home == "" || strings.ContainsAny(home, `/\`) || home == "." || home == ".." {
		return "", ""
	}
	raw, err := os.ReadFile(filepath.Join(root, home, ".config", "manicode", "credentials.json"))
	if err != nil {
		return "", ""
	}
	var f struct {
		Default struct {
			Email string `json:"email"`
			Name  string `json:"name"`
		} `json:"default"`
	}
	if json.Unmarshal(raw, &f) != nil {
		return "", ""
	}
	return f.Default.Email, f.Default.Name
}

// SeatHomesRoot is the folder of the seats' private homes, "" when there is none.
func (a *API) SeatHomesRoot(ctx context.Context) string {
	if sm := a.managedSeatManager(); sm != nil {
		return sm.seatHomesRoot(ctx)
	}
	return ""
}
