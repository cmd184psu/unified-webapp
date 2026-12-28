BINARY    := unified-webapp
CMD       := ./cmd/server
CONFIG    := ~/.unified-webapp.json

# Stamped into the taskmaster coordinator's BuildTime var, exposed via
# GET /api/health — lets the UI (and `curl .../api/health`) show which build
# is actually running, instead of guessing from file mtimes. `go run` and any
# build not going through this Makefile leave BuildTime at its "dev" default.
BUILD_TIME := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS    := -X cmd184psu/unified-webapp/internal/taskmaster/coordinator.BuildTime=$(BUILD_TIME)

.PHONY: prep install-web-tools full-test web-gen deploy deploy-local deploy-builder rollback run build build-linux build-rpi test clean clean-local-test-db init-config web typecheck web-verify gates test-web check install verify

run:
	go run $(CMD) -config $(CONFIG)

# web-gen generates every git-ignored web file (idempotent). build needs it: the server embeds them.
node_modules/.web-stamp: package.json package-lock.json $(wildcard shared/ts/package.json web/termsvc/js/package.json)
	scripts/install-web-tools.sh . .web-stamp

web/botchat/node_modules/.stamp: web/botchat/package.json web/botchat/package-lock.json
	scripts/install-web-tools.sh web/botchat .stamp

# The JavaScript tools every web build and check needs (tsc, vite, esbuild). Installs only what is missing.
install-web-tools: node_modules/.web-stamp web/botchat/node_modules/.stamp
prep: install-web-tools

web-gen: node_modules/.web-stamp web/botchat/node_modules/.stamp
	rm -f internal/botchat/server/dist/index.html internal/botchat/server/dist/shell.js internal/botchat/server/dist/assets/*
	node scripts/build-web.mjs
	npm run build --prefix web/botchat

build: web-gen
	go build -ldflags "$(LDFLAGS)" -o $(BINARY) $(CMD)
	go build -o taskmasterctl ./cmd/taskmasterctl

build-linux: web-gen
	GOOS=linux GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(BINARY)-linux $(CMD)

build-rpi: web-gen
	GOOS=linux GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o $(BINARY)-arm64-linux $(CMD)
	GOOS=linux GOARCH=arm64 go build -o taskmasterctl-arm64-linux ./cmd/taskmasterctl

# test is the light run: every package except the two slow ones (engine, gitsvc), no -race, and
# -short, so the scale and cross-build tests are skipped. Plain unit tests: it should finish in
# a few minutes. full-test is the CI run: everything, with -race, 2 hour limit.
test: web-gen
	go test -short -timeout 10m $$(go list ./cmd/... ./internal/... | grep -v -e '/internal/agentflow/engine$$' -e '/internal/agentflow/gitsvc$$')

full-test: web-gen
	go test -race -timeout=2h ./cmd/... ./internal/...

init-config:
	go run $(CMD) -init-config -config $(CONFIG)

clean:
	rm -f $(BINARY) $(BINARY)-linux $(BINARY)-arm64-linux taskmasterctl taskmasterctl-arm64-linux
	# Generated web files only: the esbuild outputs and their maps, and the botchat dist. Never data or node_modules.
	node scripts/list-artifacts.mjs | while read -r f; do rm -f "$$f" "$$f.map"; done
	rm -f internal/botchat/server/dist/index.html internal/botchat/server/dist/shell.js internal/botchat/server/dist/assets/*
	-rmdir internal/botchat/server/dist/assets

# Wipes ONLY the local-test taskmaster SQLite DB (not build artifacts —
# deliberately separate from `clean`, so rebuilding never silently discards
# test data). Useful after a hard-killed local-test server leaves stale rows
# (ReconcileOrphanedExecutions fixes the "stuck running forever" case on the
# next boot, but this is here for a full reset when you just want one).
clean-local-test-db:
	rm -f local-test/data/taskmaster/taskmaster.db local-test/data/taskmaster/taskmaster.db-wal local-test/data/taskmaster/taskmaster.db-shm

web: install-web-tools
	npm run build

typecheck: install-web-tools
	npm run typecheck

# Every gate below is a script file invoked as ONE process, so its exit code is
# the gate, and no recipe here contains a make substitution. Two reasons, both
# observed: make expands a substitution inside a recipe as a make variable, so
# a shell test wrapped around one sees an empty string and passes whatever the
# tree contains; and a shell-function substitution discards the child's exit
# status, so a crashed generator reads as an empty list. The gate scripts carry
# the details. (docs/PLAN-ui-unification-phase1.md §1 G11, §5 A7.17.)

web-verify:
	node scripts/gates/artifacts.mjs

gates:
	node scripts/check-shared-css.mjs
	node scripts/gates/bundle-shape.mjs --require=sampler,taskmaster,obsidianoid,todo,certmachine,multissh,admin,timetracker,grocery,smbedit,issuetracker,utuber,menuserver,haproxy,agentflow
	node scripts/gates/hamburger-alignment.mjs
	node scripts/gates/gofmt.mjs
	node scripts/gates/token-overlap.mjs
	node scripts/gates/innerhtml-escape.mjs
	node scripts/gates/import-cycles.mjs
	node scripts/check-shared-barrel.mjs

test-web: install-web-tools
	npm run typecheck
	npm run test:web

check: web-verify test-web gates full-test

# Last step before a delivery: ten ordered checks (base, gofmt, vet, tests,
# size, scope, migrations, secrets, named test, web) in the current worktree,
# without modifying it. See scripts/gates/delivery.mjs for the details.
ifneq ($(filter verify,$(MAKECMDGOALS)),)
MAKEFLAGS += --no-print-directory
override BASE := $(value BASE)
override TEST := $(value TEST)
override MAX_LINES := $(value MAX_LINES)
override JSON := $(value JSON)
override TASK_FILES := $(value TASK_FILES)
export BASE TEST MAX_LINES JSON TASK_FILES
endif
verify:
	@node "$(dir $(lastword $(MAKEFILE_LIST)))scripts/gates/delivery.mjs"

# Installs the systemd unit, reloads systemd, and (re)starts the service.
# Needs root: run as `sudo make install` or as a user with sudo rights.
# Does not build the binary; run `make build` first.
install:
	sudo install -m 644 unified.service /etc/systemd/system/unified.service
	sudo systemctl daemon-reload
	sudo systemctl enable unified.service
	sudo systemctl restart unified.service

# deploy builds the server and installs it here and on the builder; see scripts/deploy.sh.
deploy:
	scripts/deploy.sh

deploy-local:
	scripts/deploy.sh --local

deploy-builder:
	scripts/deploy.sh --builder

rollback:
	scripts/deploy.sh rollback
