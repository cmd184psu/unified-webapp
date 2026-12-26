package api

// Go's build cache, shown and cleared from the "Clean" section of the settings page.

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
)

// goOutsidePath is where Go's own installer puts it; a service's PATH often lacks it.
const goOutsidePath = "/usr/local/go/bin/go"

type goCacheView struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

func goCommand(ctx context.Context, args ...string) (string, error) {
	path, err := exec.LookPath("go")
	if err != nil {
		path = goOutsidePath
		if _, err := os.Stat(path); err != nil {
			return "", fmt.Errorf("go is not installed on this computer")
		}
	}
	out, err := exec.CommandContext(ctx, path, args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("go %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func readGoCache(ctx context.Context) (goCacheView, error) {
	path, err := goCommand(ctx, "env", "GOCACHE")
	if err != nil {
		return goCacheView{}, err
	}
	return goCacheView{Path: path, Bytes: dirSize(path)}, nil
}

func (a *API) getGoCache(w http.ResponseWriter, r *http.Request) {
	view, err := readGoCache(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// clearGoCache empties Go's build cache with Go's own command. Builds after it are slower until it fills again.
func (a *API) clearGoCache(w http.ResponseWriter, r *http.Request) {
	if _, err := goCommand(context.WithoutCancel(r.Context()), "clean", "-cache"); err != nil {
		writeErr(w, err)
		return
	}
	a.getGoCache(w, r)
}
