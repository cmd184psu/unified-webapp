package api

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// TestPeerVisibilityBrowser is the optional AC1 check against built web assets
// on two real, temporary HTTP nodes. AF_PEER_BROWSER=1 enables agent-browser.
func TestPeerVisibilityBrowser(t *testing.T) {
	if os.Getenv("AF_PEER_BROWSER") != "1" {
		t.Skip("set AF_PEER_BROWSER=1 after building the web bundle to run AC1 in Chromium")
	}
	binary, err := exec.LookPath("agent-browser")
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs("../../../web")
	if err != nil {
		t.Fatal(err)
	}
	mac, builder, macServer, builderServer, _, _ := pairPeers(t)
	visibilityNodeName(t, mac, "Mac fixture")
	visibilityNodeName(t, builder, "Builder fixture")
	macEffort := seedVisibilityProject(t, mac, "shared", "Mac work")
	visibilityFinishTask(t, mac, macEffort, model.OutcomeBlocked)
	builderEffort := seedVisibilityProject(t, builder, "shared", "Builder work")
	mirror := func(view store.PeerResultView) {
		t.Helper()
		d := store.PeerResultDelegation{ID: "browser-fixture", Effort: builderEffort}
		if err := builder.api.deps.Store.MirrorPeerResult(t.Context(), d, view, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	mirror(store.PeerResultView{State: store.PeerResultWaiting})
	for e, peer := range map[*env]string{mac: "builder", builder: "laptop"} {
		e.mux.Handle("/shared/", http.FileServer(http.Dir(root)))
		e.mux.Handle("/", http.FileServer(http.Dir(filepath.Join(root, "agentflow"))))
		e.ok(http.MethodPut, "/api/peers/"+peer+"/projects/shared", map[string]bool{"allowed": true}, http.StatusNoContent)
	}
	mac.api.PollPeersOnce(t.Context())
	builder.api.PollPeersOnce(t.Context())

	browser := func(node string) func(string, ...string) {
		name := fmt.Sprintf("af-peer-visibility-%d-%s", os.Getpid(), node)
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			_ = exec.CommandContext(ctx, binary, "--session", name, "close").Run()
		})
		return func(cmd string, args ...string) {
			t.Helper()
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, binary, append([]string{"--session", name, cmd}, args...)...).CombinedOutput()
			if err != nil {
				t.Fatalf("%s %s %v: %v\n%s", node, cmd, args, err, out)
			}
		}
	}
	macBrowser, builderBrowser := browser("mac"), browser("builder")
	open := func(run func(string, ...string), url, peer string) {
		t.Helper()
		run("open", url+"/")
		run("wait", `[data-peer-node="`+peer+`"] [data-peer-project="shared"]`)
		run("click", "[data-tab=project]")
		run("wait", "--fn", `document.querySelector('[data-sub=board]:not([disabled])') !== null`)
		run("click", "[data-sub=board]")
		run("wait", `[data-peer-node="`+peer+`"] [data-peer-project="shared"]`)
		run("wait", "[data-task=T001]")
	}
	open(macBrowser, macServer.URL, "builder")
	open(builderBrowser, builderServer.URL, "laptop")
	macBrowser("wait", "--fn", `document.querySelector('[data-peer-node=builder] [data-role=peer-result]')?.textContent === 'Waiting for peer result'`)
	macBrowser("wait", "--fn", `(() => {
		const capacity = document.querySelector('[data-peer-node=builder] [data-role=host-capacity]').textContent;
		return capacity.includes('Capacity sampled') && capacity.includes('1-minute load') &&
			capacity.includes('Memory') && capacity.includes('Data disk') && capacity.includes('Executing stages 0');
	})()`)
	if runtime.GOOS == "darwin" {
		builderBrowser("wait", "--fn", `(() => {
			const capacity = document.querySelector('[data-peer-node=laptop] [data-role=host-capacity]').textContent;
			return /1-minute load \d+\.\d+.*% of core count/.test(capacity) &&
				/Memory \d+\.\d+ GiB available of \d+\.\d+ GiB/.test(capacity) &&
				/Data disk \d+\.\d+ GiB available of \d+\.\d+ GiB/.test(capacity);
		})()`)
	}

	macBrowser("click", "[data-task=T001]")
	macBrowser("wait", "[data-action=edit]")
	macBrowser("click", "[data-action=edit]")
	macBrowser("wait", "textarea[data-field=prompt]")
	macBrowser("eval", `(() => {
		const send = window.fetch.bind(window);
		window.fetch = (url, options) => options?.method === 'PUT' && String(url).endsWith('/tasks/T001')
			? new Promise(() => {}) : send(url, options);
	})()`)
	macBrowser("fill", "textarea[data-field=prompt]", "Uncommitted Mac draft")
	macBrowser("eval", `(() => {
		const input = document.querySelector('textarea[data-field=prompt]');
		input.focus();
		input.setSelectionRange(2, 7);
		window.fixtureDraft = input;
	})()`)

	visibilityFinishTask(t, builder, builderEffort, model.OutcomePassed)
	mirror(store.PeerResultView{State: store.PeerResultIntegrated, Commit: strings.Repeat("a", 40)})
	builder.api.emit("task.update", map[string]any{"project": "shared", "effort": builderEffort, "task": "T001"})
	mac.api.PollPeersOnce(t.Context())
	builderBrowser("wait", "[data-task=T001].status-passed")
	macBrowser("wait", "--fn", `document.querySelector('[data-peer-node=builder] [data-role=peer-result]')?.textContent === 'Peer result integrated'`)
	macBrowser("wait", "--fn", `document.querySelector('[data-peer-node=builder]').textContent.includes('1/1 tasks done')`)
	macBrowser("wait", "--fn", `document.activeElement === window.fixtureDraft &&
		window.fixtureDraft.value === 'Uncommitted Mac draft' &&
		window.fixtureDraft.selectionStart === 2 && window.fixtureDraft.selectionEnd === 7`)

	// Close Chromium's Builder tab first so the test server can drain its SSE.
	builderBrowser("close")
	builderServer.Close()
	mac.api.PollPeersOnce(t.Context())
	macBrowser("wait", "--fn", `document.querySelector('[data-peer-node=builder]').textContent.includes('Stale') &&
		document.querySelector('[data-peer-node=builder]').textContent.includes('1/1 tasks done') &&
		document.querySelector('[data-peer-node=builder] [data-role=host-capacity]').textContent.includes('stale')`)
	macBrowser("wait", "--fn", `document.activeElement === window.fixtureDraft &&
		window.fixtureDraft.value === 'Uncommitted Mac draft' &&
		window.fixtureDraft.selectionStart === 2 && window.fixtureDraft.selectionEnd === 7`)
	t.Log("AC1: both boards converged; Mac draft focus, selection and value survived progress and disconnect")
}
