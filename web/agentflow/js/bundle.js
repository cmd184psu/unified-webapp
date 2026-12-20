// web/agentflow/js/main.ts
import { ThemeManager, HamburgerMenu } from "/shared/dist/shared.mjs";

// web/agentflow/js/api.ts
import { alertDialog } from "/shared/dist/shared.mjs";
var ApiError = class extends Error {
  constructor(status, message, field) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.field = field;
  }
};
function fail(err, quiet) {
  if (!quiet) void alertDialog(err.message);
  throw err;
}
async function apiFetch(path2, opts = {}) {
  if (!path2.startsWith("/api/")) throw new Error(`apiFetch: ${path2} is not an /api path`);
  const init = { method: opts.method ?? "GET" };
  if (opts.body !== void 0) {
    init.headers = { "Content-Type": "application/json" };
    init.body = typeof opts.body === "string" ? opts.body : JSON.stringify(opts.body);
  }
  let resp;
  try {
    resp = await fetch(path2, init);
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);
    return fail(new ApiError(0, "Network error contacting the server: " + msg), opts.quiet);
  }
  if (resp.status === 401) {
    return fail(new ApiError(401, "Authorization required. Check your sign-in and retry."), opts.quiet);
  }
  if (!resp.ok) {
    let message = resp.statusText || `HTTP ${resp.status}`;
    let field;
    try {
      const body = await resp.json();
      if (body.error) message = body.error;
      field = body.field;
    } catch {
    }
    return fail(new ApiError(resp.status, message, field), opts.quiet);
  }
  if (resp.status === 204) return void 0;
  return await resp.json();
}
var enc = encodeURIComponent;
var proj = (slug) => `/api/projects/${enc(slug)}`;
var eff = (slug, id) => `${proj(slug)}/efforts/${id}`;
var get = (path2, o2) => apiFetch(path2, o2);
var send = (method, path2, body, o2) => apiFetch(path2, { ...o2, method, body });
var api = {
  peerBoard: (opts) => apiFetch("/api/peer-board", opts),
  // Health and opencode
  health: (o2) => get("/api/health", o2),
  attention: (o2) => get("/api/attention", o2),
  coordStatus: (o2) => get("/api/coord", o2),
  reviews: (project = "", o2) => get(`/api/reviews${project ? `?project=${enc(project)}` : ""}`, o2),
  review: (id, o2) => get(`/api/reviews/${id}`, o2),
  coordRun: (dry) => send("POST", "/api/coord/run", { dry }),
  externalSeats: (o2) => get("/api/seats/external", o2),
  seatQueue: (callsign) => get(`/api/seats/${encodeURIComponent(callsign)}/queue`),
  nudgeSeat: (callsign) => send("POST", `/api/seats/${encodeURIComponent(callsign)}/nudge`, {}),
  /** seatTasks lists the backlog; empty filters mean every task. */
  seatTasks: (state = "", seat = "", o2) => {
    const q2 = new URLSearchParams();
    if (state) q2.set("state", state);
    if (seat) q2.set("seat", seat);
    const qs2 = q2.toString();
    return get(`/api/seat-tasks${qs2 ? `?${qs2}` : ""}`, o2);
  },
  createSeatTask: (task) => send("POST", "/api/seat-tasks", task),
  /** setSeatTaskState moves one backlog task: ready -> fed -> done. */
  setSeatTaskState: (id, state) => send("PATCH", `/api/seat-tasks/${id}`, { state }),
  /** deleteSeatTask removes one backlog task. */
  pruneStageHomes: () => send("POST", "/api/stages/prune", {}),
  deleteSeatTask: (id) => send("DELETE", `/api/seat-tasks/${id}`),
  // Peer seats (R6): every call runs on the owning node through its paired key.
  peerSeats: (name, o2) => get(`/api/peers/${encodeURIComponent(name)}/seats`, o2),
  peerSeatSave: (name, seat) => send("PUT", `/api/peers/${encodeURIComponent(name)}/seats/${encodeURIComponent(seat.callsign)}`, seat),
  peerSeatPatch: (name, callsign, patch) => send("PATCH", `/api/peers/${enc(name)}/seats/${enc(callsign)}`, patch),
  peerSeatPause: (name, callsign, paused) => send("POST", `/api/peers/${encodeURIComponent(name)}/seats/${encodeURIComponent(callsign)}/pause`, { paused }),
  peerSeatQueue: (name, callsign) => get(`/api/peers/${encodeURIComponent(name)}/seats/${encodeURIComponent(callsign)}/queue`),
  peerSeatNudge: (name, callsign, requestID) => send("POST", `/api/peers/${encodeURIComponent(name)}/seats/${encodeURIComponent(callsign)}/nudge`, { request_id: requestID }),
  peerSeatDelete: (name, callsign) => send("DELETE", `/api/peers/${encodeURIComponent(name)}/seats/${encodeURIComponent(callsign)}`),
  peerSeatStages: (name, o2) => get(`/api/peers/${encodeURIComponent(name)}/seat-stages`, o2),
  peerSeatAnswer: (name, stage, text) => send("POST", `/api/peers/${encodeURIComponent(name)}/seat-stages/${stage}/answer`, { text }),
  peerSeatCancel: (name, stage) => send("POST", `/api/peers/${encodeURIComponent(name)}/seat-stages/${stage}/cancel`),
  seats: (o2) => get("/api/seats", o2),
  // Managed seats (D1-D7)
  managedSeats: (node = "local", o2) => get(`/api/seats/managed${node ? `?node=${enc(node)}` : ""}`, o2),
  listManagedSeats: (node = "local", o2) => get(`/api/seats/managed${node ? `?node=${enc(node)}` : ""}`, o2),
  managedSeat: (callsign, node = "local", o2) => get(`/api/seats/managed/${enc(callsign)}${node ? `?node=${enc(node)}` : ""}`, o2),
  getManagedSeat: (callsign, node = "local", o2) => get(`/api/seats/managed/${enc(callsign)}${node ? `?node=${enc(node)}` : ""}`, o2),
  createManagedSeat: (seat, node = "local", o2) => send("POST", `/api/seats/managed${node ? `?node=${enc(node)}` : ""}`, { ...seat, node }, o2),
  addManagedSeat: (seat, node = "local", o2) => send("POST", `/api/seats/managed${node ? `?node=${enc(node)}` : ""}`, { ...seat, node }, o2),
  updateManagedSeat: (callsign, seat, node = "local", o2) => send("PATCH", `/api/seats/managed/${enc(callsign)}${node ? `?node=${enc(node)}` : ""}`, { ...seat, callsign, node }, o2),
  editManagedSeat: (callsign, seat, node = "local", o2) => send("PATCH", `/api/seats/managed/${enc(callsign)}${node ? `?node=${enc(node)}` : ""}`, { ...seat, callsign, node }, o2),
  patchManagedSeat: (callsign, seat, node = "local", o2) => send("PATCH", `/api/seats/managed/${enc(callsign)}${node ? `?node=${enc(node)}` : ""}`, { ...seat, callsign, node }, o2),
  deleteManagedSeat: (callsign, node = "local", o2) => send("DELETE", `/api/seats/managed/${enc(callsign)}${node ? `?node=${enc(node)}` : ""}`, void 0, o2),
  removeManagedSeat: (callsign, node = "local", o2) => send("DELETE", `/api/seats/managed/${enc(callsign)}${node ? `?node=${enc(node)}` : ""}`, void 0, o2),
  startManagedSeat: (callsign, node = "local", o2) => send("POST", `/api/seats/managed/${enc(callsign)}/start${node ? `?node=${enc(node)}` : ""}`, void 0, o2),
  stopManagedSeat: (callsign, node = "local", o2) => send("POST", `/api/seats/managed/${enc(callsign)}/stop${node ? `?node=${enc(node)}` : ""}`, void 0, o2),
  restartManagedSeat: (callsign, node = "local", o2) => send("POST", `/api/seats/managed/${enc(callsign)}/restart${node ? `?node=${enc(node)}` : ""}`, void 0, o2),
  /** Starts the seat’s Freebuff login in its own home and returns the URL the person opens. */
  startSeatLogin: (callsign, o2) => send("POST", `/api/seats/managed/${enc(callsign)}/login`, {}, o2),
  /** Reports on the login in progress; never starts one. */
  pollSeatLogin: (callsign, o2) => send("POST", `/api/seats/managed/${enc(callsign)}/login`, { poll: true }, o2),
  /** Metadata for the local terminal sub-tab; no terminal bytes are allocated. */
  seatTerminalInfo: (callsign, o2) => get(`/api/seats/${encodeURIComponent(callsign)}/terminal/info`, o2),
  /** Metadata for a terminal on a paired owning node. */
  peerSeatTerminalInfo: (name, callsign, o2) => get(`/api/peers/${encodeURIComponent(name)}/seats/${encodeURIComponent(callsign)}/terminal/info`, o2),
  answerSeat: (stage, text) => send("POST", `/api/seats/${stage}/answer`, { text }),
  cancelSeat: (stage) => send("POST", `/api/seats/${stage}/cancel`),
  opencodeVersion: (refresh = false) => get(`/api/opencode/version${refresh ? "?refresh=1" : ""}`),
  restartStatus: (o2) => get("/api/service/restart", o2),
  restartService: (cancelRunning) => send("POST", "/api/service/restart", { cancel_running: cancelRunning }),
  cancelRestart: () => send("DELETE", "/api/service/restart"),
  serviceHold: (o2) => get("/api/service/hold", o2),
  holdService: (reason) => send("POST", "/api/service/hold", { reason }),
  liftHold: () => send("DELETE", "/api/service/hold"),
  fsDirs: (path2 = "") => get(`/api/fs/dirs${path2 ? `?path=${encodeURIComponent(path2)}` : ""}`, { quiet: true }),
  // Projects
  projects: () => get("/api/projects"),
  project: (slug) => get(proj(slug)),
  createProject: (p, o2) => send("POST", "/api/projects", p, o2),
  gitInit: (repoPath) => send("POST", "/api/projects/git-init", { repo_path: repoPath, confirm: true }),
  patchProject: (slug, p, o2) => send("PATCH", proj(slug), p, o2),
  deleteProject: (slug) => send("DELETE", proj(slug)),
  dropAllProjects: () => send("POST", "/api/projects/_all_", { confirm: true }),
  definitionOfDone: (slug, o2) => get(`${proj(slug)}/definition-of-done`, o2),
  limits: (slug) => get(`${proj(slug)}/limits`),
  putLimits: (slug, limits, o2) => send("PUT", `${proj(slug)}/limits`, { limits }, o2),
  // Backends, candidates, settings
  backends: () => get("/api/backends"),
  backendUsage: (name) => get(`/api/backends/${enc(name)}/usage`, { quiet: true }),
  createBackend: (b2, o2) => send("POST", "/api/backends", b2, o2),
  probeBackend: (host, apiType, key = "", backend = "", cliPath = "") => send("POST", "/api/backends/probe", { host, api_type: apiType, api_key: key, backend, cli_path: cliPath }, { quiet: true }),
  patchBackend: (name, b2, o2) => send("PATCH", `/api/backends/${enc(name)}`, b2, o2),
  retireBackend: (name, cancelRunning) => send("POST", `/api/backends/${enc(name)}/retire`, { cancel_running: cancelRunning }),
  extendWindows: (name, apply = true) => send("POST", `/api/backends/${enc(name)}/extend-windows`, { apply }),
  enableBackend: (name) => send("POST", `/api/backends/${enc(name)}/enable`),
  deleteBackend: (name) => send("DELETE", `/api/backends/${enc(name)}`),
  rests: () => get("/api/rests", { quiet: true }),
  wakeModel: (backend, model) => send("DELETE", `/api/rests?backend=${enc(backend)}&model=${enc(model)}`),
  holds: () => get("/api/holds", { quiet: true }),
  setHold: (backend, model, hold) => send("PUT", `/api/holds?backend=${enc(backend)}&model=${enc(model)}&hold=${hold}`),
  checkModels: (name) => send("POST", `/api/backends/${enc(name)}/check`),
  checkStatus: (name) => get(`/api/backends/${enc(name)}/check`, { quiet: true }),
  checkReviewers: (name, body = {}) => send("POST", `/api/backends/${enc(name)}/evals`, body),
  evalStatus: (name) => get(`/api/backends/${enc(name)}/evals`, { quiet: true }),
  candidates: () => get("/api/candidates"),
  appendCandidates: (body, o2) => send("POST", "/api/candidates/append", body, o2),
  appendProjectCandidates: (slug, body, o2) => send("POST", `${proj(slug)}/candidates/append`, body, o2),
  putCandidates: (role, candidates, o2) => send("PUT", `/api/candidates/${enc(role)}`, { candidates }, o2),
  putProjectCandidates: (slug, role, candidates, o2) => send("PUT", `${proj(slug)}/candidates/${enc(role)}`, { candidates }, o2),
  clearProjectCandidates: (slug, role) => send("DELETE", `${proj(slug)}/candidates/${enc(role)}`),
  settings: () => get("/api/settings"),
  putSettings: (s15, o2) => send("PUT", "/api/settings", s15, o2),
  peers: (o2) => get("/api/peers", o2),
  /** newPeerRequestID makes the id a remote nudge retry must reuse. */
  newPeerRequestID: () => {
    const bytes = new Uint8Array(16);
    if (globalThis.crypto?.getRandomValues) globalThis.crypto.getRandomValues(bytes);
    else for (let i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256);
    return Array.from(bytes, (b2) => b2.toString(16).padStart(2, "0")).join("");
  },
  invitePeer: (name) => send("POST", "/api/peers/invite", { name }),
  acceptPeer: (p) => send("POST", "/api/peers/accept", p),
  moveWork: (name, body) => send("POST", `/api/peers/${enc(name)}/delegate`, body),
  revokePeer: (name) => send("DELETE", `/api/peers/${enc(name)}`),
  syncBackends: (name, body, o2) => send("POST", `/api/peers/${enc(name)}/backends/sync`, body, o2),
  modelStats: (project = "") => get(`/api/stats/models${project ? `?project=${enc(project)}` : ""}`),
  strikeHistory: (project = "", limit = 50) => get(`/api/strikes?limit=${limit}${project ? `&project=${enc(project)}` : ""}`),
  installs: (backend) => get(`/api/backends/${enc(backend)}/installs`),
  startInstall: (backend, model, tier) => send("POST", `/api/backends/${enc(backend)}/install`, { model, tier }),
  cancelInstall: (id) => send("POST", `/api/installs/${id}/cancel`),
  importConfig: (config, apply) => send("POST", "/api/config/import", { config, apply }),
  clearStrikes: (backend, model, role) => send("POST", "/api/strikes/clear", { backend, model, role }),
  // Families
  listFamilies: (o2) => get("/api/families", o2),
  addFamily: (name, o2) => send("POST", "/api/families", { name }, o2),
  renameFamily: (oldName, newName, o2) => send("PATCH", "/api/families", { old: oldName, new: newName }, o2),
  deleteFamily: (name, confirm2 = false, o2) => send("DELETE", "/api/families", { name, confirm: confirm2 }, o2),
  // Efforts
  efforts: (slug) => get(`${proj(slug)}/efforts`),
  backlog: (o2) => get("/api/backlog", o2),
  parkEffort: (slug, id, priority, startCondition) => send("POST", `${eff(slug, id)}/park`, { priority, start_condition: startCondition }),
  unparkEffort: (slug, id) => send("POST", `${eff(slug, id)}/unpark`),
  effort: (slug, id) => get(eff(slug, id)),
  createEffort: (slug, title, deliberate, o2, budget) => send("POST", `${proj(slug)}/efforts`, { title, deliberate, ...budget }, o2),
  patchEffort: (slug, id, patch, o2) => send("PATCH", eff(slug, id), patch, o2),
  importFRD: (slug, frdJSON, o2) => send("POST", `${proj(slug)}/efforts/import`, frdJSON, o2),
  abandonEffort: (slug, id) => send("POST", `${eff(slug, id)}/abandon`),
  reviewDrySpell: (slug, id, action) => send("POST", `${eff(slug, id)}/review-dry-spell`, { action }),
  reviewDrySpellEffort: (slug, id, action) => send("POST", `${eff(slug, id)}/review-dry-spell`, { action }),
  drySpell: (slug, id, action) => send("POST", `${eff(slug, id)}/review-dry-spell`, { action }),
  setYOLO: (slug, id, on2, confirm2) => send("POST", `${eff(slug, id)}/yolo`, { on: on2, confirm: confirm2 }),
  yoloInvariants: () => get("/api/yolo/invariants"),
  // FRD and plan documents
  frd: (slug, id, o2) => get(`${eff(slug, id)}/frd`, o2),
  putFRD: (slug, id, frd, o2) => send("PUT", `${eff(slug, id)}/frd`, frd, o2),
  frdRevisions: (slug, id) => get(`${eff(slug, id)}/frd/revisions`),
  frdRevision: (slug, id, n) => get(`${eff(slug, id)}/frd/revisions/${n}`),
  approveFRD: (slug, id, revision) => send("POST", `${eff(slug, id)}/frd/approve`, revision === void 0 ? {} : { revision }),
  draftFRD: (slug, id, description, polish, o2) => send("POST", `${eff(slug, id)}/frd/draft`, { description, polish }, o2),
  draftState: (slug, id, o2) => get(`${eff(slug, id)}/frd/draft`, o2),
  frdSize: (slug, id, o2) => get(`${eff(slug, id)}/size`, o2),
  splitFRD: (slug, id, o2) => send("POST", `${eff(slug, id)}/frd/split`, {}, o2),
  frdParts: (slug, id, o2) => get(`${eff(slug, id)}/frd/parts`, o2),
  startPart: (slug, id, n, o2) => send("POST", `${eff(slug, id)}/frd/parts/${n}/start`, void 0, o2),
  generatePlan: (slug, id) => send("POST", `${eff(slug, id)}/plan/generate`),
  plan: (slug, id, o2) => get(`${eff(slug, id)}/plan`, o2),
  putPlan: (slug, id, plan, o2) => send("PUT", `${eff(slug, id)}/plan`, plan, o2),
  planRounds: (slug, id) => get(`${eff(slug, id)}/plan/rounds`),
  planRevisions: (slug, id) => get(`${eff(slug, id)}/plan/revisions`),
  planRevision: (slug, id, n) => get(`${eff(slug, id)}/plan/revisions/${n}`),
  approvePlan: (slug, id) => send("POST", `${eff(slug, id)}/plan/approve`),
  /** reopenPlan clears a halted plan so planning can run again. */
  reopenPlan: (slug, id) => send("POST", `${eff(slug, id)}/plan/reopen`),
  // Queue and tasks
  compile: (slug, id) => send("POST", `${eff(slug, id)}/compile`),
  queue: (slug, id, o2) => get(`${eff(slug, id)}/queue`, o2),
  /** gitCommands lists the commands to merge and push a complete effort's branch; agentflow runs none of them (GIT4). */
  gitCommands: (slug, id, o2) => get(`${eff(slug, id)}/git-commands`, o2),
  approveQueue: (slug, id, hash, o2) => send("POST", `${eff(slug, id)}/queue/approve`, { hash }, o2),
  tasks: (slug, id) => get(`${eff(slug, id)}/tasks`),
  task: (slug, id, key) => get(`${eff(slug, id)}/tasks/${enc(key)}`),
  /** editTask answers with the queue. A queue that was approved stays approved (the edit is the review) and a run goes on; one still in draft stays in draft. */
  editTask: (slug, id, key, def, o2) => send("PUT", `${eff(slug, id)}/tasks/${enc(key)}?approve=true`, def, o2),
  retryTask: (slug, id, key, clean) => send("POST", `${eff(slug, id)}/tasks/${enc(key)}/retry`, { clean }),
  /** applyResolution carries out the resolver's advice on a halted task (resolver_mode advise). */
  applyResolution: (slug, id, key) => send("POST", `${eff(slug, id)}/tasks/${enc(key)}/resolution/apply`, {}),
  /** allowTaskFiles adds the files a stopped task asked for to its list and retries it in the same worktree (AF-13); no files allows them all. */
  allowTaskFiles: (slug, id, key, files = []) => send("POST", `${eff(slug, id)}/tasks/${enc(key)}/allow-files`, { files }),
  overrideTask: (slug, id, key, reason, action) => send("POST", `${eff(slug, id)}/tasks/${enc(key)}/override`, { reason, action }),
  // Run control: answers with the project's overview
  run: (slug, op) => send("POST", `${proj(slug)}/run/${op}`)
};
function exportURL(effort, format, doc, revision) {
  const base = doc ? `/api/efforts/${effort}/${doc}/export` : `/api/efforts/${effort}/export`;
  return `${base}?format=${format}${revision ? `&revision=${revision}` : ""}`;
}
function seatTerminalURL(callsign) {
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  return `${proto}//${location.host}/api/seats/${encodeURIComponent(callsign)}/terminal`;
}
function peerSeatTerminalURL(name, callsign) {
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  return `${proto}//${location.host}/api/peers/${encodeURIComponent(name)}/seats/${encodeURIComponent(callsign)}/terminal`;
}
function stageStreamURL(stage) {
  return `/api/stages/${stage}/stream`;
}

// web/agentflow/js/dom.ts
function h(tag, props = {}, ...children) {
  const el2 = document.createElement(tag);
  if (props.class) el2.className = props.class;
  if (props.text !== void 0) el2.textContent = props.text;
  for (const [name, value] of Object.entries(props.attrs ?? {})) {
    if (/^on/i.test(name)) throw new Error(`h: attribute ${name} refused; use props.on`);
    if (value === null || value === void 0 || value === false) continue;
    el2.setAttribute(name, value === true ? "" : String(value));
  }
  for (const [name, fn2] of Object.entries(props.on ?? {})) el2.addEventListener(name, fn2);
  append(el2, children);
  return el2;
}
function append(el2, children) {
  for (const c of children) {
    if (c === null || c === void 0 || c === false) continue;
    el2.appendChild(typeof c === "string" || typeof c === "number" ? document.createTextNode(String(c)) : c);
  }
}
function replace(host, ...children) {
  host.textContent = "";
  append(host, children);
}
var CHIP_ALIAS = {
  running: "in-progress",
  pausing: "review",
  paused: "review",
  // Plan review verdicts (RP2).
  approve: "passed",
  revise: "repair",
  reject: "failed"
};
function statusKey(status) {
  const key = status.toLowerCase().replace(/[^a-z0-9]+/g, "-");
  return CHIP_ALIAS[key] ?? key;
}
function chip(status) {
  return h("span", { class: `status-chip status-${statusKey(status)}`, text: status.replace(/_/g, " ") });
}

// web/agentflow/js/autosave.ts
var AUTOSAVE_DELAY_MS = 5e3;
var timing = { delay: AUTOSAVE_DELAY_MS };
var registry = /* @__PURE__ */ new Set();
var listeners = /* @__PURE__ */ new Set();
var changed = () => listeners.forEach((fn2) => fn2());
var onScreen = (e) => e.status.isConnected !== false;
var MARKS = {
  idle: { text: "", title: "" },
  pending: { text: "\u2026", title: "Unsaved changes: saves after a few seconds without typing" },
  saving: { text: "\u21BB", title: "Saving" },
  saved: { text: "\u2713", title: "Saved" },
  failed: { text: "\u26A0", title: "Not saved: fix the field marked above, then change something to try again" }
};
function autosave(o2) {
  const status = h("span", { class: "autosave-state", attrs: { "data-role": "autosave-state", "aria-live": "polite" } });
  let saved = o2.startDirty ? null : o2.snapshot();
  let timer2;
  let busy = false;
  let current = "idle";
  const mark = (k) => {
    current = k;
    status.textContent = MARKS[k].text;
    status.setAttribute("title", MARKS[k].title);
    status.setAttribute("data-state", k);
    changed();
  };
  mark("idle");
  const run = async () => {
    timer2 = void 0;
    if (busy) {
      timer2 = setTimeout(() => void run(), o2.delay ?? timing.delay);
      return;
    }
    const now = o2.snapshot();
    if (now === saved) {
      mark("idle");
      return;
    }
    busy = true;
    mark("saving");
    let ok = false;
    try {
      ok = await o2.save();
    } catch {
      ok = false;
    }
    busy = false;
    if (ok) saved = now;
    if (timer2 === void 0) mark(ok ? "saved" : "failed");
  };
  const touch = () => {
    if (timer2 !== void 0) clearTimeout(timer2);
    mark(o2.snapshot() === saved ? "idle" : "pending");
    timer2 = setTimeout(() => void run(), o2.delay ?? timing.delay);
  };
  const entry = { status, state: () => current, flush: () => api2.flush() };
  registry.add(entry);
  const api2 = {
    status,
    watch(el2) {
      el2.addEventListener("input", touch);
      el2.addEventListener("change", touch);
    },
    touch,
    async flush() {
      if (timer2 !== void 0) clearTimeout(timer2);
      await run();
    },
    stop() {
      if (timer2 !== void 0) clearTimeout(timer2);
      timer2 = void 0;
      registry.delete(entry);
      changed();
    }
  };
  return api2;
}
var ROLLUP = {
  idle: { text: "\u2713", title: "All changes are saved" },
  pending: { text: "\u2026", title: "Changes are saving by themselves: click to save now" },
  failed: { text: "\u26A0", title: "Something was not saved: click to go to it" }
};
function rollup() {
  let out = "idle";
  for (const e of registry) {
    if (!onScreen(e)) {
      if (e.state() !== "pending" && e.state() !== "saving") registry.delete(e);
      continue;
    }
    const s15 = e.state();
    if (s15 === "failed") return "failed";
    if (s15 === "pending" || s15 === "saving") out = "pending";
  }
  return out;
}
async function saveAll() {
  await Promise.all([...registry].filter((e) => e.state() === "pending").map((e) => e.flush()));
}
function mountSaveMark(host) {
  const el2 = h("button", { class: "icon-btn autosave-mark", attrs: { type: "button", "data-role": "save-mark", "aria-live": "polite" } });
  const draw = () => {
    const r = rollup();
    el2.textContent = ROLLUP[r].text;
    el2.setAttribute("title", ROLLUP[r].title);
    el2.setAttribute("aria-label", ROLLUP[r].title);
    el2.setAttribute("data-state", r);
  };
  el2.addEventListener("click", () => {
    const failed = [...registry].find((e) => onScreen(e) && e.state() === "failed");
    if (failed) {
      failed.status.scrollIntoView?.({ block: "center", behavior: "smooth" });
      return;
    }
    void saveAll();
  });
  listeners.add(draw);
  draw();
  host.appendChild(el2);
  return () => {
    listeners.delete(draw);
    el2.parentNode?.removeChild(el2);
  };
}

// web/agentflow/js/events.ts
function backoffMs(failures2) {
  return Math.min(3e4, 1e3 * 2 ** Math.max(0, failures2));
}
var EVENT_NAME = "agentflow";
var URL2 = "/api/events";
var listeners2 = /* @__PURE__ */ new Set();
var source = null;
var failures = 0;
var timer = null;
var wanted = false;
function subscribe(fn2) {
  listeners2.add(fn2);
  return () => listeners2.delete(fn2);
}
function dispatch(data) {
  let ev;
  try {
    ev = JSON.parse(data);
  } catch {
    return;
  }
  if (!ev || typeof ev.type !== "string") return;
  for (const fn2 of [...listeners2]) fn2(ev);
}
function connect() {
  if (!wanted || source) return;
  const es2 = new EventSource(URL2);
  source = es2;
  es2.addEventListener(EVENT_NAME, (m) => {
    failures = 0;
    dispatch(m.data);
  });
  es2.onerror = () => {
    es2.close();
    if (source === es2) source = null;
    if (!wanted || timer) return;
    timer = setTimeout(() => {
      timer = null;
      connect();
    }, backoffMs(failures));
    failures++;
  };
}
function startEvents() {
  wanted = true;
  connect();
}
var TRANSIENT = /* @__PURE__ */ new Set(["planning", "compiling", "running"]);
function isTransient(status) {
  return status !== void 0 && TRANSIENT.has(status);
}
var pollSettings = { ms: 5e3 };
function startPoll(active2, fn2) {
  let busy = false;
  const id = setInterval(() => {
    if (busy || !active2()) return;
    busy = true;
    void Promise.resolve(fn2()).finally(() => {
      busy = false;
    });
  }, pollSettings.ms);
  return () => clearInterval(id);
}

// web/agentflow/js/attention.ts
import { showToast } from "/shared/dist/shared.mjs";
var MUTE_KEY = "agentflow:attention-muted";
function isAttentionMuted() {
  try {
    return localStorage.getItem(MUTE_KEY) === "1";
  } catch {
    return false;
  }
}
function setAttentionMuted(muted) {
  try {
    if (muted) localStorage.setItem(MUTE_KEY, "1");
    else localStorage.removeItem(MUTE_KEY);
  } catch {
  }
}
var SOUND_DATA_URL = "data:audio/wav;base64,UklGRhQBAABXQVZFZm10IBAAAAABAAEAoA8AAKAPAAABAAgAZGF0YfAAAAB/wMGBPjt6vsOGQTl1u8WKRDdwuMePRzVstMiUSjRnscmYTjNircqdUjNeqcuhVjJapculWjJWocupXjNSncqtYjNOmMmxZzRKlMi0bDVHj8e4cDdEisW7dTlBhsO+ejs+gcHAfz08fL/Cgz86d7zEiEI4c7nGjUU2brbIkUk1abPJlkw0Za/Km1AzYKvKn1QyXKfLo1gyWKPLp1wyVJ/Kq2AzUJvKr2U0TJbJs2k1SZHItm42RY3GuXM4QojEvHc6P4PCv3w8PX7AwYE+O3q+w4ZBOXW7xYpEN3C4x49HNWy0yJRKNGexyZhOM2Ktyp0=";
var preparedAudio = null;
function prepareAudio() {
  try {
    if (!preparedAudio) {
      if (typeof Audio !== "undefined") preparedAudio = new Audio(SOUND_DATA_URL);
      else if (typeof AudioContext !== "undefined") preparedAudio = new AudioContext();
    }
  } catch {
  }
  return preparedAudio;
}
async function setupAlerts() {
  try {
    if (typeof Notification !== "undefined" && Notification.permission === "default" && typeof Notification.requestPermission === "function") {
      const result = Notification.requestPermission();
      const resolved = result && typeof result.then === "function" ? await result : result;
      if (resolved === "granted") {
        try {
          Notification.permission = "granted";
        } catch {
        }
      }
    }
  } catch {
  }
  prepareAudio();
}
function isSeatBlocked(i) {
  return i.kind === "seat_question" || i.kind === "seat_silent" || i.kind === "seat_blocked" || i.kind === "seat_in_use";
}
function playAttentionSound() {
  if (isAttentionMuted()) return;
  try {
    const audio = preparedAudio ?? (typeof Audio !== "undefined" ? new Audio(SOUND_DATA_URL) : null);
    if (audio && typeof audio.play === "function") {
      const played = audio.play();
      if (played && typeof played.catch === "function") played.catch(() => {
      });
    } else if (audio && typeof audio.createOscillator === "function") {
      const ctx = audio;
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      gain.gain.value = 0.05;
      osc.connect(gain);
      gain.connect(ctx.destination);
      osc.start();
      osc.stop(ctx.currentTime + 0.12);
      osc.onended = () => {
        try {
          void ctx.close();
        } catch {
        }
      };
    } else if (typeof AudioContext !== "undefined") {
      const ctx = new AudioContext();
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      gain.gain.value = 0.05;
      osc.connect(gain);
      gain.connect(ctx.destination);
      osc.start();
      osc.stop(ctx.currentTime + 0.12);
      osc.onended = () => {
        try {
          void ctx.close();
        } catch {
        }
      };
    }
  } catch {
  }
}
function toast(text, kind) {
  try {
    return showToast(text, kind);
  } catch {
    return void 0;
  }
}
function itemKey(i) {
  const since = isAdvisory(i) ? 0 : i.since;
  return `${i.backend ?? i.project}/${i.effort}/${i.task ?? ""}/${i.stage ?? ""}/${i.kind}/${since}`;
}
function isAdvisory(i) {
  return i.kind === "conflicting_guidance" || i.kind === "conflicting_guidance_summary" || i.kind === "started_from_backlog";
}
function itemScope(i) {
  if (i.backend) return `backend ${i.backend}`;
  if (!i.project) return "";
  return i.effort > 0 ? `${i.project}, effort ${i.effort}` : i.project;
}
function titleWith(base, count) {
  const bare = base.replace(/^\(\d+\) /, "");
  return count > 0 ? `(${count}) ${bare}` : bare;
}
var AttentionBanner = class {
  constructor(host, deps, open = () => {
  }) {
    this.host = host;
    this.deps = deps;
    this.open = open;
    this.items = [];
    this.seen = null;
    // null until the first load: what was already there is not news
    this.requested = 0;
    this.applied = 0;
    this.off = null;
    this.stopPoll = null;
    this.preparedAudio = null;
  }
  mount() {
    this.off = subscribe((ev) => {
      if (ev.type === "state.changed" || ev.type === "project.run_state") void this.load();
    });
    this.stopPoll = startPoll(() => true, () => this.load());
    void this.load();
    return () => {
      this.off?.();
      this.stopPoll?.();
      this.off = this.stopPoll = null;
      this.announcement?.dismiss();
    };
  }
  async load() {
    const request = ++this.requested;
    try {
      const items = await this.deps.attention({ quiet: true });
      if (request < this.applied) return;
      this.applied = request;
      const next = [...new Map(items.map((item) => [itemKey(item), item])).values()];
      if (this.seen && JSON.stringify(next) === JSON.stringify(this.items)) return;
      this.items = next;
    } catch {
      return;
    }
    this.announce();
    this.render();
  }
  announce() {
    const action = this.items.filter((item) => !isAdvisory(item));
    const seen = this.seen;
    this.seen = new Set(action.map(itemKey));
    if (!seen) return;
    const added = action.filter((item) => !seen.has(itemKey(item)));
    if (!action.length) this.announcement?.dismiss();
    if (!added.length) return;
    const scope = itemScope(added[0]);
    const text = added.length > 1 ? `${added.length} new items need attention` : [scope, added[0].message].filter(Boolean).join(": ");
    this.announcement?.dismiss();
    this.announcement = toast(text, "notice");
    try {
      if (typeof Notification !== "undefined" && Notification.permission === "granted") {
        new Notification("AgentFlow needs you", { body: text, tag: "agentflow-attention", silent: isAttentionMuted() });
      }
    } catch {
    }
    if (added.some(isSeatBlocked)) this.playAttentionSound();
  }
  /** prepareAudio creates (once) and returns a reusable Audio instance. */
  prepareAudio() {
    try {
      if (!this.preparedAudio) {
        if (typeof Audio !== "undefined") this.preparedAudio = new Audio(SOUND_DATA_URL);
        else if (typeof AudioContext !== "undefined") this.preparedAudio = new AudioContext();
      }
    } catch {
    }
    if (this.preparedAudio) preparedAudio = this.preparedAudio;
    return this.preparedAudio;
  }
  /** setupAlerts enables desktop alerts and prepares reusable audio (user-initiated). */
  async setupAlerts() {
    try {
      if (typeof Notification !== "undefined" && Notification.permission === "default" && typeof Notification.requestPermission === "function") {
        const result = Notification.requestPermission();
        const resolved = result && typeof result.then === "function" ? await result : result;
        if (resolved === "granted") {
          try {
            Notification.permission = "granted";
          } catch {
          }
        }
      }
    } catch {
    }
    this.prepareAudio();
    this.render();
  }
  /** playAttentionSound plays a short beep unless muted, reusing prepared audio. */
  playAttentionSound() {
    if (isAttentionMuted()) return;
    try {
      const audio = this.preparedAudio ?? preparedAudio ?? (typeof Audio !== "undefined" ? new Audio(SOUND_DATA_URL) : null);
      if (audio && typeof audio.play === "function") {
        const played = audio.play();
        if (played && typeof played.catch === "function") played.catch(() => {
        });
      } else if (audio && typeof audio.createOscillator === "function") {
        const ctx = audio;
        const osc = ctx.createOscillator();
        const gain = ctx.createGain();
        gain.gain.value = 0.05;
        osc.connect(gain);
        gain.connect(ctx.destination);
        osc.start();
        osc.stop(ctx.currentTime + 0.12);
        osc.onended = () => {
          try {
            void ctx.close();
          } catch {
          }
        };
      } else if (typeof AudioContext !== "undefined") {
        const ctx = new AudioContext();
        const osc = ctx.createOscillator();
        const gain = ctx.createGain();
        gain.gain.value = 0.05;
        osc.connect(gain);
        gain.connect(ctx.destination);
        osc.start();
        osc.stop(ctx.currentTime + 0.12);
        osc.onended = () => {
          try {
            void ctx.close();
          } catch {
          }
        };
      }
    } catch {
    }
  }
  /** Aliases for the setup action. */
  setup() {
    return this.setupAlerts();
  }
  setupNotifications() {
    return this.setupAlerts();
  }
  enableAlerts() {
    return this.setupAlerts();
  }
  enableNotifications() {
    return this.setupAlerts();
  }
  enableDesktopAlerts() {
    return this.setupAlerts();
  }
  initAlerts() {
    return this.setupAlerts();
  }
  initNotifications() {
    return this.setupAlerts();
  }
  requestPermission() {
    return this.setupAlerts();
  }
  requestNotificationPermission() {
    return this.setupAlerts();
  }
  unlockAudio() {
    return this.setupAlerts();
  }
  enable() {
    return this.setupAlerts();
  }
  init() {
    return this.setupAlerts();
  }
  start() {
    return this.setupAlerts();
  }
  activate() {
    return this.setupAlerts();
  }
  allowNotifications() {
    return this.setupAlerts();
  }
  allowAlerts() {
    return this.setupAlerts();
  }
  allowDesktopAlerts() {
    return this.setupAlerts();
  }
  grantPermission() {
    return this.setupAlerts();
  }
  grantNotificationPermission() {
    return this.setupAlerts();
  }
  prepare() {
    return this.setupAlerts();
  }
  prepareNotificationSound() {
    return this.setupAlerts();
  }
  prepareAlertSound() {
    return this.setupAlerts();
  }
  setupAlert() {
    return this.setupAlerts();
  }
  enableAlert() {
    return this.setupAlerts();
  }
  prepareAlerts() {
    return this.setupAlerts();
  }
  initAlert() {
    return this.setupAlerts();
  }
  startAlerts() {
    return this.setupAlerts();
  }
  activateAlerts() {
    return this.setupAlerts();
  }
  requestAlerts() {
    return this.setupAlerts();
  }
  allowAlert() {
    return this.setupAlerts();
  }
  prepareSound() {
    return this.prepareAudio();
  }
  playSound() {
    this.playAttentionSound();
  }
  playAlertSound() {
    this.playAttentionSound();
  }
  playNotificationSound() {
    this.playAttentionSound();
  }
  /** Static audio preparation usable before any instance. */
  static prepareAudio() {
    return prepareAudio();
  }
  static prepareSound() {
    return prepareAudio();
  }
  static playAttentionSound() {
    playAttentionSound();
  }
  static playSound() {
    playAttentionSound();
  }
  /** Static setup action usable before any instance. */
  static setup() {
    return setupAlerts();
  }
  static setupAlerts() {
    return setupAlerts();
  }
  static setupNotifications() {
    return setupAlerts();
  }
  static enableAlerts() {
    return setupAlerts();
  }
  static enableNotifications() {
    return setupAlerts();
  }
  static enableDesktopAlerts() {
    return setupAlerts();
  }
  static initAlerts() {
    return setupAlerts();
  }
  static initNotifications() {
    return setupAlerts();
  }
  static requestPermission() {
    return setupAlerts();
  }
  static requestNotificationPermission() {
    return setupAlerts();
  }
  static unlockAudio() {
    return setupAlerts();
  }
  static enable() {
    return setupAlerts();
  }
  static init() {
    return setupAlerts();
  }
  static start() {
    return setupAlerts();
  }
  static activate() {
    return setupAlerts();
  }
  static allowNotifications() {
    return setupAlerts();
  }
  static allowAlerts() {
    return setupAlerts();
  }
  static allowDesktopAlerts() {
    return setupAlerts();
  }
  static grantPermission() {
    return setupAlerts();
  }
  static grantNotificationPermission() {
    return setupAlerts();
  }
  static prepare() {
    return setupAlerts();
  }
  static setupAlert() {
    return setupAlerts();
  }
  static enableAlert() {
    return setupAlerts();
  }
  static prepareAlerts() {
    return setupAlerts();
  }
  static initAlert() {
    return setupAlerts();
  }
  static startAlerts() {
    return setupAlerts();
  }
  static activateAlerts() {
    return setupAlerts();
  }
  static requestAlerts() {
    return setupAlerts();
  }
  static allowAlert() {
    return setupAlerts();
  }
  /** toggleMute flips the persisted sound mute and re-renders the toggle. */
  mute() {
    return this.toggleMute();
  }
  unmute() {
    setAttentionMuted(false);
    this.render();
    return false;
  }
  toggleSound() {
    return this.toggleMute();
  }
  toggleMuted() {
    return this.toggleMute();
  }
  toggle() {
    return this.toggleMute();
  }
  /** toggleMute flips the persisted sound mute and re-renders the toggle. */
  toggleMute() {
    const next = !isAttentionMuted();
    setAttentionMuted(next);
    this.render();
    return next;
  }
  isMuted() {
    return isAttentionMuted();
  }
  setMuted(muted) {
    setAttentionMuted(muted);
    this.render();
  }
  render() {
    const action = this.items.filter((item) => !isAdvisory(item));
    const advisories = this.items.filter(isAdvisory);
    if (typeof document.title === "string") document.title = titleWith(document.title, action.length);
    if (this.items.length === 0) {
      const banner3 = h("div", { class: "warn-box attention-banner", attrs: { "data-role": "attention-banner" } });
      const muted2 = isAttentionMuted();
      const muteLabel2 = muted2 ? "Unmute sound" : "Mute sound";
      const muteBtn = h("button", { text: muteLabel2, attrs: { type: "button", "data-role": "mute", "aria-label": muteLabel2, "aria-pressed": muted2 ? "true" : "false" } });
      muteBtn.addEventListener("click", () => {
        this.toggleMute();
      });
      banner3.append(muteBtn);
      try {
        if (typeof Notification !== "undefined" && Notification.permission !== "granted") {
          const setupLabel = "Enable desktop alerts";
          const setupBtn = h("button", { text: setupLabel, attrs: { type: "button", "data-role": "setup", "aria-label": setupLabel } });
          setupBtn.addEventListener("click", () => {
            void this.setupAlerts();
          });
          banner3.append(setupBtn);
        }
      } catch {
      }
      replace(this.host, banner3);
      this.host.setAttribute("hidden", "");
      return;
    }
    const detailsOpen = this.host.querySelector?.("details")?.hasAttribute("open");
    const banner2 = h("div", { class: "warn-box attention-banner", attrs: { "data-role": "attention-banner" } });
    const muted = isAttentionMuted();
    const muteLabel = muted ? "Unmute sound" : "Mute sound";
    const btn = h("button", { text: muteLabel, attrs: { type: "button", "data-role": "mute", "aria-label": muteLabel, "aria-pressed": muted ? "true" : "false" } });
    btn.checked = muted;
    btn.addEventListener("click", () => {
      this.toggleMute();
    });
    banner2.append(btn);
    try {
      if (typeof Notification !== "undefined" && Notification.permission !== "granted") {
        const setupLabel = "Enable desktop alerts";
        const setupBtn = h("button", { text: setupLabel, attrs: { type: "button", "data-role": "setup", "aria-label": setupLabel } });
        setupBtn.addEventListener("click", () => {
          void this.setupAlerts();
        });
        banner2.append(setupBtn);
      }
    } catch {
    }
    if (action.length) banner2.append(
      h("p", { text: action.length === 1 ? "One item needs attention" : `${action.length} items need attention` }),
      h("ul", {}, ...action.map((item) => this.row(item)))
    );
    if (advisories.length) banner2.append(h(
      "details",
      { attrs: detailsOpen ? { open: "" } : {} },
      h("summary", { text: `Advisories (${advisories.length})` }),
      h("ul", {}, ...advisories.map((item) => this.row(item)))
    ));
    replace(this.host, banner2);
    this.host.removeAttribute("hidden");
  }
  row(i) {
    const row = h("li", {});
    const scope = itemScope(i);
    if (i.backend) row.append(h("strong", { text: scope }));
    else if (i.project) row.append(h("a", { text: scope, attrs: { href: "#", "data-project": i.project }, on: { click: (e) => {
      e.preventDefault();
      this.open(i.project);
    } } }));
    row.append(h("span", { text: scope ? ` \u2014 ${i.message}` : i.message }), ...this.needsFiles(i));
    return row;
  }
  /** needsFiles is a task_needs_files item's file list and its Allow button (AF-13). */
  needsFiles(i) {
    const allow = this.deps.allowTaskFiles;
    if (i.kind !== "task_needs_files" || !i.task || !i.needs_files?.length || !allow) return [];
    const task = i.task;
    return [
      h("ul", { class: "needs-files" }, ...i.needs_files.map((f) => h("li", {}, h("code", { text: f.path }), h("span", { text: ` \u2014 ${f.reason}` })))),
      h("button", {
        text: i.needs_files.length === 1 ? "Allow this file and retry" : `Allow these ${i.needs_files.length} files and retry`,
        attrs: { type: "button", "data-role": "allow-files" },
        on: { click: async (e) => {
          const btn = e.currentTarget ?? e.target;
          if (btn) btn.disabled = true;
          try {
            await allow(i.project, i.effort, task);
            toast(`${task}: files allowed; it continues in the same worktree`, "success");
          } catch (err) {
            toast(`${task}: ${err instanceof Error ? err.message : String(err)}`, "error");
            if (btn) btn.disabled = false;
          }
          void this.load();
        } }
      })
    ];
  }
};

// web/agentflow/js/seats.ts
function seatLabel(s15) {
  const where = [s15.project, s15.effort ? `effort ${s15.effort}` : "", s15.task ?? ""].filter(Boolean).join(", ");
  return `${where} \u2014 ${s15.role} on ${s15.backend} (stage ${s15.stage})`;
}
var SeatPanel = class {
  constructor(host, deps) {
    this.host = host;
    this.deps = deps;
    this.seats = [];
    this.count = h("p");
    this.list = h("ul");
    this.panel = h("div", { class: "seat-panel", attrs: { "data-role": "seat-panel" } }, this.count, this.list);
    this.rows = /* @__PURE__ */ new Map();
    this.requested = 0;
    this.applied = 0;
    this.armed = /* @__PURE__ */ new Set();
    // stages whose Cancel was pressed once
    this.off = null;
    this.stopPoll = null;
  }
  mount() {
    this.off = subscribe((ev) => {
      if (ev.type === "state.changed") void this.load();
    });
    this.stopPoll = startPoll(() => true, () => this.load());
    void this.load();
    return () => {
      this.off?.();
      this.stopPoll?.();
      this.off = this.stopPoll = null;
    };
  }
  async load() {
    const request = ++this.requested;
    try {
      const next = await this.deps.seats({ quiet: true });
      if (request < this.applied) return;
      this.applied = request;
      this.seats = next;
    } catch {
      return;
    }
    this.render();
  }
  async answer(stage, input) {
    const text = input.value.trim();
    if (!text) return;
    await this.deps.answerSeat(stage, text);
    input.value = "";
    await this.load();
  }
  async cancel(stage, button2) {
    if (!this.armed.has(stage)) {
      this.armed.add(stage);
      button2.textContent = "Really cancel the stage";
      return;
    }
    await this.deps.cancelSeat(stage);
    this.armed.delete(stage);
    button2.textContent = "Cancel";
    await this.load();
  }
  render() {
    const live = new Set(this.seats.map((s15) => s15.stage));
    for (const [stage, row] of this.rows) {
      if (live.has(stage)) continue;
      this.list.removeChild(row.el);
      this.rows.delete(stage);
      this.armed.delete(stage);
    }
    if (!live.size) {
      this.host.setAttribute("hidden", "");
      return;
    }
    if (this.panel.parentNode !== this.host) replace(this.host, this.panel);
    const label = live.size === 1 ? "One seat is working:" : `${live.size} seats are working:`;
    if (this.count.textContent !== label) this.count.textContent = label;
    for (const s15 of this.seats) {
      let row = this.rows.get(s15.stage);
      if (!row) {
        const input = h("input", { attrs: { type: "text", placeholder: "Answer the seat", "data-role": "seat-answer" } });
        const cancel = h("button", { text: "Cancel", attrs: { type: "button", "data-role": "seat-cancel" } });
        cancel.addEventListener("click", () => void this.cancel(s15.stage, cancel));
        const info = h("div");
        const el2 = h(
          "li",
          { attrs: { "data-stage": String(s15.stage) } },
          info,
          h(
            "div",
            { class: "seat-actions" },
            input,
            h("button", { text: "Send", attrs: { type: "button", "data-role": "seat-send" }, on: { click: () => void this.answer(s15.stage, input) } }),
            cancel
          )
        );
        row = { el: el2, info, signature: "" };
        this.rows.set(s15.stage, row);
        this.list.appendChild(el2);
      }
      const signature = JSON.stringify([seatLabel(s15), s15.attach, s15.model, s15.waiting?.message]);
      if (row.signature !== signature) {
        replace(
          row.info,
          h("span", { text: seatLabel(s15) }),
          s15.attach ? h("code", { class: "seat-attach", text: s15.attach, attrs: { "data-role": "seat-attach" } }) : h("span", { text: ` \u2014 ${s15.model} on BotChat` }),
          s15.waiting ? h("div", { class: "warn-box", text: s15.waiting.message }) : null
        );
        row.signature = signature;
      }
    }
    this.host.removeAttribute("hidden");
  }
};

// web/agentflow/js/health.ts
function healthMessage(hl2) {
  if (!hl2) return "";
  const parts = [];
  if (hl2.status !== "ok") {
    const oc = hl2.opencode;
    const why = oc?.error ? `: ${oc.error}` : "";
    parts.push(`AgentFlow is degraded. opencode is ${oc?.status ?? "unavailable"}${why}. Planning and running tasks will fail until it is fixed.`);
  }
  const loose = hl2.same_family_review ?? [];
  if (loose.length > 0) {
    parts.push(`Warning: same-family review is allowed for ${loose.join(", ")}. The worker's own model family, or its own model, may review its work there. This is a much weaker check; turn it off for real work.`);
  }
  return parts.join(" ");
}
var HealthBanner = class {
  constructor(host, deps) {
    this.host = host;
    this.deps = deps;
    this.health = null;
    this.stopPoll = null;
    this.off = null;
  }
  mount() {
    this.off = subscribe((ev) => {
      if (ev.type === "settings.update" || ev.type === "state.changed" || ev.type === "project.update") void this.load();
    });
    this.stopPoll = startPoll(() => healthMessage(this.health) !== "", () => this.load());
    void this.load();
    return () => {
      this.off?.();
      this.stopPoll?.();
      this.off = this.stopPoll = null;
    };
  }
  async load() {
    try {
      const next = await this.deps.health({ quiet: true });
      const same = this.health && healthMessage(next) === healthMessage(this.health);
      this.health = next;
      if (same) return;
    } catch {
      return;
    }
    this.render();
  }
  render() {
    const msg = healthMessage(this.health);
    if (msg) {
      replace(this.host, h("div", { class: "warn-box health-banner", attrs: { role: "alert", "data-role": "health-banner" } }, h("p", { text: msg })));
      this.host.removeAttribute("hidden");
    } else {
      replace(this.host);
      this.host.setAttribute("hidden", "");
    }
  }
};

// web/agentflow/js/peer-visibility.ts
var blockerText = {
  draft: "Prepare the FRD on the execution host.",
  plan_ready: "Review and approve the plan on the execution host.",
  queue_draft: "Review and approve the queue on the execution host.",
  paused: "Resume the effort on the execution host when ready.",
  stuck: "Repeated failure. Review the task on its execution host.",
  exhausted: "Attempts exhausted. Review the task on its execution host.",
  needs_input: "Supply the missing input on the execution host.",
  needs_attention: "Check the task on its execution host.",
  waiting: "Check task admission on the execution host.",
  awaiting_peer_result: "Waiting for the peer result to be verified and integrated.",
  missing_evidence: "Supply the missing result evidence, then retry integration on the owning host.",
  integration_conflict: "Resolve the integration conflict on the owning host, then retry integration.",
  verification_rejected: "Review the failed result verification on the owning host before retrying.",
  project_policy: "Review the project policy gate on the owning host."
};
var resultText = {
  waiting: "Waiting for peer result",
  finished: "Peer work finished",
  reviewed: "Peer result reviewed",
  received: "Peer result received",
  integrated: "Peer result integrated",
  blocked: "Peer result blocked"
};
function headroom(free, total) {
  if (free == null) return "unknown";
  const gib = (bytes) => (bytes / 2 ** 30).toFixed(1);
  return `${gib(free)} GiB available${total == null ? "" : ` of ${gib(total)} GiB`}`;
}
function hostCapacity(node) {
  const sample = node.visibility?.host;
  if (!sample || !sample.sampled_at) {
    return h("p", { class: "field-hint", text: "Host capacity unknown", attrs: { "data-role": "host-capacity" } });
  }
  const load = sample.load_1m;
  const cpu = sample.cores > 0 ? `${sample.cores} logical cores` : "core count unknown";
  const relative = load != null && sample.cores > 0 ? ` (${Math.round(load / sample.cores * 100)}% of core count)` : "";
  return h(
    "div",
    { attrs: { "data-role": "host-capacity" } },
    h("p", { class: "field-hint", text: `Capacity sampled ${new Date(sample.sampled_at).toLocaleString()}${node.stale ? " \xB7 stale" : ""}` }),
    h("p", { text: `1-minute load ${load == null ? "unknown" : load.toFixed(2)} \xB7 ${cpu}${relative}` }),
    h("p", { text: `Memory ${headroom(sample.memory_free_bytes, sample.memory_total_bytes)}${sample.memory_method ? ` \xB7 ${sample.memory_method}` : ""}` }),
    h("p", { text: `Data disk ${headroom(sample.disk_free_bytes, sample.disk_total_bytes)}` }),
    h("p", { text: `Executing stages ${sample.executing_stages ?? "unknown"}` })
  );
}
function renderNode(node, project) {
  const local = !node.peer;
  const v2 = node.visibility;
  const title = h("h4", { class: "pane-title", text: local ? `${node.name} \xB7 this host` : node.name });
  const state = h("p", {
    class: node.stale ? "field-error" : "field-hint",
    text: node.stale ? `Stale \xB7 ${node.issue || "Connection interrupted"}` : local ? "Local execution host" : "Peer connected",
    attrs: { "data-role": "peer-node-state" }
  });
  const contact = node.last_ok ? h("p", { class: "field-hint", text: `Last contact ${new Date(node.last_ok * 1e3).toLocaleString()}` }) : null;
  const capabilities = v2 ? h("p", {
    class: "field-hint",
    text: [`${v2.platform}/${v2.architecture}`, ...v2.capabilities].join(" \xB7 ")
  }) : null;
  const capacity = !v2 ? null : h("p", {
    text: v2.capacity.map((b2) => `${b2.name} ${b2.running ?? "unknown"}/${b2.slots} slots`).join(" \xB7 ") || "No execution backends"
  });
  const projects = v2?.projects.filter((p) => !project || p.slug === project) ?? [];
  const projectRows = projects.map((p) => h(
    "div",
    { attrs: { "data-peer-project": p.slug } },
    h("strong", { text: p.slug }),
    p.efforts.length ? h("ul", {}, ...p.efforts.map((e) => {
      const done = (e.progress.passed ?? 0) + (e.progress.overridden ?? 0);
      const progress = e.progress.total ? `${done}/${e.progress.total} tasks done \xB7 ${e.progress.running ?? 0} running` : "No task queue";
      const running = e.status === e.run_state ? e.status : `${e.status} \xB7 ${e.run_state}`;
      const result = resultText[e.result_state ?? ""];
      return h(
        "li",
        { attrs: { "data-peer-effort": e.id } },
        h("span", { text: `#${e.id} ${e.title} \xB7 ${running} \xB7 ${progress}` }),
        result ? h("div", { class: "field-hint", text: result, attrs: { "data-role": "peer-result" } }) : null,
        ...e.blockers.map((b2) => h("div", {
          class: b2.kind === "awaiting_peer_result" ? "field-hint" : "field-error",
          text: [b2.task, blockerText[b2.kind] || "Review this effort on its execution host."].filter(Boolean).join(" \xB7 ")
        }))
      );
    })) : h("p", { class: "field-hint", text: "No efforts" })
  ));
  return h(
    "div",
    { class: "peer-node", attrs: { "data-peer-node": node.peer || "local" } },
    title,
    state,
    contact,
    capabilities,
    hostCapacity(node),
    capacity,
    v2?.blocker ? h("p", { class: "field-error", text: v2.blocker }) : null,
    ...projectRows,
    !local && v2 && !projects.length ? h("p", { class: "field-hint", text: project ? "This project is not shared by the peer." : "No shared projects." }) : null
  );
}
function mountPeerVisibility(host, project, load = () => api.peerBoard({ quiet: true })) {
  let active2 = true;
  let enabled = true;
  let pending = false;
  let again = false;
  let previous = "";
  async function refresh() {
    if (!active2) return;
    if (pending) {
      again = true;
      return;
    }
    pending = true;
    try {
      do {
        again = false;
        try {
          const view = await load();
          if (!active2) return;
          enabled = true;
          const key = JSON.stringify(view);
          if (key !== previous) {
            previous = key;
            host.removeAttribute("hidden");
            replace(
              host,
              h("h3", { class: "pane-title", text: "Execution hosts" }),
              h("div", { class: "peer-node-list" }, renderNode(view.local), ...view.peers.map((p) => renderNode(p, project)))
            );
          }
        } catch (err) {
          if (!active2) return;
          if (err instanceof ApiError && err.status === 404) {
            previous = "";
            enabled = false;
            host.setAttribute("hidden", "");
            replace(host);
          }
        }
      } while (active2 && again);
    } finally {
      pending = false;
    }
  }
  const off = subscribe((ev) => {
    if (ev.type === "peer_visibility.update" || ev.type === "settings.update") void refresh();
  });
  const stop = startPoll(() => enabled, refresh);
  void refresh();
  return () => {
    active2 = false;
    off();
    stop();
  };
}
function withPeerVisibility(host, mount, project) {
  const local = h("div");
  const remote = h("section", { class: "peer-visibility", attrs: { hidden: "", "aria-label": "Execution hosts", "data-role": "peer-visibility" } });
  replace(host, local, remote);
  const dispose2 = mount(local);
  const disposePeer = mountPeerVisibility(remote, project);
  return () => {
    disposePeer();
    dispose2();
  };
}

// web/agentflow/js/overview.ts
import { confirmDialog as confirmDialog4, copyText as copyText2 } from "/shared/dist/shared.mjs";

// web/agentflow/js/forms.ts
import { createToggle } from "/shared/dist/shared.mjs";

// web/agentflow/js/icons.ts
var SVG_NS = "http://www.w3.org/2000/svg";
var line = (x1, y1, x2, y2) => ["line", { x1: String(x1), y1: String(y1), x2: String(x2), y2: String(y2) }];
var poly = (points) => ["polyline", { points }];
var path = (d) => ["path", { d }];
var SHAPES = {
  save: [path("M19 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h11l5 5v11a2 2 0 0 1-2 2z"), poly("17 21 17 13 7 13 7 21"), poly("7 3 7 8 15 8")],
  add: [line(12, 5, 12, 19), line(5, 12, 19, 12)],
  remove: [line(6, 6, 18, 18), line(18, 6, 6, 18)],
  trash: [poly("3 6 5 6 21 6"), path("M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"), path("M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2")],
  edit: [path("M17 3a2.83 2.83 0 1 1 4 4L7.5 20.5 2 22l1.5-5.5Z")],
  cancel: [line(6, 6, 18, 18), line(18, 6, 6, 18)],
  approve: [poly("20 6 9 17 4 12")],
  start: [poly("6 4 20 12 6 20")],
  pause: [line(8, 5, 8, 19), line(16, 5, 16, 19)],
  stop: [["rect", { x: "6", y: "6", width: "12", height: "12", rx: "1" }]],
  retry: [poly("1 4 1 10 7 10"), path("M3.51 15a9 9 0 1 0 2.13-9.36L1 10")],
  refresh: [poly("23 4 23 10 17 10"), poly("1 20 1 14 7 14"), path("M3.51 9a9 9 0 0 1 14.85-3.36L23 10M1 14l4.64 4.36A9 9 0 0 0 20.49 15")],
  copy: [["rect", { x: "9", y: "9", width: "13", height: "13", rx: "2" }], path("M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1")],
  up: [line(12, 19, 12, 5), poly("5 12 12 5 19 12")],
  down: [line(12, 5, 12, 19), poly("19 12 12 19 5 12")],
  folder: [path("M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z")],
  probe: [["circle", { cx: "11", cy: "11", r: "8" }], line(21, 21, 16.65, 16.65)],
  view: [path("M1 12s4-8 11-8 11 8 11 8-4 8-11 8-11-8-11-8z"), ["circle", { cx: "12", cy: "12", r: "3" }]],
  import: [path("M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"), poly("17 8 12 3 7 8"), line(12, 3, 12, 15)],
  sparkle: [path("M12 3l1.9 5.1L19 10l-5.1 1.9L12 17l-1.9-5.1L5 10l5.1-1.9z"), path("M19 15l.7 1.8 1.8.7-1.8.7L19 20l-.7-1.8-1.8-.7 1.8-.7z")],
  split: [["circle", { cx: "6", cy: "6", r: "3" }], ["circle", { cx: "6", cy: "18", r: "3" }], line(20, 4, 8.12, 15.88), line(14.47, 14.48, 20, 20), line(8.12, 8.12, 12, 12)],
  warn: [path("M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z"), line(12, 9, 12, 13), line(12, 17, 12.01, 17)],
  next: [line(5, 12, 19, 12), poly("12 5 19 12 12 19")],
  gauge: [path("M3.34 19a10 10 0 1 1 17.32 0"), line(12, 14, 16, 10)]
};
function icon(name) {
  const svg = document.createElementNS(SVG_NS, "svg");
  const attrs = {
    viewBox: "0 0 24 24",
    width: "1em",
    height: "1em",
    "aria-hidden": "true",
    focusable: "false",
    fill: "none",
    stroke: "currentColor",
    "stroke-width": "2",
    "stroke-linecap": "round",
    "stroke-linejoin": "round"
  };
  for (const [k, v2] of Object.entries(attrs)) svg.setAttribute(k, v2);
  for (const [tag, a] of SHAPES[name]) {
    const node = document.createElementNS(SVG_NS, tag);
    for (const [k, v2] of Object.entries(a)) node.setAttribute(k, v2);
    svg.append(node);
  }
  return svg;
}

// web/agentflow/js/forms.ts
function textInput(name, value, opts = {}) {
  const el2 = h("input", {
    class: "settings-input",
    attrs: { type: opts.type ?? "text", name, "data-field": name, placeholder: opts.placeholder, readonly: opts.readOnly }
  });
  el2.value = value;
  return el2;
}
function textArea(name, value, rows = 4) {
  const el2 = h("textarea", { class: "settings-input", attrs: { name, "data-field": name, rows } });
  el2.value = value;
  return el2;
}
function checkbox(name, checked) {
  const wrap = createToggle({ checked, onChange: () => void 0 });
  const input = wrap.firstChild;
  input.setAttribute("name", name);
  wrap.setAttribute("data-field", name);
  Object.defineProperty(wrap, "checked", { get: () => input.checked, set: (v2) => {
    input.checked = v2;
  } });
  return wrap;
}
function selectInput(name, options, value) {
  const el2 = h(
    "select",
    { class: "settings-input", attrs: { name, "data-field": name } },
    ...options.map(([v2, label]) => h("option", { text: label, attrs: { value: v2 } }))
  );
  el2.value = options.some(([v2]) => v2 === value) ? value : options[0]?.[0] ?? "";
  return el2;
}
function fieldRow(label, control, hint) {
  const err = h("div", { class: "field-error", attrs: { role: "alert", hidden: true } });
  const row = h(
    "div",
    { class: "wizard-field" },
    h("label", { text: label }),
    control,
    hint ? h("div", { class: "field-hint", text: hint }) : null,
    err
  );
  return {
    el: row,
    control,
    error(msg) {
      err.textContent = msg;
      if (msg) err.removeAttribute("hidden");
      else err.setAttribute("hidden", "");
    }
  };
}
function button(label, onClick, opts = {}) {
  const glyph = opts.icon !== void 0;
  const asIcon = glyph && !opts.word;
  return h("button", {
    class: "ui-modal-btn" + (opts.primary ? " ui-modal-btn-primary" : "") + (glyph ? " af-has-icon" : "") + (asIcon ? " af-icon-only" : ""),
    text: glyph ? void 0 : label,
    attrs: { type: "button", "data-action": opts.field, "data-op": opts.op, title: opts.unavailable || (glyph ? label : void 0), "aria-label": asIcon ? label : void 0, disabled: !!opts.unavailable, "aria-disabled": opts.unavailable ? "true" : void 0 },
    on: { click: opts.unavailable ? () => {
    } : onClick }
  }, glyph ? icon(opts.icon) : null, glyph && opts.word ? h("span", { text: label }) : null);
}
function section(title, ...children) {
  return h("div", { class: "settings-section" }, h("h4", { text: title }), ...children);
}
function badge(label, kind = "paid") {
  return h("span", { class: `badge badge-${kind}`, text: label });
}
function matchKey(field, keys) {
  if (!field) return void 0;
  const set = new Set(keys);
  const tries = [field, field.replace(/^limits\./, ""), field.replace(/\[.*$/, ""), field.replace(/^limits\./, "").replace(/[[.].*$/, "")];
  return tries.find((k) => set.has(k));
}
var FormErrors = class {
  constructor() {
    this.general = h("div", { class: "field-error", attrs: { role: "alert", hidden: true } });
    this.fields = /* @__PURE__ */ new Map();
  }
  add(key, f) {
    this.fields.set(key, f);
    return f;
  }
  clear() {
    for (const f of this.fields.values()) f.error("");
    this.setGeneral("");
  }
  setGeneral(msg) {
    this.general.textContent = msg;
    if (msg) this.general.removeAttribute("hidden");
    else this.general.setAttribute("hidden", "");
  }
  /** show displays err next to its field, or in the form-level line when it names none. */
  show(err) {
    const message = err instanceof Error ? err.message : String(err);
    const key = err instanceof ApiError ? matchKey(err.field, this.fields.keys()) : void 0;
    if (key) this.fields.get(key)?.error(message);
    else this.setGeneral(message);
  }
};
var RowsEditor = class {
  constructor(build, items, blank, addLabel, onChange = () => {
  }) {
    this.build = build;
    this.blank = blank;
    this.onChange = onChange;
    this.rows = [];
    this.list = h("div", { class: "wizard-list" });
    for (const it of items) this.addRow(it);
    this.el = h("div", {}, this.list, button(addLabel, () => this.addRow(this.blank(), true), { field: "add-row", icon: "add" }));
  }
  addRow(item, notify = false) {
    const ctl = this.build(item);
    this.rows.push(ctl);
    const row = h(
      "div",
      { class: "inline-row", attrs: { "data-row": this.rows.length - 1 } },
      ctl.el,
      button("Remove", () => {
        this.rows.splice(this.rows.indexOf(ctl), 1);
        this.list.removeChild(row);
        this.onChange();
      }, { field: "remove-row", icon: "remove" })
    );
    this.list.appendChild(row);
    if (notify) this.onChange();
  }
  read() {
    return this.rows.map((r) => r.read());
  }
};

// web/agentflow/js/yolo.ts
import { confirmDialog, showToast as showToast2 } from "/shared/dist/shared.mjs";
var defaultYoloDeps = () => ({
  setYOLO: api.setYOLO,
  yoloInvariants: api.yoloInvariants,
  confirm: (m, label = "Confirm") => confirmDialog(m, { confirmLabel: label }),
  notify: (m) => void showToast2(m, "success")
});
function yoloBadge() {
  return h("span", { class: "badge badge-warn", text: "YOLO", attrs: { "data-role": "yolo-badge", title: "YOLO is on: the human gates approve themselves" } });
}
function confirmText(effort, invariants) {
  return `Enable YOLO for effort #${effort.id}? The FRD-to-plan, plan-to-queue and queue approvals will happen automatically, and a stuck task is retried once. Still enforced:
` + invariants.map((i) => `- ${i.id}: ${i.text}`).join("\n");
}
var invariantCache = /* @__PURE__ */ new WeakMap();
function invariantsFor(deps) {
  let p = invariantCache.get(deps);
  if (!p) {
    p = deps.yoloInvariants();
    invariantCache.set(deps, p);
    p.catch(() => invariantCache.delete(deps));
  }
  return p;
}
function yoloControl(slug, effort, deps, onChanged) {
  const listHost = h("div", { attrs: { "data-role": "yolo-invariants" } });
  let invariants = [];
  const loading = invariantsFor(deps).then((inv) => {
    invariants = inv;
    replace(listHost, h(
      "details",
      {},
      h("summary", { text: "Always enforced, even under YOLO" }),
      h("ul", { class: "plan-review-notes" }, ...inv.map((i) => h("li", {}, h("strong", { text: i.id }), ` ${i.text}`)))
    ));
  }).catch(() => void 0);
  const toggle = async () => {
    if (effort.yolo) {
      try {
        await deps.setYOLO(slug, effort.id, false, false);
      } catch {
        return;
      }
      deps.notify("YOLO disabled");
    } else {
      await loading;
      if (!await deps.confirm(confirmText(effort, invariants), "Enable YOLO")) return;
      try {
        await deps.setYOLO(slug, effort.id, true, true);
      } catch {
        return;
      }
      deps.notify("YOLO enabled");
    }
    onChanged();
  };
  if (effort.status === "complete" || effort.status === "abandoned") return h("div", { attrs: { "data-role": "yolo" } }, effort.yolo ? yoloBadge() : null);
  return h(
    "div",
    { class: "detail-section", attrs: { "data-role": "yolo" } },
    h(
      "div",
      { class: "row-actions" },
      effort.yolo ? yoloBadge() : null,
      button(effort.yolo ? "Disable YOLO" : "Enable YOLO", () => void toggle(), { field: "toggle-yolo", icon: effort.yolo ? "cancel" : "approve", word: true })
    ),
    listHost
  );
}

// web/agentflow/js/current.ts
var picked = /* @__PURE__ */ new Map();
function isFinished(e) {
  return e.status === "complete" || e.status === "abandoned";
}
function chooseEffort(slug, efforts) {
  const want = picked.get(slug);
  return efforts.find((e) => e.id === want) ?? efforts.find((e) => !isFinished(e)) ?? efforts[efforts.length - 1];
}
function rememberEffort(slug, id) {
  picked.set(slug, id);
}
function subTabBlock(id, ef) {
  if (id === "frd") return "";
  if (!ef) return "Create an effort on the FRD tab first";
  switch (id) {
    case "plan":
      return ef.frd.latest > 0 ? "" : "Available once the FRD is saved";
    case "queue":
      return ef.queue || ef.status === "plan_approved" || ef.status === "compiling" ? "" : "Available once the plan is approved";
    case "board":
      return ef.queue?.status === "approved" ? "" : "Available once the queue is approved";
    default:
      return "";
  }
}
function forgetEfforts() {
  picked.clear();
}
function effortBar(slug, efforts, current, onPick, yolo) {
  const sel = selectInput("effort", efforts.map((e) => [String(e.id), `#${e.id} ${e.title}`]), String(current?.id ?? ""));
  sel.addEventListener("change", () => {
    rememberEffort(slug, Number(sel.value));
    onPick(Number(sel.value));
  });
  return h(
    "div",
    { class: "console-header" },
    h("span", { class: "pane-title", text: "Effort" }),
    sel,
    current ? chip(current.status) : null,
    current?.yolo && !yolo ? yoloBadge() : null,
    current && yolo ? yoloControl(slug, current, yolo.deps, yolo.onChanged) : null
  );
}

// web/agentflow/js/plan-view.ts
import { confirmDialog as confirmDialog2, showToast as showToast3 } from "/shared/dist/shared.mjs";
var defaultPlanDeps = () => ({
  efforts: api.efforts,
  plan: api.plan,
  planRounds: api.planRounds,
  planRevisions: api.planRevisions,
  planRevision: api.planRevision,
  generatePlan: api.generatePlan,
  approvePlan: api.approvePlan,
  reopenPlan: api.reopenPlan,
  confirm: (m) => confirmDialog2(m, { confirmLabel: "Approve" }),
  notify: (m) => void showToast3(m, "success")
});
var PLAN_TABS = ["planner", "architect", "critic"];
var list = (title, items) => items && items.length > 0 ? h("div", { class: "plan-section" }, h("h4", { text: title }), h("ul", {}, ...items.map((t) => h("li", { text: t })))) : null;
function renderPlan(p) {
  return h(
    "div",
    { class: "plan-content", attrs: { "data-role": "plan-doc" } },
    list("Principles", p.principles),
    list("Decision drivers", p.drivers),
    p.options?.length ? h(
      "div",
      { class: "plan-section" },
      h("h4", { text: "Options" }),
      ...p.options.map((o2) => h(
        "div",
        {},
        h("strong", { text: o2.name }),
        h("p", { text: o2.description }),
        list("Pros", o2.pros),
        list("Cons", o2.cons)
      ))
    ) : null,
    p.phases?.length ? h(
      "div",
      { class: "plan-section" },
      h("h4", { text: "Phases" }),
      ...p.phases.map((ph) => h(
        "div",
        { class: "phase-card" },
        h("div", { class: "phase-header" }, h("strong", { text: `${ph.id} ${ph.name}` })),
        h("div", { class: "phase-desc", text: ph.tasks_description }),
        ph.depends_on?.length ? h("div", { class: "phase-deps", text: `depends on ${ph.depends_on.join(", ")}` }) : null
      ))
    ) : null,
    p.adr ? h(
      "div",
      { class: "plan-section" },
      h("h4", { text: "Decision record" }),
      h("p", { text: p.adr.decision }),
      h("p", { text: p.adr.why }),
      list("Alternatives", p.adr.alternatives),
      list("Consequences", p.adr.consequences),
      list("Follow-ups", p.adr.followups)
    ) : null,
    list("Pre-mortem", p.premortem),
    list("Test plan", p.test_plan)
  );
}
function renderReview(r, role) {
  if (!r) return h("p", { class: "field-hint", text: `No ${role} review in this round yet.` });
  return h(
    "div",
    { class: "review-section", attrs: { "data-role": `review-${role}` } },
    h("div", { class: "row-actions" }, chip(r.verdict), h("span", { class: "field-hint", text: `on plan revision ${r.plan_revision}` })),
    r.summary ? h("p", { text: r.summary }) : null,
    r.issues?.length ? h("ul", { class: "plan-review-notes" }, ...r.issues.map((i) => h("li", {}, h("strong", { text: i.severity }), ` ${i.description}`, i.file ? ` (${i.file}${i.line ? ":" + i.line : ""})` : null))) : null
  );
}
function elapsedText(ms2) {
  const s15 = Math.max(0, Math.floor(ms2 / 1e3));
  return s15 < 60 ? `${s15}s` : `${Math.floor(s15 / 60)}m ${String(s15 % 60).padStart(2, "0")}s`;
}
function stageName(status, rounds, latestRevision) {
  if (status === "plan_approved") return "Plan approved: the compile has not started or has stopped";
  if (status === "compiling") return "Compiler: turning the plan into tasks";
  if (status !== "planning") return "";
  const reviewed = Math.max(0, ...rounds.flatMap((r) => r.reviews.map((x) => x.plan_revision)));
  if (latestRevision === 0) return "Planner: drafting the first plan";
  if (latestRevision > reviewed) return `Architect: reviewing plan revision ${latestRevision}`;
  const last = rounds[rounds.length - 1];
  if (last && !last.reviews.some((x) => x.role === "critic")) return `Critic: reviewing round ${last.round}`;
  return `Planner: revising the plan after round ${last?.round ?? 1}`;
}
var PlanViewer = class {
  constructor(host, slug, deps) {
    this.host = host;
    this.slug = slug;
    this.deps = deps;
    this.efforts = [];
    this.state = null;
    this.rounds = [];
    this.revisions = [];
    this.round = 0;
    this.tab = "planner";
    this.docs = /* @__PURE__ */ new Map();
    this.viewing = null;
    this.loaded = false;
    // Set on dispose: a fetch still in flight must not draw or start a timer afterwards.
    this.disposed = false;
    this.off = null;
    this.stopPoll = null;
    this.ticker = null;
    this.elapsedEl = null;
    this.since = 0;
    this.lastView = "";
  }
  mount() {
    this.off = subscribe((ev) => {
      const mine = "project" in ev && ev.project === this.slug;
      if (ev.type === "state.changed" || mine && (ev.type === "effort.update" || ev.type === "project.update")) void this.load();
    });
    this.stopPoll = startPoll(() => isTransient(this.current?.status), () => this.load());
    void this.load();
    return () => {
      this.disposed = true;
      this.off?.();
      this.off = null;
      this.stopPoll?.();
      this.stopPoll = null;
      this.stopTicker();
    };
  }
  stopTicker() {
    if (this.ticker) clearInterval(this.ticker);
    this.ticker = null;
    this.elapsedEl = null;
  }
  async load() {
    try {
      this.efforts = await this.deps.efforts(this.slug);
    } catch {
      if (!this.loaded) return;
    }
    this.loaded = true;
    this.current = chooseEffort(this.slug, this.efforts);
    await this.loadPlan();
  }
  /**
   * loadPlan fetches the plan, rounds and revisions as one snapshot and swaps
   * it in whole, so the view never mixes a new status with old rounds. A failed
   * fetch keeps what is shown.
   */
  async loadPlan() {
    const ef = this.current;
    if (!ef) {
      this.state = null;
      this.rounds = [];
      this.revisions = [];
      this.viewing = null;
      this.latestDoc = void 0;
      this.render();
      return;
    }
    try {
      const [state, rounds, revisions] = await Promise.all([
        this.deps.plan(this.slug, ef.id),
        this.deps.planRounds(this.slug, ef.id),
        this.deps.planRevisions(this.slug, ef.id)
      ]);
      const revs = revisions ?? [];
      let latestDoc = state.plan;
      if (!latestDoc && revs.length > 0) {
        try {
          latestDoc = (await this.deps.planRevision(this.slug, ef.id, Math.max(...revs.map((r) => r.revision)))).json;
        } catch {
        }
      }
      if (this.current?.id !== ef.id) return;
      this.state = { ...state, warnings: rounds.warnings ?? state.warnings, waiting: rounds.waiting ?? state.waiting };
      this.current = { ...ef, status: state.status };
      this.rounds = (rounds.rounds ?? []).map((r) => ({ ...r, reviews: r.reviews ?? [] }));
      this.revisions = revs;
      this.latestDoc = latestDoc;
      if (this.viewing && !revs.some((r) => r.revision === this.viewing?.revision)) this.viewing = null;
    } catch {
    }
    const last = this.rounds[this.rounds.length - 1]?.round ?? 0;
    if (this.round === 0 || !this.rounds.some((r) => r.round === this.round)) this.round = last;
    await this.fetchRoundPlan();
    this.render();
  }
  /** The plan revision the planner produced for the selected round, from its reviews. */
  roundPlanRevision() {
    const r = this.rounds.find((x) => x.round === this.round);
    return r?.reviews[0]?.plan_revision ?? 0;
  }
  async fetchRoundPlan() {
    const ef = this.current;
    const rev = this.roundPlanRevision();
    if (!ef || rev === 0 || this.docs.has(rev * 1e3 + ef.id)) return;
    try {
      const d = await this.deps.planRevision(this.slug, ef.id, rev);
      if (d.json) this.docs.set(rev * 1e3 + ef.id, d.json);
    } catch {
    }
  }
  plannerDoc() {
    const ef = this.current;
    const rev = this.roundPlanRevision();
    if (ef && rev > 0) return this.docs.get(rev * 1e3 + ef.id);
    return this.state?.plan ?? this.latestDoc;
  }
  async generate() {
    const ef = this.current;
    if (!ef) return;
    try {
      await this.deps.generatePlan(this.slug, ef.id);
    } catch {
      return;
    }
    this.deps.notify("Planning started");
    await this.load();
  }
  async approve() {
    const ef = this.current;
    const st2 = this.state;
    if (!ef || !st2) return;
    if (st2.not_critic_approved && !await this.deps.confirm(
      "The critic did not approve this plan (the revision rounds ran out). Approve revision " + st2.revision + " anyway?"
    )) return;
    try {
      await this.deps.approvePlan(this.slug, ef.id);
    } catch {
      return;
    }
    this.deps.notify(`Approved plan revision ${st2.revision}`);
    await this.load();
  }
  /** reopen clears the halted plan (POST plan/reopen) and reloads the view. */
  async reopen() {
    const ef = this.current;
    if (!ef) return;
    try {
      await this.deps.reopenPlan(this.slug, ef.id);
    } catch {
      return;
    }
    this.deps.notify("Reopened the plan");
    await this.load();
  }
  async viewRevision(n) {
    const ef = this.current;
    if (!ef) return;
    try {
      this.viewing = await this.deps.planRevision(this.slug, ef.id, n);
    } catch {
      return;
    }
    this.render();
  }
  header(ef, st2) {
    const approved = this.revisions.find((r) => r.approved)?.revision;
    const canGenerate = ef.frd.latest > 0 && (ef.status === "draft" || ef.status === "plan_ready");
    const canApprove = ef.status === "plan_ready" && st2.revision > 0 && approved !== st2.revision;
    return h(
      "div",
      { class: "plan-header", attrs: { "data-role": "plan-header" } },
      h(
        "div",
        { class: "plan-meta" },
        chip(ef.status),
        st2.revision > 0 ? h("span", { class: "plan-frd-id", text: `revision ${st2.revision} \xB7 ${st2.rounds} round${st2.rounds === 1 ? "" : "s"}` }) : h("span", { class: "plan-frd-id", text: this.latestDoc ? "first draft, not reviewed yet" : "no plan yet" }),
        st2.not_critic_approved ? badge("not critic-approved", "warn") : null,
        approved ? badge(`revision ${approved} approved`, "ok") : null
      ),
      h(
        "div",
        { class: "plan-actions" },
        canGenerate ? button(st2.revision > 0 ? "Regenerate plan" : "Generate plan", () => void this.generate(), { field: "generate-plan", icon: "refresh" }) : null,
        canApprove ? button("Approve plan", () => void this.approve(), { primary: true, field: "approve-plan", icon: "approve" }) : null,
        st2.waiting ? button("Reopen plan", () => void this.reopen(), { field: "reopen-plan", icon: "refresh" }) : null
      )
    );
  }
  /** strip is the live indicator shown while the engine plans or compiles (compiling starts by itself once the plan is approved): stage, and time since the effort last changed. */
  strip(ef) {
    if (ef.status !== "planning" && ef.status !== "plan_approved" && ef.status !== "compiling") {
      this.stopTicker();
      return null;
    }
    const stage = stageName(ef.status, this.rounds, Math.max(0, ...this.revisions.map((r) => r.revision)));
    if (ef.status === "plan_approved") {
      this.stopTicker();
      return h(
        "div",
        { class: "progress-strip", attrs: { "data-role": "progress-strip", role: "status" } },
        h("div", { class: "row-actions" }, h("strong", { text: stage })),
        h("p", { class: "field-hint", text: "Press Compile on the Queue tab to try again." })
      );
    }
    this.since = ef.updated;
    const elapsed = h("span", { class: "field-hint", text: this.since > 0 ? elapsedText(Date.now() - this.since) : "", attrs: { "data-role": "elapsed" } });
    this.elapsedEl = elapsed;
    if (!this.ticker) {
      this.ticker = setInterval(() => {
        if (this.elapsedEl && this.since > 0) this.elapsedEl.textContent = elapsedText(Date.now() - this.since);
      }, 1e3);
    }
    return h(
      "div",
      { class: "progress-strip", attrs: { "data-role": "progress-strip", role: "status" } },
      h("div", { class: "row-actions" }, h("strong", { text: stage }), elapsed),
      h("div", { class: "progress-bar-wrap" }, h("div", { class: "progress-bar progress-indeterminate" }))
    );
  }
  roundTabs() {
    const review = (role) => this.rounds.find((r) => r.round === this.round)?.reviews.filter((x) => x.role === role).pop();
    return h(
      "div",
      {},
      h("div", { class: "tab-bar", attrs: { role: "tablist" } }, ...this.rounds.map((r) => h("button", {
        class: "tab-btn" + (r.round === this.round ? " active" : ""),
        text: `Round ${r.round}`,
        attrs: { type: "button", "data-round": r.round },
        on: { click: () => {
          this.round = r.round;
          void this.fetchRoundPlan().then(() => this.render());
        } }
      }))),
      h("div", { class: "tab-bar", attrs: { role: "tablist" } }, ...PLAN_TABS.map((t) => {
        const v2 = t === "planner" ? void 0 : review(t);
        return h("button", {
          class: "tab-btn" + (t === this.tab ? " active" : ""),
          attrs: { type: "button", "data-plan-tab": t },
          on: { click: () => {
            this.tab = t;
            this.render();
          } }
        }, t, v2 ? " " : null, v2 ? chip(v2.verdict) : null);
      })),
      this.tab === "planner" ? this.plannerDoc() ? renderPlan(this.plannerDoc()) : h("p", { class: "field-hint", text: "No plan for this round yet." }) : renderReview(review(this.tab), this.tab)
    );
  }
  revisionList() {
    const v2 = this.viewing;
    return section(
      "Plan revisions",
      this.revisions.length ? h("div", { class: "wizard-list" }, ...this.revisions.map((r) => h(
        "div",
        { class: "inline-row", attrs: { "data-revision": r.revision } },
        h("span", { text: `Revision ${r.revision} \xB7 ${r.created_by}` }),
        r.approved ? badge("approved", "ok") : null,
        button("View", () => void this.viewRevision(r.revision), { field: "view-revision", icon: "view" })
      ))) : h("p", { class: "field-hint", text: "No revisions yet." }),
      v2 ? h(
        "div",
        { attrs: { "data-role": "revision-view" } },
        h("h4", { text: `Revision ${v2.revision}${v2.approved ? " (approved)" : ""}` }),
        v2.json ? renderPlan(v2.json) : null,
        button("Close", () => {
          this.viewing = null;
          this.render();
        }, { field: "close-revision", icon: "cancel" })
      ) : null
    );
  }
  render() {
    const next = JSON.stringify([this.loaded, this.efforts, this.current, this.state, this.rounds, this.round, this.tab, this.latestDoc, this.viewing, this.revisions, this.plannerDoc()]);
    if (next === this.lastView) return;
    this.lastView = next;
    if (this.disposed) return;
    if (!this.loaded) {
      replace(this.host, h("p", { class: "field-hint", text: "Loading efforts\u2026" }));
      return;
    }
    const ef = this.current;
    const st2 = this.state;
    if (!ef || !st2) {
      this.stopTicker();
      replace(this.host, h("div", { class: "plan-empty" }, h("h3", { text: "No effort to plan" }), h("p", { text: "Create an effort and save its FRD on the FRD tab first." })));
      return;
    }
    const warnings = st2.warnings ?? [];
    replace(
      this.host,
      h(
        "div",
        { class: "settings-host" },
        effortBar(this.slug, this.efforts, ef, (id) => {
          this.current = this.efforts.find((e) => e.id === id);
          this.round = 0;
          void this.loadPlan();
        }),
        this.header(ef, st2),
        warnings.length ? h("div", { class: "warn-box", attrs: { "data-role": "plan-warnings" } }, ...warnings.map((w) => h("p", { text: w }))) : null,
        st2.waiting ? h("div", { class: "warn-box", attrs: { "data-role": "plan-waiting" } }, h("p", { text: `Waiting: ${st2.waiting}` })) : null,
        this.strip(ef),
        this.rounds.length > 0 || this.plannerDoc() ? this.roundTabs() : h("div", { class: "plan-empty" }, h("h3", { text: "No plan yet" }), h("p", { text: "Generate a plan once the FRD is saved." })),
        this.revisionList()
      )
    );
  }
};
function mountPlan(host, slug) {
  return new PlanViewer(host, slug, defaultPlanDeps()).mount();
}

// web/agentflow/js/merge-card.ts
function mergeBranch(ef, git) {
  return git?.branch || ef.integration_branch || `agentflow/effort-${ef.id}`;
}
function mergeCard(ef, git, copy) {
  const release = ef.release ?? git?.release;
  if (release) {
    const { state, branch: branch2, candidate, reason } = release;
    const heading = { merged: "Merged locally", prepared: "Local merge prepared", blocked: "Local merge blocked", verifying: "Local merge verifying", reviewing: "Local merge reviewing" }[state];
    return h(
      "div",
      { class: "merge-card", attrs: { "data-role": "git-commands" } },
      h("h4", { text: heading }),
      h("p", { text: ef.title }),
      h("p", { text: `Release branch: ${branch2}` }),
      candidate ? h("code", { text: candidate.commit }) : null,
      reason ? h("p", { text: reason }) : null
    );
  }
  const branch = mergeBranch(ef, git);
  const files = git?.files;
  return h(
    "div",
    { class: "merge-card", attrs: { "data-role": "git-commands" } },
    h("h4", { text: `Ready to merge: ${ef.title}` }),
    h("p", { text: `Nothing was merged into main. The finished work is on the branch ${branch}; main is unchanged until you merge it yourself. agentflow never merges into main and never pushes.` }),
    git?.commits?.length ? h("ul", { class: "plan-review-notes", attrs: { "data-role": "merge-commits" } }, ...git.commits.map((c) => h("li", { text: `${c.sha.slice(0, 7)} ${c.subject}` }))) : null,
    files !== void 0 || git?.diffstat ? h(
      "div",
      { attrs: { "data-role": "merge-diffstat" } },
      files !== void 0 ? h("p", { class: "field-hint", text: `${files} file${files === 1 ? "" : "s"} changed` }) : null,
      git?.diffstat ? h("pre", { class: "detail-mono", text: git.diffstat }) : null
    ) : null,
    git?.commands.length ? h(
      "div",
      {},
      h("p", { text: "To merge it, run:" }),
      ...git.commands.map((c) => h(
        "div",
        { class: "merge-command" },
        h("pre", { class: "detail-mono", text: c }),
        h("button", { class: "icon-btn", attrs: { type: "button", title: "Copy this command", "aria-label": "Copy this command", "data-action": "copy-command" }, on: { click: () => copy(c) } }, icon("copy"))
      ))
    ) : h("p", { class: "field-hint", text: `The commands could not be loaded. To merge, run: git merge --no-ff ${branch}` })
  );
}

// web/agentflow/js/unregister.ts
import { confirmDialog as confirmDialog3, copyText, openModal, showToast as showToast4 } from "/shared/dist/shared.mjs";
var defaultUnregisterDeps = () => ({
  deleteProject: api.deleteProject,
  confirm: (m, label = "Confirm") => confirmDialog3(m, { confirmLabel: label }),
  notify: (m) => void showToast4(m, "success"),
  showCommands: (slug, commands) => showBranchCommands(slug, commands, (t) => void copyText(t))
});
function unregisterBlock(p) {
  if (p.run_state !== "stopped") return "Stop the run first";
  if (p.effort) return "Finish or abandon the active effort first";
  return "";
}
async function unregister(deps, slug) {
  if (!await deps.confirm(`Unregister ${slug}? Its history is removed; the repository is not touched.`, "Unregister")) return false;
  let res;
  try {
    res = await deps.deleteProject(slug);
  } catch {
    return false;
  }
  deps.notify(`Unregistered ${slug}`);
  if (res.commands?.length) deps.showCommands(slug, res.commands);
  return true;
}
function branchCommands(slug, commands, copy) {
  return h(
    "div",
    { attrs: { "data-role": "branch-commands" } },
    h("p", { text: `${slug} is unregistered. Its branches are still in the repository; to delete them, run:` }),
    ...commands.map((c) => h(
      "div",
      { class: "merge-command" },
      h("pre", { class: "detail-mono", text: c }),
      h("button", { class: "icon-btn", attrs: { type: "button", title: "Copy this command", "aria-label": "Copy this command", "data-action": "copy-command" }, on: { click: () => copy(c) } }, icon("copy"))
    ))
  );
}
function showBranchCommands(slug, commands, copy) {
  openModal(branchCommands(slug, commands, copy), { title: "Branches left behind" });
}
var defaultDropAllDeps = () => ({
  dropAll: api.dropAllProjects,
  confirm: (m, label = "Confirm") => confirmDialog3(m, { confirmLabel: label }),
  notify: (m) => void showToast4(m, "success")
});
async function dropAll(deps, beforeDrop = () => {
}) {
  const warning = "Drop every project and effort? All their history, statistics and strikes are removed from AgentFlow, and any run in progress is stopped. Your backends, models, tiers, keys, candidate lists and settings stay, and so do your repositories and their branches. A copy of the database is saved first. This cannot be undone from here.";
  if (!await deps.confirm(warning, "Drop all")) return false;
  let res;
  beforeDrop();
  try {
    res = await deps.dropAll();
  } catch {
    return false;
  }
  deps.notify(`Dropped ${res.dropped.length} project${res.dropped.length === 1 ? "" : "s"}; database copy saved at ${res.archive}`);
  return true;
}

// web/agentflow/js/overview.ts
var defaultDeps = (open) => ({
  list: () => api.projects(),
  run: (slug, op) => api.run(slug, op),
  confirm: (m) => confirmDialog4(m, { confirmLabel: "Stop" }),
  open,
  efforts: api.efforts,
  gitCommands: api.gitCommands,
  copy: (t) => void copyText2(t),
  unregister: (slug) => unregister(defaultUnregisterDeps(), slug),
  dropAll: (before) => dropAll(defaultDropAllDeps(), before)
});
function buttonsFor(runState) {
  switch (runState) {
    case "running":
      return [{ op: "pause", label: "Pause", icon: "pause" }, { op: "stop", label: "Stop", icon: "stop" }];
    case "pausing":
      return [{ op: "start", label: "Resume", primary: true, icon: "start" }, { op: "stop", label: "Stop", icon: "stop" }];
    case "paused":
      return [
        { op: "start", label: "Resume", primary: true, icon: "start" },
        { op: "run-one", label: "Run one", icon: "start", word: true },
        { op: "stop", label: "Stop", icon: "stop" }
      ];
    default:
      return [{ op: "start", label: "Start", primary: true, icon: "start" }, { op: "run-one", label: "Run one", icon: "start", word: true }];
  }
}
function progressText(progress) {
  const total = progress.total ?? 0;
  const done = (progress.passed ?? 0) + (progress.overridden ?? 0);
  const pct2 = total > 0 ? Math.round(done / total * 100) : 0;
  const rest = Object.keys(progress).filter((k) => k !== "total" && k !== "passed" && progress[k] > 0).sort().map((k) => `${k.replace(/_/g, " ")} ${progress[k]}`);
  const head = total > 0 ? `${pct2}% \u2014 passed ${progress.passed ?? 0}/${total}` : "no queue yet";
  return { pct: pct2, text: [head, ...rest].join(" \xB7 ") };
}
var Overview = class {
  constructor(host, deps) {
    this.host = host;
    this.deps = deps;
    this.rows = [];
    /** Per project, the newest effort when it is complete (the project row's active effort is then null). */
    this.done = /* @__PURE__ */ new Map();
    this.git = /* @__PURE__ */ new Map();
    this.loaded = false;
    this.refreshing = false;
    /** true while Drop all projects runs: nothing is fetched and the stream is ignored. */
    this.dropping = false;
    this.again = false;
    this.off = null;
    this.stopPoll = null;
    this.lastView = "";
  }
  /** mount fetches the rows and starts listening to the event stream; it returns the dispose. */
  mount() {
    this.off = subscribe((ev) => this.handle(ev));
    this.stopPoll = startPoll(() => this.rows.some((r) => isTransient(r.effort?.status)), () => this.refresh());
    void this.refresh();
    return () => {
      this.off?.();
      this.off = null;
      this.stopPoll?.();
      this.stopPoll = null;
    };
  }
  /** refresh refetches the rows; overlapping calls collapse into one follow-up fetch. */
  async refresh() {
    if (this.dropping) return;
    if (this.refreshing) {
      this.again = true;
      return;
    }
    this.refreshing = true;
    try {
      do {
        this.again = false;
        try {
          const rows = await this.deps.list();
          if (this.dropping) return;
          this.rows = rows;
          await this.loadCompleted();
          this.loaded = true;
        } catch {
        }
        this.render();
      } while (this.again);
    } finally {
      this.refreshing = false;
    }
  }
  /** loadCompleted finds, for each project without an active effort, its newest effort when that is complete, with its git commands. */
  async loadCompleted() {
    const { efforts, gitCommands } = this.deps;
    this.done.clear();
    if (!efforts) return;
    for (const p of this.rows.filter((r) => !r.effort)) {
      try {
        const newest = (await efforts(p.slug)).reduce((m, e) => !m || e.id > m.id ? e : m, void 0);
        if (!newest || newest.status !== "complete") continue;
        this.done.set(p.slug, newest);
        if (gitCommands && !newest.release && !this.git.has(newest.id)) this.git.set(newest.id, await gitCommands(p.slug, newest.id, { quiet: true }).catch(() => null));
      } catch {
      }
    }
  }
  /** handle applies one stream event: run-state changes show at once, the rest refetch. */
  handle(ev) {
    if (this.dropping) return;
    switch (ev.type) {
      case "snapshot": {
        let stale = ev.projects.length !== this.rows.length;
        for (const p of ev.projects) {
          const row = this.rows.find((r) => r.slug === p.project);
          if (!row || (row.effort?.id ?? 0) !== p.effort) stale = true;
          else row.run_state = p.state;
        }
        this.render();
        if (stale) void this.refresh();
        return;
      }
      case "project.run_state": {
        const row = this.rows.find((r) => r.slug === ev.project);
        if (row) {
          row.run_state = ev.state;
          this.render();
        }
        void this.refresh();
        return;
      }
      case "project.update":
      case "project.delete":
      case "effort.update":
      case "task.update":
      case "state.changed":
        void this.refresh();
        return;
      default:
        return;
    }
  }
  async control(slug, op) {
    if (op === "stop" && !await this.deps.confirm(`Stop ${slug}? Running stages are cancelled.`)) return;
    try {
      const view = await this.deps.run(slug, op);
      const i = this.rows.findIndex((r) => r.slug === slug);
      if (i >= 0) this.rows[i] = view;
      this.render();
    } catch {
    }
  }
  render() {
    const next = JSON.stringify([this.loaded, this.dropping, this.rows, [...this.done], [...this.git]]);
    if (next === this.lastView) return;
    this.lastView = next;
    if (!this.loaded) {
      replace(this.host, h("p", { class: "field-hint", text: "Loading projects\u2026" }));
      return;
    }
    if (this.dropping) {
      replace(this.host, h("p", { class: "field-hint", text: "Dropping every project\u2026" }));
      return;
    }
    if (this.rows.length === 0) {
      replace(
        this.host,
        h(
          "div",
          { class: "plan-empty" },
          h("h3", { text: "No projects yet" }),
          h("p", { text: "Create a project to get started." }),
          button("New project", () => this.deps.open("+new"), { primary: true, op: "new-project", icon: "add" })
        )
      );
      return;
    }
    const drop = this.deps.dropAll;
    replace(
      this.host,
      drop ? h(
        "div",
        { class: "settings-actions" },
        button("Drop all projects", () => void this.dropEverything(), { op: "drop-all", icon: "trash", word: true })
      ) : null,
      h("ul", { class: "task-list" }, ...this.rows.map((r) => this.row(r)))
    );
  }
  /**
   * dropEverything lets go of the screen first: the rows go, nothing is fetched
   * and the stream is ignored while the request runs, so no request names a
   * project that is vanishing. Afterwards (or if it failed or was declined) the
   * list is read again.
   */
  async dropEverything() {
    try {
      await this.deps.dropAll?.(() => {
        this.dropping = true;
        this.rows = [];
        this.done.clear();
        this.git.clear();
        forgetEfforts();
        this.render();
      });
    } finally {
      this.dropping = false;
      await this.refresh();
    }
  }
  async unregisterRow(slug) {
    const row = this.rows.find((r) => r.slug === slug);
    if (!row || unregisterBlock(row) || !await this.deps.unregister?.(slug)) return;
    await this.refresh();
  }
  row(p) {
    const { pct: pct2, text } = progressText(p.progress ?? {});
    const ef = p.effort;
    const releaseEffort = ef?.release ? ef : this.done.get(p.slug);
    const bar = h("div", { class: "progress-bar-wrap" }, h("div", { class: "progress-bar", attrs: { style: `width: ${pct2}%` } }));
    const stallMinutes = p.stall_minutes ?? 10;
    const work = (p.current ?? []).length > 0 ? (p.current ?? []).map((w) => {
      const anyW = w;
      const started = Number(anyW.started ?? anyW.since ?? anyW.updated ?? 0);
      const stalled = anyW.stalled === true || String(w.state).toLowerCase() === "stalled" || started > 0 && Date.now() - started > stallMinutes * 60 * 1e3;
      const note = anyW.progress_note ?? anyW.last_progress ?? anyW.note ?? anyW.last_note ?? anyW.progress;
      const running = String(w.state).toLowerCase() === "running" || String(w.state).toLowerCase() === "stalled";
      const seat = anyW.seat ?? anyW.callsign ?? anyW.terminal_seat;
      const cls = `task-item-meta stage-status ${stalled ? "stalled status-stalled" : "working status-running"}`;
      const children = [
        h("span", { class: "stage-role", text: w.role }),
        " \xB7 ",
        h("span", { class: "stage-task", text: `${w.task || "effort"}${w.attempt ? ` (attempt ${w.attempt})` : ""}` }),
        " \xB7 ",
        h("span", { class: "stage-backend", text: w.backend }),
        "/",
        h("span", { class: "stage-model", text: w.model }),
        " \xB7 ",
        h("span", { class: "stage-state", text: w.state })
      ];
      if (running) {
        children.push(" \xB7 ");
        children.push(h("span", { class: "working-indicator", attrs: { "data-role": "working-indicator", "aria-hidden": "true" }, text: "\u25CF" }));
        if (started > 0) {
          children.push(" ");
          children.push(h("span", { class: "stage-elapsed", attrs: { "data-role": "elapsed" }, text: elapsedText(Date.now() - started) }));
        }
        if (note) {
          children.push(" \xB7 ");
          children.push(h("span", { class: "stage-progress-note", attrs: { "data-role": "progress-note" }, text: String(note) }));
        }
        if (seat) {
          children.push(" \xB7 ");
          const cs2 = String(seat);
          children.push(h("a", { class: "stage-terminal-link", text: "Open terminal", attrs: { href: anyW.attach ? String(anyW.attach) : seatTerminalURL(cs2), "data-role": "open-terminal" } }));
        }
      }
      return h("div", { class: cls, attrs: { "data-role": "stage-status", "data-state": w.state } }, ...children);
    }) : [h("div", { class: "task-item-meta", text: ef ? "no stage running" : "no active effort" })];
    const runnable = p.run_state !== "stopped" || !!ef && ["queue_approved", "running", "paused"].includes(ef.status);
    const buttons = (runnable ? buttonsFor(p.run_state) : []).map((b2) => button(b2.label, () => void this.control(p.slug, b2.op), { primary: b2.primary, op: b2.op, icon: b2.icon, word: b2.word }));
    const why = unregisterBlock(p);
    const trash = this.deps.unregister ? button(why ? `Unregister: ${why}` : "Unregister", () => void this.unregisterRow(p.slug), { field: "unregister-project", icon: "trash" }) : null;
    if (trash && why) trash.disabled = true;
    return h(
      "li",
      { class: "task-item", attrs: { "data-project": p.slug } },
      h(
        "div",
        { class: "task-item-meta" },
        h("a", { class: "task-item-title", text: p.slug, attrs: { href: "#", "data-open": p.slug }, on: {
          click: (e) => {
            e.preventDefault();
            this.deps.open(p.slug);
          }
        } }),
        runnable ? chip(p.run_state) : null,
        ef?.yolo ? yoloBadge() : null
      ),
      h("div", { class: "task-item-meta", text: ef ? `${ef.title} \xB7 ${ef.status.replace(/_/g, " ")}` : "no active effort" }),
      bar,
      h("div", { class: "progress-pct", text }),
      ...work,
      h("div", { class: "task-item-meta" }, ...buttons, trash),
      releaseEffort ? mergeCard(releaseEffort, this.git.get(releaseEffort.id) ?? null, (t) => this.deps.copy?.(t)) : null
    );
  }
};

// web/agentflow/js/backends.ts
import { confirmDialog as confirmDialog6, openModal as openModal4, showToast as showToast6 } from "/shared/dist/shared.mjs";

// web/agentflow/js/installs.ts
var defaultInstallDeps = () => ({
  installs: (b2) => api.installs(b2),
  start: (b2, m, t) => api.startInstall(b2, m, t),
  cancel: (id) => api.cancelInstall(id)
});
var TIERS = [["0", "not rated"], ["1", "tier 1 (strong)"], ["2", "tier 2 (capable)"], ["3", "tier 3 (light)"]];
function size(n) {
  if (n >= 1e9) return `${(n / 1e9).toFixed(1)} GB`;
  if (n >= 1e6) return `${Math.round(n / 1e6)} MB`;
  return `${n} B`;
}
function progressText2(i) {
  if (i.state === "running" && i.total > 0) return `${Math.round(100 * i.completed / i.total)}% of ${size(i.total)}`;
  return i.status;
}
var InstallPanel = class {
  constructor(backend, deps) {
    this.backend = backend;
    this.deps = deps;
    /** el is the panel's own root: it is re-rendered in place, so a card can move it. */
    this.el = h("div", { class: "install-panel", attrs: { "data-role": "install-panel" } });
    this.items = [];
    this.error = "";
    this.model = textInput("install-model", "", { placeholder: "model to install, e.g. devstral-small-2" });
    this.tier = selectInput("install-tier", TIERS, "0");
    this.results = h("div");
    this.lastResult = "";
    this.off = null;
    this.el.append(
      h(
        "div",
        { class: "install-form inline-row" },
        this.model,
        this.tier,
        button("Install", () => void this.start(), { field: "install", primary: true, word: true, icon: "add" })
      ),
      this.results
    );
  }
  mount() {
    this.off = subscribe((ev) => {
      if (ev.type !== "install.update" || ev.backend !== this.backend) return;
      const known = this.items.find((i) => i.id === ev.id);
      if (known) Object.assign(known, { state: ev.state, status: ev.status, completed: ev.completed, total: ev.total });
      else void this.load();
      this.render();
      if (known && ev.state !== "running") void this.load();
    });
    void this.load();
  }
  unmount() {
    this.off?.();
    this.off = null;
  }
  async load() {
    try {
      this.items = await this.deps.installs(this.backend);
    } catch {
    }
    this.render();
  }
  async start() {
    const submitted = this.model.value;
    const model = submitted.trim();
    this.error = "";
    try {
      await this.deps.start(this.backend, model, Number(this.tier.value));
      if (this.model.value === submitted) this.model.value = "";
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    }
    await this.load();
  }
  row(i) {
    const kind = i.state === "done" ? "ok" : i.state === "running" ? "muted" : "warn";
    return h(
      "div",
      { class: "install-row", attrs: { "data-install": String(i.id) } },
      h("strong", { text: i.model }),
      badge(i.state, kind),
      i.state === "running" && i.total > 0 ? h("progress", { attrs: { value: String(i.completed), max: String(i.total) } }) : null,
      h("span", { class: "field-hint", text: i.error ? i.error : progressText2(i) }),
      i.state === "running" ? button("Cancel", () => {
        void this.deps.cancel(i.id).then(() => this.load());
      }, { field: "cancel-install" }) : null
    );
  }
  render() {
    const signature = JSON.stringify([this.error, this.items.slice(0, 5)]);
    if (signature === this.lastResult) return;
    this.lastResult = signature;
    replace(
      this.results,
      this.error ? h("div", { class: "field-error", text: this.error, attrs: { "data-role": "install-error" } }) : null,
      ...this.items.slice(0, 5).map((i) => this.row(i))
    );
  }
};

// web/agentflow/js/candidates.ts
var ROLES = ["worker", "reviewer", "planner", "architect", "critic", "compiler", "resolver", "merger", "coordinator", "critique"];
function isPaid(backends, backend, model) {
  const b2 = backends.find((x) => x.name === backend);
  return !!b2 && (b2.paid || b2.models.some((m) => m.model === model && m.paid));
}
function unconsented(backends, rows) {
  return rows.filter((r) => isPaid(backends, r.backend, r.model) && !r.optIn);
}
function moveItem(list3, from, to) {
  const out = list3.slice();
  if (from < 0 || from >= out.length) return out;
  const [it] = out.splice(from, 1);
  out.splice(Math.max(0, Math.min(out.length, to)), 0, it);
  return out;
}
function dropIndex(mids, from, y) {
  return mids.filter((m, i) => i !== from && m < y).length;
}
function attachDrag(handle, row, getMove) {
  const release = (y) => {
    if (!Number.isFinite(y)) return;
    row.classList.remove("dragging");
    const rows = Array.from(row.parentElement?.children ?? []);
    const mids = rows.map((r) => {
      const b2 = r.getBoundingClientRect();
      return b2.top + b2.height / 2;
    });
    getMove()(dropIndex(mids, rows.indexOf(row), y));
  };
  handle.addEventListener("mousedown", (e) => {
    e.preventDefault();
    row.classList.add("dragging");
    const onUp = (ev) => {
      document.removeEventListener("mouseup", onUp);
      release(ev.clientY);
    };
    document.addEventListener("mouseup", onUp);
  });
  handle.addEventListener("touchstart", () => {
    row.classList.add("dragging");
    let y = NaN;
    const onMove = (ev) => {
      y = ev.touches[0].clientY;
      ev.preventDefault();
    };
    const onEnd = () => {
      handle.removeEventListener("touchmove", onMove);
      handle.removeEventListener("touchend", onEnd);
      release(y);
    };
    handle.addEventListener("touchmove", onMove, { passive: false });
    handle.addEventListener("touchend", onEnd);
  }, { passive: true });
}
function buildRoleEditor(o2) {
  const { role } = o2;
  const host = h("div", { class: "profile-card", attrs: { "data-role-editor": role } });
  const errors = new FormErrors();
  let focusIdx = -1;
  const edit = (fn2) => {
    o2.setDraft(fn2(o2.rows().map((r) => ({ ...r }))));
    draw();
    auto.touch();
  };
  let active2 = o2.backends.filter((b2) => !b2.retired);
  const pickBackend = selectInput("backend", active2.map((b2) => [b2.name, b2.name]), active2[0]?.name ?? "");
  const pickModel = selectInput("model", [], "");
  const fillModels = (keep = "") => {
    const b2 = active2.find((x) => x.name === pickBackend.value);
    replace(pickModel, ...(b2?.models ?? []).map((m) => h("option", { text: m.model + (m.paid ? " (paid)" : ""), attrs: { value: m.model } })));
    pickModel.value = b2?.models.some((m) => m.model === keep) ? keep : b2?.models[0]?.model ?? "";
  };
  pickBackend.addEventListener("change", () => fillModels());
  fillModels();
  const save = async () => {
    errors.clear();
    if (o2.rows().length === 0) {
      errors.show(new Error("A role needs at least one candidate: pick a backend and model and press Add candidate"));
      return false;
    }
    const missing = unconsented(o2.backends, o2.rows());
    if (missing.length > 0) {
      draw();
      errors.show(new Error(`Tick the paid opt-in for: ${missing.map((m) => `${m.backend}/${m.model}`).join(", ")}`));
      return false;
    }
    const submitted = o2.rows();
    try {
      await o2.save(submitted.map((r) => ({ backend: r.backend, model: r.model })));
    } catch (err) {
      errors.show(err);
      return false;
    }
    if (JSON.stringify(o2.rows()) === JSON.stringify(submitted)) o2.setDraft(null);
    draw();
    return true;
  };
  const auto = autosave({ snapshot: () => JSON.stringify(o2.rows()), save, startDirty: o2.hasDraft() });
  if (o2.hasDraft()) auto.touch();
  const handles = [];
  const headerAndRows = h("div");
  const actions = h("div", { class: "settings-actions" });
  const draw = () => {
    const list3 = o2.rows();
    handles.length = 0;
    replace(
      headerAndRows,
      h("div", { class: "profile-header" }, h("strong", { text: role }), o2.hasDraft() ? badge("unsaved", "warn") : null),
      h("div", { class: "wizard-list" }, ...list3.length === 0 ? [h("p", { class: "field-hint", text: o2.emptyNote })] : list3.map((r, i) => {
        const paid = isPaid(o2.backends, r.backend, r.model);
        const optIn = checkbox("opt_in", r.optIn);
        optIn.addEventListener("change", () => edit((all) => {
          all[i].optIn = optIn.checked;
          return all;
        }));
        const row = h("div", { class: "inline-row", attrs: { "data-candidate": `${role}:${i}` } });
        const handle = h("span", {
          class: "drag-handle",
          text: "\u283F",
          attrs: { role: "button", tabindex: 0, "data-action": "reorder", "aria-label": `Reorder ${r.backend} / ${r.model}: drag, or press the up and down arrow keys`, title: "Drag to reorder (or use the up and down arrow keys)" }
        });
        handles.push(handle);
        const moveTo = (to) => {
          if (to < 0 || to >= list3.length || to === i) return;
          focusIdx = to;
          edit((all) => moveItem(all, i, to));
        };
        handle.addEventListener("keydown", (ev) => {
          const key = ev.key;
          if (key !== "ArrowUp" && key !== "ArrowDown") return;
          ev.preventDefault();
          moveTo(i + (key === "ArrowUp" ? -1 : 1));
        });
        attachDrag(handle, row, () => moveTo);
        replace(
          row,
          handle,
          h("span", { text: `${i + 1}. ${r.backend} / ${r.model}` }),
          paid ? badge("paid") : null,
          paid ? h("span", { class: "inline-check" }, optIn, "I opt in to paid use") : null,
          button("Remove", () => edit((all) => all.filter((_2, j2) => j2 !== i)), { field: "remove", icon: "remove" })
        );
        return row;
      }))
    );
    replace(
      actions,
      ...o2.extra ?? [],
      auto.status,
      o2.hasDraft() ? button("Discard", () => {
        auto.stop();
        o2.setDraft(null);
        draw();
      }, { field: "discard", icon: "cancel" }) : null
    );
    if (focusIdx >= 0) handles[focusIdx]?.focus();
    focusIdx = -1;
  };
  replace(
    host,
    headerAndRows,
    h(
      "div",
      { class: "inline-row" },
      pickBackend,
      pickModel,
      button("Add candidate", () => {
        if (pickBackend.value && pickModel.value) {
          edit((all) => [...all, { backend: pickBackend.value, model: pickModel.value, optIn: !isPaid(o2.backends, pickBackend.value, pickModel.value) }]);
        }
      }, { field: "add-candidate", icon: "add" })
    ),
    errors.general,
    actions
  );
  o2.onRefresh?.((backends, catalogChanged) => {
    if (catalogChanged) {
      o2.backends = backends;
      active2 = backends.filter((b2) => !b2.retired);
      const previousBackend = pickBackend.value;
      const previousModel = pickModel.value;
      replace(pickBackend, ...active2.map((b2) => h("option", { text: b2.name, attrs: { value: b2.name } })));
      pickBackend.value = active2.some((b2) => b2.name === previousBackend) ? previousBackend : active2[0]?.name ?? "";
      fillModels(pickBackend.value === previousBackend ? previousModel : "");
    }
    if (!o2.hasDraft()) draw();
  });
  draw();
  return host;
}
function buildBulkEditor(o2) {
  const choices = (backends) => backends.filter((b2) => !b2.retired).flatMap((b2) => b2.models.filter((m) => m.tools !== "no" && !m.too_big).map((m) => ({
    backend: b2.name,
    model: m.model,
    paid: b2.paid || m.paid
  })));
  let models = choices(o2.backends);
  const modelOptions = () => [
    ["", "Choose provider / model"],
    ...models.map((m, i) => [String(i), `${m.backend} / ${m.model}${m.paid ? " (paid)" : ""}`])
  ];
  const picker = selectInput("bulk-model", modelOptions(), "");
  picker.setAttribute("aria-label", "Provider and model for multiple roles");
  const consent = checkbox("bulk-paid", false);
  consent.appendChild(h("span", { text: "Allow paid use for these roles" }));
  const paidLabel = h("span", { attrs: { hidden: true } }, consent);
  const roleBoxes = ROLES.map((role) => ({ role, box: checkbox(`bulk-${role}`, true) }));
  const options = h(
    "details",
    {},
    h("summary", { text: "Choose roles" }),
    h("div", { class: "inline-row" }, ...roleBoxes.map(({ role, box }) => {
      box.appendChild(h("span", { text: role }));
      return box;
    }))
  );
  const status = h("span", { attrs: { role: "status", "aria-live": "polite" } });
  const errors = new FormErrors();
  let busy = false;
  function update() {
    const selected = models[Number(picker.value)];
    const valid = picker.value !== "" && selected && (!selected.paid || consent.checked);
    const count = roleBoxes.filter(({ box }) => box.checked).length;
    add.textContent = count === ROLES.length ? "Add to all roles" : "Add to selected roles";
    if (valid && count && !busy) add.removeAttribute("disabled");
    else add.setAttribute("disabled", "");
  }
  const add = button("Add to all roles", () => void submit(), { field: "bulk-add", primary: true });
  picker.addEventListener("change", () => {
    consent.checked = false;
    if (picker.value !== "" && models[Number(picker.value)]?.paid) paidLabel.removeAttribute("hidden");
    else paidLabel.setAttribute("hidden", "");
    errors.clear();
    status.textContent = "";
    update();
  });
  consent.addEventListener("change", update);
  for (const { box } of roleBoxes) box.addEventListener("change", update);
  update();
  async function submit() {
    const model = models[Number(picker.value)];
    const roles = roleBoxes.filter(({ box }) => box.checked).map(({ role }) => role);
    if (busy || picker.value === "" || !model || !roles.length || model.paid && !consent.checked) return;
    status.textContent = "";
    errors.clear();
    if (roles.some((role) => o2.hasDraft(role))) {
      errors.show(new Error("Finish saving or discard the selected roles\u2019 pending edits first."));
      return;
    }
    busy = true;
    update();
    o2.editors.setAttribute("inert", "");
    controls.setAttribute("disabled", "");
    try {
      const result = await o2.append({ backend: model.backend, model: model.model, roles, paid_opt_in: model.paid && consent.checked });
      const parts = [];
      if (result.added.length) parts.push("Added to " + result.added.join(", ") + ".");
      if (result.present.length) parts.push("Already listed for " + result.present.join(", ") + ".");
      if (result.skipped.length) parts.push("Ineligible for " + result.skipped.join(", ") + ".");
      status.textContent = parts.join(" ");
      await o2.refresh(roles);
    } catch (err) {
      errors.show(err);
    } finally {
      controls.removeAttribute("disabled");
      o2.editors.removeAttribute("inert");
      busy = false;
      update();
    }
  }
  const controls = h(
    "fieldset",
    { class: "profile-card", attrs: { "data-role": "bulk-candidates" } },
    h("legend", { text: "Add a fallback model to role lists" }),
    o2.project ? h("p", { class: "field-hint", text: `New overrides for ${o2.project} start with the inherited order.` }) : null,
    h("div", { class: "inline-row" }, picker, paidLabel, add),
    options,
    errors.general,
    status
  );
  o2.onCatalogUpdate?.((backends) => {
    const next = choices(backends);
    if (JSON.stringify(next) === JSON.stringify(models)) return;
    const selected = picker.value === "" ? void 0 : models[Number(picker.value)];
    models = next;
    const index = models.findIndex((m) => m.backend === selected?.backend && m.model === selected.model);
    replace(picker, ...modelOptions().map(([value, text]) => h("option", { text, attrs: { value } })));
    picker.value = index < 0 ? "" : String(index);
    if (index < 0 || selected?.paid !== models[index].paid) consent.checked = false;
    if (index >= 0 && models[index].paid) paidLabel.removeAttribute("hidden");
    else paidLabel.setAttribute("hidden", "");
    update();
  });
  return controls;
}

// web/agentflow/js/configfile.ts
var defaultConfigDeps = () => ({ importConfig: (c, apply) => api.importConfig(c, apply) });
function describe(r) {
  const out = [];
  if (r.created_backends.length) out.push(`create backend(s): ${r.created_backends.join(", ")}`);
  if (r.updated_backends.length) out.push(`update backend(s), replacing their model lists: ${r.updated_backends.join(", ")}`);
  if (r.candidate_roles.length) out.push(`replace the candidate list of: ${r.candidate_roles.join(", ")}`);
  if (r.settings.length) out.push(`set: ${r.settings.join(", ")}`);
  if (out.length === 0) out.push("nothing to change");
  return out;
}
var ConfigPanel = class {
  constructor(deps, onApplied = () => {
  }) {
    this.deps = deps;
    this.onApplied = onApplied;
    this.el = h("div", { class: "config-panel", attrs: { "data-role": "config-panel" } });
    this.pending = null;
    this.report = null;
    this.error = "";
    this.done = "";
  }
  /** loadText reads the chosen file's text and asks the server what importing it would do. */
  async loadText(text) {
    this.error = "";
    this.done = "";
    this.report = null;
    this.pending = null;
    try {
      this.pending = JSON.parse(text);
    } catch {
      this.error = "That file is not JSON.";
      this.render();
      return;
    }
    try {
      this.report = await this.deps.importConfig(this.pending, false);
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
      this.pending = null;
    }
    this.render();
  }
  async apply() {
    if (this.pending === null) return;
    try {
      const r = await this.deps.importConfig(this.pending, true);
      this.done = `Imported: ${describe(r).join("; ")}.`;
      this.pending = null;
      this.report = null;
      this.error = "";
      this.onApplied();
    } catch (e) {
      this.error = e instanceof Error ? e.message : String(e);
    }
    this.render();
  }
  cancel() {
    this.pending = null;
    this.report = null;
    this.error = "";
    this.render();
  }
  render() {
    const file = h("input", { attrs: { type: "file", accept: ".json,application/json", "data-field": "config-file" } });
    file.addEventListener("change", () => {
      const f = file.files?.[0];
      if (f) void f.text().then((t) => this.loadText(t));
    });
    const r = this.report;
    replace(
      this.el,
      h(
        "div",
        { class: "inline-row" },
        h("a", { class: "ui-modal-btn", text: "Export configuration", attrs: { href: "/api/config/export", download: "", "data-role": "export-config" } }),
        h("span", { class: "field-hint", text: "Import a configuration file:" }),
        file
      ),
      h("p", { class: "field-hint", text: "The file holds backends, models, tiers, tool flags, candidate lists and limits. It holds no projects and no API keys." }),
      this.error ? h("div", { class: "field-error", text: this.error, attrs: { "data-role": "config-error" } }) : null,
      this.done ? h("div", { class: "field-hint", text: this.done, attrs: { "data-role": "config-done" } }) : null,
      r ? h(
        "div",
        { class: "warn-box", attrs: { "data-role": "config-preview" } },
        h("strong", { text: "Importing this file would:" }),
        h("ul", {}, ...describe(r).map((t) => h("li", { text: t }))),
        ...r.warnings.map((w) => h("p", { class: "field-hint", text: w })),
        h(
          "div",
          { class: "inline-row" },
          button("Apply import", () => void this.apply(), { primary: true, field: "apply-import" }),
          button("Cancel", () => this.cancel(), { field: "cancel-import" })
        )
      ) : null
    );
  }
};

// web/agentflow/js/familieslist.ts
import { confirmDialog as confirmDialog5, openModal as openModal2 } from "/shared/dist/shared.mjs";
var defaultFamiliesDeps = () => ({
  listFamilies: () => api.listFamilies({ quiet: true }),
  addFamily: (name) => api.addFamily(name, { quiet: true }),
  renameFamily: (oldName, newName) => api.renameFamily(oldName, newName, { quiet: true }),
  deleteFamily: (name, confirm2 = false) => api.deleteFamily(name, confirm2, { quiet: true }),
  confirm: (m, label = "Confirm") => confirmDialog5(m, { confirmLabel: label })
});
var FamiliesList = class {
  constructor(deps) {
    this.deps = deps;
    this.items = [];
    this.list = h("div", { class: "wizard-list", attrs: { "data-role": "families" } });
    this.err = h("div", { class: "field-error", attrs: { role: "alert", hidden: true } });
    const name = textInput("name", "", { placeholder: "new family name" });
    this.el = h(
      "div",
      { class: "families-list", attrs: { "data-role": "families-list" } },
      this.err,
      h(
        "div",
        { class: "inline-row" },
        name,
        button("Add", () => void this.add(name), { field: "add-family", icon: "add" })
      ),
      this.list
    );
  }
  async load() {
    try {
      this.items = await this.deps.listFamilies();
    } catch (err) {
      this.showError(err);
      return;
    }
    this.render();
  }
  render() {
    replace(this.list, ...this.items.map((f) => this.row(f)));
  }
  row(f) {
    const rename = textInput("rename", f.name);
    return h(
      "div",
      { class: "inline-row", attrs: { "data-family": f.name } },
      h("code", { text: f.name }),
      rename,
      button("Rename", () => void this.rename(f.name, rename), { field: "rename-family", icon: "edit" }),
      button("Delete", () => void this.remove(f.name), { field: "delete-family", icon: "remove" })
    );
  }
  async add(input) {
    const name = input.value.trim();
    if (!name) return;
    this.clearError();
    try {
      await this.deps.addFamily(name);
    } catch (err) {
      this.showError(err);
      return;
    }
    input.value = "";
    await this.load();
  }
  async rename(oldName, input) {
    const newName = input.value.trim();
    if (!newName || newName === oldName) return;
    this.clearError();
    try {
      await this.deps.renameFamily(oldName, newName);
    } catch (err) {
      this.showError(err);
      return;
    }
    await this.load();
  }
  async remove(name) {
    this.clearError();
    try {
      await this.deps.deleteFamily(name, false);
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 409)) {
        this.showError(err);
        return;
      }
      const ask = `Delete family "${name}"? It is in use; its models return to self.`;
      if (!await this.deps.confirm(ask, "Delete")) return;
      try {
        await this.deps.deleteFamily(name, true);
      } catch (failed) {
        this.showError(failed);
        return;
      }
    }
    await this.load();
  }
  showError(err) {
    this.err.textContent = err instanceof Error ? err.message : String(err);
    this.err.removeAttribute("hidden");
  }
  clearError() {
    this.err.textContent = "";
    this.err.setAttribute("hidden", "");
  }
};
function openFamiliesList(deps = defaultFamiliesDeps()) {
  const view = new FamiliesList(deps);
  const modal = openModal2(view.el, { title: "Families" });
  void view.load();
  return modal;
}

// web/agentflow/js/settings.ts
import { showToast as showToast5 } from "/shared/dist/shared.mjs";

// web/agentflow/js/dirpicker.ts
import { openModal as openModal3 } from "/shared/dist/shared.mjs";
var DirPicker = class {
  constructor(fsDirs, start, onChoose, onCancel) {
    this.fsDirs = fsDirs;
    this.start = start;
    this.onChoose = onChoose;
    this.onCancel = onCancel;
    this.cur = null;
    this.error = "";
    this.list = h("div", { class: "wizard-list", attrs: { "data-role": "dir-list" } });
    this.where = h("code", { attrs: { "data-role": "dir-path" } });
    this.err = h("div", { class: "field-error", attrs: { role: "alert", hidden: true } });
    this.up = button("Parent folder", () => void this.go(this.cur?.parent ?? ""), { field: "dir-up", icon: "up" });
    /** Bumped per request so a slow answer cannot overwrite a newer one. */
    this.seq = 0;
    this.el = h(
      "div",
      { class: "dir-picker", attrs: { "data-role": "dir-picker" } },
      h("div", { class: "row-actions" }, this.up, this.where),
      this.err,
      this.list,
      h(
        "div",
        { class: "settings-actions" },
        button("Cancel", () => this.onCancel(), { field: "dir-cancel", icon: "cancel" }),
        button("Choose this folder", () => {
          if (this.cur) this.onChoose(this.cur.path);
        }, { primary: true, field: "dir-choose", icon: "folder" })
      )
    );
  }
  /** mount shows the start directory, or the first browse root when it cannot be listed. */
  async mount() {
    if (!await this.go(this.start) && this.start) await this.go("");
  }
  /** go lists path; false (with the error shown) when the server refuses it. */
  async go(path2) {
    const mine = ++this.seq;
    try {
      const res = await this.fsDirs(path2);
      if (mine !== this.seq) return true;
      this.cur = res;
      this.error = "";
    } catch (err) {
      if (mine !== this.seq) return false;
      this.error = err instanceof Error ? err.message : String(err);
      this.draw();
      return false;
    }
    this.draw();
    return true;
  }
  draw() {
    const cur = this.cur;
    this.where.textContent = cur?.path ?? "";
    this.err.textContent = this.error;
    if (this.error) this.err.removeAttribute("hidden");
    else this.err.setAttribute("hidden", "");
    if (cur?.parent) this.up.removeAttribute("disabled");
    else this.up.setAttribute("disabled", "");
    replace(this.list, ...cur && cur.dirs.length > 0 ? cur.dirs.map((d) => h("button", {
      class: "ui-modal-btn dir-row",
      attrs: { type: "button", "data-dir": d.path, title: d.git ? `${d.path} (git repository)` : d.path },
      on: { click: () => void this.go(d.path) }
    }, d.name, d.git ? badge("git", "ok") : null)) : [h("p", { class: "field-hint", text: cur ? "No subfolders" : "" })]);
  }
};
function pickDirectory(start = "", fsDirs = api.fsDirs) {
  return new Promise((resolve) => {
    let picked2 = null;
    const body = h("div", {});
    const modal = openModal3(body, { title: "Choose a folder", onClose: () => resolve(picked2) });
    const picker = new DirPicker(fsDirs, start, (p) => {
      picked2 = p;
      modal.close();
    }, () => modal.close());
    body.appendChild(picker.el);
    void picker.mount();
  });
}

// web/agentflow/js/settings.ts
var LIMIT_FIELDS = [
  { key: "max_attempts", label: "Max attempts", hint: "Whole number, 2 to 50" },
  { key: "stuck_threshold", label: "Stuck threshold", hint: "Identical failures before a task is stuck; at most max attempts" },
  { key: "max_infra_retries", label: "Max infra retries", hint: "Whole number, 0 to 50" },
  { key: "plan_max_rounds", label: "Plan max rounds", hint: "ralplan rounds before the best plan is presented, 1 to 50" },
  { key: "acceptance_rounds", label: "Acceptance rounds", hint: "How many times a finished effort is checked against its FRD, with gaps turned into follow-up tasks; 0 turns the check off, 2 by default" },
  { key: "review_panel", label: "Review panel", hint: "How many different reviewer models must each pass a task before it merges; 1 to 3, 1 by default" },
  { key: "stall_minutes", label: "Stall minutes", hint: "Minutes a stage may say nothing, or a running effort sit idle, before it counts as stalled; 0 to 100, 0 disables, 10 by default" },
  { key: "worker_timeout", label: "Worker timeout", hint: "A duration such as 30m or 1h" },
  { key: "review_timeout", label: "Review timeout", hint: "A duration such as 15m" },
  { key: "plan_timeout", label: "Plan timeout", hint: "A duration such as 20m" },
  { key: "verify_timeout", label: "Verify timeout", hint: "A duration such as 20m" },
  { key: "merger_timeout", label: "Merger timeout", hint: "A duration such as 30m, for one merge-conflict resolution" },
  { key: "resolver_mode", label: "Resolver mode", hint: "What the resolver may do with a stuck task: off, advise (its decision waits for you to apply it; the default) or auto (applied at once)" }
];
var BACKLOG_FIELDS = [
  { key: "min_running_efforts", label: "Minimum running efforts", hint: "Auto-start ready efforts until this many run across all projects; 0 turns auto-start off" },
  { key: "review_repair_limit", label: "Review repair limit", hint: "After this many review repairs on a task whose verify passes, the next repair verdict is kept as a follow-up finding and the task goes on; 0 never waives; 3 by default" },
  { key: "plan_revise_limit", label: "Plan revise limit", hint: "After this many revise rounds on the same FRD, stop and ask a person; 3 by default" },
  { key: "stage_home_keep_days", label: "Stage home keep days", hint: "Days a finished stage home is kept before pruning; 0 deletes it at once" },
  { key: "log_keep_days", label: "Log keep days", hint: "Days clean-log and archive files are kept before pruning; 0 keeps everything" },
  { key: "min_free_space_gb", label: "Minimum free space (GB)", hint: "Below this, agentflow pauses new stages and asks for attention; 20 by default" }
];
var COORDINATOR_FIELDS = [
  { key: "coordinator_check_minutes", label: "Coordinator check minutes", hint: "Minutes between coordinator checks; 0 turns the coordinator off" },
  { key: "coordinator_runs_per_day", label: "Coordinator runs per day", hint: "How many coordinator runs may start in a day; 0 means no cap" },
  { key: "coordinator_timeout", label: "Coordinator timeout", hint: "A duration such as 30m, for one coordinator run" },
  { key: "coordinator_actions_per_run", label: "Coordinator actions per run", hint: "How many of one run's actions are applied; the rest are skipped and logged" },
  { key: "coordinator_runbook", label: "Coordinator runbook", hint: "File the runbook section of the prompt is read from, such as ~/work/coordinator/BEAM-COORD.md" }
];
var EXECUTION_FIELDS = [
  { key: "verify_slots", label: "Verify slots", hint: "Verify and merge stages that run at once, 1 to 64" },
  { key: "context_floor_tokens", label: "Context floor", hint: "Tokens of context assumed for a model whose served window is not known, 2048 or more" },
  { key: "backend_cooldown", label: "Backend cooldown", hint: "How long an unreachable backend is skipped, such as 2m" }
];
var defaultSettingsDeps = () => ({
  settings: api.settings,
  putSettings: api.putSettings,
  opencodeVersion: api.opencodeVersion,
  restartStatus: api.restartStatus,
  restartService: api.restartService,
  cancelRestart: api.cancelRestart,
  serviceHold: api.serviceHold,
  holdService: api.holdService,
  liftHold: api.liftHold,
  pruneStageHomes: api.pruneStageHomes,
  peers: (o2) => api.peers(o2),
  invitePeer: api.invitePeer,
  acceptPeer: api.acceptPeer,
  revokePeer: api.revokePeer,
  moveWork: api.moveWork,
  pickDir: (start) => pickDirectory(start),
  notify: (m) => void showToast5(m, "success")
});
var str = (v2) => v2 === void 0 || Array.isArray(v2) ? "" : String(v2);
var SettingsView = class {
  constructor(host, deps) {
    this.host = host;
    this.deps = deps;
    this.values = {};
    this.inputs = /* @__PURE__ */ new Map();
    /** The BotChat dispatch switch; off is mirror mode. It is saved as botchat_mode. */
    this.dispatch = null;
    this.errors = new FormErrors();
    this.oc = null;
    this.ocHost = h("div");
    this.roots = [];
    this.svc = null;
    this.hold = null;
    this.svcHost = h("div", { attrs: { "data-role": "service" } });
    this.svcTimer = null;
    this.rootsHost = h("div", { class: "wizard-list", attrs: { "data-role": "browse-roots" } });
    this.peersHost = h("div", { class: "wizard-list", attrs: { "data-role": "peers" } });
    this.dirty = false;
    this.auto = null;
    this.off = null;
  }
  /** mount loads the settings and returns the dispose. */
  mount() {
    this.off = subscribe((ev) => {
      if (ev.type === "settings.update" && !this.dirty) void this.load();
    });
    void this.load();
    return () => {
      this.off?.();
      this.off = null;
      if (this.svcTimer) clearInterval(this.svcTimer);
      this.svcTimer = null;
      void this.auto?.flush();
    };
  }
  async load() {
    try {
      const [settings, oc, svc, hold] = await Promise.all([
        this.deps.settings(),
        this.deps.opencodeVersion(false),
        this.deps.restartStatus({ quiet: true }).catch(() => null),
        this.deps.serviceHold({ quiet: true }).catch(() => null)
      ]);
      if (this.dirty) return;
      const same = this.auto !== null && JSON.stringify(settings) === JSON.stringify(this.values);
      this.values = settings;
      this.oc = oc;
      this.svc = svc;
      this.hold = hold;
      if (same) return;
      this.roots = Array.isArray(settings.browse_roots) ? [...settings.browse_roots] : [];
    } catch {
      if (Object.keys(this.values).length === 0) return;
    }
    this.dirty = false;
    this.render();
  }
  row(f) {
    const input = textInput(f.key, str(this.values[f.key]));
    input.addEventListener("input", () => {
      this.dirty = true;
    });
    this.inputs.set(f.key, input);
    return this.errors.add(f.key, fieldRow(f.label, input, f.hint)).el;
  }
  renderOpenCode() {
    const oc = this.oc;
    replace(
      this.ocHost,
      h(
        "div",
        { class: "row-actions" },
        oc ? badge(oc.status === "ok" ? "available" : "unavailable", oc.status === "ok" ? "ok" : "warn") : null,
        h("span", {
          class: "field-hint",
          attrs: { "data-role": "oc-version" },
          text: oc ? oc.version ? `version ${oc.version}` : oc.error ?? "" : "not probed yet"
        }),
        button("Refresh", () => void this.refreshVersion(), { field: "oc-refresh", icon: "refresh" })
      )
    );
  }
  /**
   * The Service section: hold the whole service so it starts nothing new
   * (AF-10), and restart it once running work has ended (H25).
   */
  renderService() {
    const svc = this.svc;
    const hold = this.hold;
    const cancel = checkbox("cancel_running", false);
    const stages = (n) => `${n} running stage${n === 1 ? "" : "s"}`;
    const run = async (call, said) => {
      try {
        this.svc = await call();
      } catch {
        return;
      }
      this.deps.notify(said);
      this.renderService();
    };
    const runHold = async (call, said) => {
      try {
        this.hold = await call();
      } catch {
        return;
      }
      this.deps.notify(said);
      this.renderService();
    };
    if (this.svcTimer) clearInterval(this.svcTimer);
    this.svcTimer = null;
    if (svc?.state === "draining") {
      this.svcTimer = setInterval(() => {
        void this.deps.restartStatus({ quiet: true }).then((v2) => {
          this.svc = v2;
          this.renderService();
        }, () => void 0);
      }, 5e3);
    }
    if (hold?.active) {
      replace(
        this.svcHost,
        h(
          "div",
          { class: "warn-box", attrs: { "data-role": "service-hold" } },
          h("p", { text: `Service held: ${hold.reason ?? ""}` }),
          h("p", { class: "field-hint", text: hold.restart ? `A restart waits for the ${stages(hold.open_stages)} to end, and nothing new starts until it does.` : `${stages(hold.open_stages)} still finishing; no project starts anything new.` }),
          h(
            "div",
            { class: "row-actions" },
            button(hold.restart ? "Lift hold and cancel restart" : "Lift hold", () => void runHold(() => this.deps.liftHold(), "Hold lifted"), { field: "lift-hold", icon: "cancel", word: true })
          )
        )
      );
      return;
    }
    const reason = textInput("hold_reason", "", { placeholder: "why the service should start nothing" });
    const restartBox = svc?.state === "draining" ? h(
      "div",
      { class: "warn-box" },
      h("p", { text: `Restarting when the ${stages(svc.open_stages)} end. ${svc.plan?.cancel_running ? "Running stages were cancelled." : "Nothing new starts meanwhile."}` }),
      button("Cancel restart", () => void run(() => this.deps.cancelRestart(), "Restart cancelled"), { field: "cancel-restart", icon: "cancel", word: true })
    ) : h(
      "div",
      {},
      h("span", { class: "inline-check" }, cancel, "Cancel running stages instead of waiting for them"),
      h(
        "div",
        { class: "row-actions" },
        button("Restart service", () => void run(() => this.deps.restartService(cancel.checked), "Restart requested"), { field: "restart-service", icon: "refresh", word: true }),
        h("span", { class: "field-hint", text: svc ? `running since ${new Date(svc.started).toLocaleString()}` : "" })
      )
    );
    replace(
      this.svcHost,
      restartBox,
      h("p", { class: "field-hint", text: "A hold pauses every running project and lets nothing new start, for a change you make by hand." }),
      h(
        "div",
        { class: "inline-row" },
        reason,
        button("Hold service", () => void runHold(() => this.deps.holdService(reason.value.trim()), "Service held"), { field: "hold-service", icon: "pause", word: true })
      )
    );
  }
  renderRoots() {
    const edit = (next) => {
      this.roots = next;
      this.dirty = true;
      this.renderRoots();
      this.auto?.touch();
    };
    replace(
      this.rootsHost,
      ...this.roots.map((r, i) => h(
        "div",
        { class: "inline-row", attrs: { "data-root": i } },
        h("code", { text: r }),
        button("Remove", () => edit(this.roots.filter((_2, j2) => j2 !== i)), { field: "remove-root", icon: "remove" })
      )),
      button("Add folder", () => void this.addRoot(edit), { field: "add-root", icon: "add" })
    );
  }
  /** renderPeers lists paired nodes and offers invite/accept/revoke (AF-24). */
  moveForm(peer) {
    const project = textInput("transfer_project", "", { placeholder: "Project slug" });
    const direction = selectInput("transfer_direction", [["send", `Move to ${peer}`], ["pull", `Move from ${peer} to this node`]], "send");
    const effort = textInput("transfer_effort", "", { placeholder: "Effort ID (blank for project)" });
    const status = h("span", { attrs: { role: "status" } });
    const recovery = h("div");
    let approved = "", id = "", busy = false;
    const action = button("Check move", () => {
      void submit();
    }, { field: "peer-transfer" });
    const submit = async (keep) => {
      const move = this.deps.moveWork;
      if (busy || !move) return;
      const slug = project.value.trim(), num = effort.value.trim();
      if (!slug || num && (!/^\d+$/.test(num) || !Number.isSafeInteger(Number(num)) || Number(num) < 1)) {
        status.textContent = "Enter a project and an optional positive effort ID.";
        return;
      }
      const pull = direction.value === "pull";
      const target = pull ? "this node" : peer;
      const scope = JSON.stringify([slug, num, pull]);
      const preview = approved !== scope;
      if (preview) {
        id = Array.from(crypto.getRandomValues(new Uint8Array(16)), (v2) => v2.toString(16).padStart(2, "0")).join("");
      }
      busy = true;
      action.setAttribute("disabled", "");
      try {
        const result = await move(peer, {
          project: slug,
          effort: keep ?? (num ? Number(num) : void 0),
          request_id: id,
          preview,
          pull,
          keep_local: keep ? true : void 0
        });
        if (Array.isArray(result)) {
          status.textContent = result.map((r) => `Effort ${r.effort}: ${r.blocker || r.status}`).join(" \xB7 ") || "Future placement recorded.";
          action.textContent = "Refresh move";
          replace(recovery, ...result.filter((r) => r.status === "draining" && r.effort).map((r) => button(`Keep effort ${r.effort} at its source`, () => {
            void submit(r.effort);
          })));
        } else if (result.compatible) {
          approved = scope;
          action.textContent = "Confirm move";
          status.textContent = num ? `Move effort ${num} to ${target}.` : `Move open and future efforts to ${target}.`;
        }
      } catch (error) {
        status.textContent = error instanceof Error ? error.message : "Move unavailable";
      } finally {
        busy = false;
        action.removeAttribute("disabled");
      }
    };
    for (const input of [project, effort, direction]) input.addEventListener("input", () => {
      approved = "";
      action.textContent = "Check move";
      status.textContent = "";
      replace(recovery);
    });
    return h("div", { class: "inline-row" }, direction, project, effort, action, status, recovery);
  }
  async renderPeers() {
    const d = this.deps;
    if (!d.peers) return;
    let view;
    try {
      view = await d.peers({ quiet: true });
    } catch {
      return;
    }
    const reload = () => {
      void this.renderPeers();
    };
    const rows = view.peers.map((p) => h(
      "div",
      { class: "inline-row", attrs: { "data-peer": p.name } },
      h("code", { text: `${p.name} -> ${p.base_url}` }),
      badge(p.enabled ? "enabled" : "off", p.enabled ? "ok" : "warn"),
      h("span", { class: "field-hint", text: p.last_error || (p.last_ok ? `last ok ${new Date(p.last_ok * 1e3).toLocaleString()}` : "never reached") }),
      this.moveForm(p.name),
      button("Revoke", () => {
        void (async () => {
          try {
            await d.revokePeer?.(p.name);
          } catch {
            return;
          }
          reload();
        })();
      }, { field: "peer-revoke", icon: "remove" })
    ));
    const inviteName = textInput("peer_invite_name", "", { placeholder: "builder" });
    const inviteOut = h("div", { class: "field-hint", attrs: { "data-role": "peer-invite-code" } });
    const aURL = textInput("peer_a_url", "", { placeholder: "http://a:8788" });
    const code = textInput("peer_code", "", { placeholder: "pairing code" });
    const name = textInput("peer_name", "", { placeholder: "name for that node" });
    const bURL = textInput("peer_b_url", "", { placeholder: "http://b:8788" });
    replace(
      this.peersHost,
      ...rows,
      h(
        "div",
        { class: "inline-row" },
        inviteName,
        button("Create pairing code", () => {
          void (async () => {
            try {
              const r = await d.invitePeer?.(inviteName.value.trim());
              if (r) replace(inviteOut, h("p", { text: `Code: ${r.code}` }), h("p", { text: `On the other node use a_url ${r.a_url}` }));
            } catch {
              return;
            }
          })();
        }, { field: "peer-invite", icon: "add" })
      ),
      inviteOut,
      h(
        "div",
        { class: "inline-row" },
        aURL,
        code,
        name,
        bURL,
        button("Accept invitation", () => {
          void (async () => {
            try {
              await d.acceptPeer?.({ a_url: aURL.value.trim(), code: code.value.trim(), name: name.value.trim(), b_url: bURL.value.trim() });
            } catch {
              return;
            }
            reload();
          })();
        }, { field: "peer-accept", icon: "add" })
      )
    );
  }
  async addRoot(edit) {
    const chosen = await this.deps.pickDir(this.roots[this.roots.length - 1] ?? "");
    if (chosen !== null && !this.roots.includes(chosen)) edit([...this.roots, chosen]);
  }
  /** refreshVersion asks the server to probe opencode again (OC1). */
  async refreshVersion() {
    try {
      this.oc = await this.deps.opencodeVersion(true);
    } catch {
      return;
    }
    this.renderOpenCode();
  }
  /** saveNow saves a pending change now (what the pause would do). */
  saveNow() {
    return this.auto?.flush() ?? Promise.resolve();
  }
  async pruneStageHomes() {
    try {
      const r = await this.deps.pruneStageHomes();
      this.deps.notify(`Pruned ${r.pruned} stage homes`);
    } catch (err) {
      this.deps.notify(err instanceof Error ? err.message : String(err));
    }
  }
  body() {
    const body = {};
    for (const [key, input] of this.inputs) body[key] = input.value.trim();
    if (this.dispatch) body.botchat_mode = this.dispatch.checked ? "dispatch" : "mirror";
    if ("browse_roots" in this.values || this.roots.length > 0) body.browse_roots = this.roots;
    return body;
  }
  /** save sends every field; the server validates and names a bad field. It does not redraw: the form is being edited. */
  async save() {
    this.errors.clear();
    try {
      this.values = await this.deps.putSettings(this.body(), { quiet: true });
    } catch (err) {
      this.errors.show(err);
      return false;
    }
    this.dirty = false;
    return true;
  }
  render() {
    this.inputs.clear();
    this.errors = new FormErrors();
    const limits = h("div", { class: "profile-fields" }, ...LIMIT_FIELDS.map((f) => this.row(f)));
    const exec = h("div", { class: "profile-fields" }, ...EXECUTION_FIELDS.map((f) => this.row(f)));
    const backlog = h("div", { class: "profile-fields" }, ...BACKLOG_FIELDS.map((f) => this.row(f)));
    const coord = h("div", { class: "profile-fields" }, ...COORDINATOR_FIELDS.map((f) => this.row(f)));
    const path2 = this.row({ key: "opencode_path", label: "opencode path", hint: "Program to run" });
    const bcUrl = this.row({ key: "botchat_url", label: "BotChat address", hint: "e.g. https://botchat.example.net; empty turns the relay off" });
    const dispatch2 = checkbox("botchat_dispatch", str(this.values.botchat_mode) === "dispatch");
    this.dispatch = dispatch2;
    dispatch2.addEventListener("change", () => {
      this.dirty = true;
      this.auto?.touch();
    });
    const bcMode = fieldRow("Send work through BotChat", dispatch2, "Off (the usual): agentflow runs each stage itself and posts to BotChat what happens. On: each stage is also handed to an agent through BotChat, with a direct run if BotChat does not answer; this adds model tokens and about 2 s per stage.");
    const bcKey = this.row({ key: "botchat_key_file", label: "BotChat key file", hint: "File holding the API key, e.g. ~/.botchat_apikey; read on every post" });
    this.renderOpenCode();
    this.renderService();
    this.renderRoots();
    const lintMode = selectInput("lint_mode", [["off", "Off"], ["warn", "Warn (default)"], ["enforce", "Enforce"]], str(this.values.lint_mode) || "warn");
    lintMode.addEventListener("input", () => {
      this.dirty = true;
    });
    const inputs = this.inputs;
    inputs.set("lint_mode", lintMode);
    const errors = this.errors;
    const lint = errors.add("lint_mode", fieldRow("Lint mode", lintMode, "Lint mode: off runs no lint check; warn reports findings as warnings (default); enforce fails on findings.")).el;
    const auto = this.auto;
    if (auto) auto.stop();
    this.auto = autosave({ snapshot: () => JSON.stringify(this.body()), save: () => this.save() });
    const root = h(
      "div",
      { class: "settings-host settings-host-drawer" },
      section("Limits", limits),
      section("Execution", exec),
      section("Lint", lint),
      section("Backlog", backlog),
      section("Coordinator", coord),
      section("opencode", path2, this.ocHost),
      section("BotChat", bcUrl, bcKey, bcMode.el),
      section("Service", this.svcHost),
      section("Peers", this.peersHost),
      section("Browse limit", this.rootsHost),
      section("Stage homes", h("div", { class: "row-actions" }, button("Prune stage homes now", () => void this.pruneStageHomes(), { field: "prune-stage-homes", icon: "remove", word: true }))),
      this.errors.general,
      h("div", { class: "settings-actions" }, this.auto.status)
    );
    replace(this.host, root);
    void this.renderPeers();
    this.auto.watch(root);
  }
};

// web/agentflow/js/effort-settings.ts
var DELIBERATE_PATTERNS = [
  ["auth", /\b(oauth|auth(n|z|entication|enticate\w*|orization|orize\w*|orisation)?)\b/i],
  ["login", /\blog-?in\b/i],
  ["password", /\bpasswords?\b/i],
  ["credentials", /\bcredentials?\b/i],
  ["migration", /\bmigrat\w+/i],
  ["PII", /\bpii\b|\bpersonal(ly)?[ -](identifiable )?(data|information)\b/i],
  ["GDPR", /\bgdpr\b/i],
  ["encryption", /\bencrypt\w*/i],
  ["payment", /\bpayments?\b/i]
];
function deliberateTriggers(text) {
  return DELIBERATE_PATTERNS.filter(([, re2]) => re2.test(text)).map(([name]) => name);
}
function formatTokens(n) {
  if (n >= 1e6) return `${Number((n / 1e6).toFixed(1))}M`;
  if (n >= 1e3) return `${Number((n / 1e3).toFixed(1))}k`;
  return String(n);
}
function formatSeconds(s15) {
  if (s15 >= 3600) return `${Number((s15 / 3600).toFixed(1))}h`;
  if (s15 >= 60) return `${Math.round(s15 / 60)}m`;
  return `${s15}s`;
}
function budgetText(b2) {
  const parts = [];
  if (b2.token_limit > 0) parts.push(`tokens ${formatTokens(b2.tokens)}/${formatTokens(b2.token_limit)}`);
  if (b2.seconds_limit > 0) parts.push(`time ${formatSeconds(b2.seconds)}/${formatSeconds(b2.seconds_limit)}`);
  return parts.join(" \xB7 ");
}
function budgetBar(b2) {
  const pct2 = Math.min(100, Math.round(b2.fraction * 100));
  const cls = b2.state === "exhausted" ? " progress-over" : b2.state === "no_new_tasks" ? " progress-warn" : "";
  const note = b2.state === "exhausted" ? "budget used up: the run is stopped" : b2.state === "no_new_tasks" ? "over 90%: no new task starts, running ones finish" : "";
  return h(
    "div",
    { class: "console-header", attrs: { "data-role": "budget" } },
    h("span", { class: "pane-title", text: "Budget" }),
    h("div", { class: "progress-bar-wrap" }, h("div", { class: "progress-bar" + cls, attrs: { style: `width: ${pct2}%` } })),
    h("span", { class: "progress-pct", text: `${pct2}% \u2014 ${budgetText(b2)}` }),
    note ? badge(note, b2.state === "exhausted" ? "warn" : "muted") : null
  );
}
function effortSettings(ef, frdText, deps, onSaved) {
  const errors = new FormErrors();
  const deliberate = checkbox("effort_deliberate", ef.deliberate);
  const tokens = textInput("budget_tokens", ef.budget_tokens ? String(ef.budget_tokens) : "", { type: "number", placeholder: "unlimited" });
  const minutes = textInput("budget_minutes", ef.budget_seconds ? String(Number((ef.budget_seconds / 60).toFixed(2))) : "", { type: "number", placeholder: "unlimited" });
  const triggers = ef.deliberate ? [] : deliberateTriggers(frdText);
  const suggestion = triggers.length === 0 ? null : h(
    "div",
    { class: "warn-box", attrs: { "data-role": "deliberate-suggestion" } },
    h("p", { text: `This FRD mentions ${triggers.join(", ")}. Deliberate planning adds a pre-mortem and a fuller test plan, which suits this kind of work.` }),
    button("Turn on deliberate planning", () => {
      deliberate.checked = true;
      void save().then((ok) => {
        if (ok) onSaved();
      });
    }, { field: "accept-suggestion", icon: "approve", word: true })
  );
  const body = () => ({
    deliberate: deliberate.checked,
    budget_tokens: Math.max(0, Math.round(Number(tokens.value) || 0)),
    budget_seconds: Math.max(0, Math.round((Number(minutes.value) || 0) * 60))
  });
  const save = async () => {
    errors.clear();
    try {
      await deps.patchEffort(ef.project, ef.id, body(), { quiet: true });
    } catch (err) {
      errors.show(err);
      return false;
    }
    return true;
  };
  const auto = autosave({ snapshot: () => JSON.stringify(body()), save });
  const el2 = section(
    `Settings for #${ef.id}`,
    suggestion,
    errors.add("deliberate", fieldRow(
      "Deliberate planning",
      deliberate,
      "The planner adds a pre-mortem (three failure scenarios) and an expanded test plan, and the critic checks for them"
    )).el,
    h(
      "div",
      { class: "profile-fields" },
      errors.add("budget_tokens", fieldRow("Token budget", tokens, "Runner tokens for the whole effort; blank is unlimited (the default). Only an effort with a budget is auto-raised or stopped")).el,
      errors.add("budget_seconds", fieldRow(
        "Time budget (minutes)",
        minutes,
        "Total stage run time, so stages running in parallel add up; blank is unlimited. From 90% no new task starts; at 100% the run stops"
      )).el
    ),
    errors.general,
    h("div", { class: "settings-actions" }, auto.status)
  );
  auto.watch(el2);
  return el2;
}

// web/agentflow/js/backends.ts
function isPrivateHost(host) {
  const m = /^(?:[a-z][a-z0-9+.-]*:\/\/)?(?:[^@/]*@)?(\[[^\]]*\]|[^:/?#]*)/i.exec(host.trim());
  const name = (m?.[1] ?? "").toLowerCase();
  if (name === "localhost" || name === "[::1]") return true;
  const ip = /^(\d{1,3})\.(\d{1,3})\.\d{1,3}\.\d{1,3}$/.exec(name);
  if (!ip) return false;
  const [a, b2] = [Number(ip[1]), Number(ip[2])];
  return a === 10 || a === 127 || a === 192 && b2 === 168 || a === 172 && b2 >= 16 && b2 <= 31;
}
var TIERS2 = [["0", "not rated"], ["1", "1 strong"], ["2", "2 capable"], ["3", "3 light"]];
var API_TYPES = [
  ["ollama", "ollama"],
  ["openai_compatible", "openai compatible"],
  ["anthropic", "anthropic"],
  ["opencode", "opencode built-in"],
  ["kilo", "Kilo CLI (free Kilo models)"],
  ["grok", "Grok CLI (your Grok plan)"],
  ["codex", "Codex CLI (your ChatGPT plan)"],
  ["claude", "Claude Code CLI (your Claude login)"],
  ["muse", "Muse Code CLI (your Muse login)"],
  ["agy", "Antigravity CLI (your Google login)"]
];
var cliTypes = /* @__PURE__ */ new Set(["opencode", "kilo", "grok", "codex", "claude", "muse", "agy"]);
var opencodeLike = /* @__PURE__ */ new Set(["opencode", "kilo"]);
var checkPollMs = 3e3;
var defaultBackendsDeps = () => ({
  backends: api.backends,
  backendUsage: api.backendUsage,
  createBackend: api.createBackend,
  probeBackend: api.probeBackend,
  patchBackend: api.patchBackend,
  retireBackend: api.retireBackend,
  enableBackend: api.enableBackend,
  deleteBackend: api.deleteBackend,
  rests: api.rests,
  wakeModel: api.wakeModel,
  holds: api.holds,
  setHold: api.setHold,
  checkModels: api.checkModels,
  checkStatus: api.checkStatus,
  checkReviewers: api.checkReviewers,
  evalStatus: api.evalStatus,
  extendWindows: api.extendWindows,
  candidates: api.candidates,
  putCandidates: api.putCandidates,
  appendCandidates: api.appendCandidates,
  projects: api.projects,
  limits: api.limits,
  putLimits: api.putLimits,
  settings: api.settings,
  listFamilies: api.listFamilies,
  addFamily: api.addFamily,
  renameFamily: api.renameFamily,
  deleteFamily: api.deleteFamily,
  peers: api.peers,
  syncBackends: api.syncBackends,
  notify: (m) => void showToast6(m, "success"),
  confirm: (m, label = "Confirm") => confirmDialog6(m, { confirmLabel: label })
});
function usedBy(cands, name) {
  const out = /* @__PURE__ */ new Set();
  for (const c of cands) {
    if (c.backend !== name) continue;
    out.add(c.scope === "project" ? `project ${c.project ?? "?"} ${c.role}` : `global ${c.role}`);
  }
  return [...out];
}
function lastForRoles(cands, name) {
  return ROLES.filter((role) => {
    const mine = cands.filter((c) => c.scope === "global" && c.role === role);
    return mine.length > 0 && mine.every((c) => c.backend === name);
  });
}
var BackendsView = class {
  constructor(host, deps, installDeps = defaultInstallDeps()) {
    this.host = host;
    this.deps = deps;
    this.installDeps = installDeps;
    this.backends = [];
    this.peers = [];
    this.candidates = [];
    this.projects = [];
    this.families = [];
    this.globals = {};
    this.warnings = [];
    this.loaded = false;
    this.disposed = false;
    this.adding = false;
    this.editing = /* @__PURE__ */ new Set();
    this.retiring = /* @__PURE__ */ new Set();
    /** The last model check of each backend (H27), refreshed while one runs. */
    this.checks = /* @__PURE__ */ new Map();
    /** The models that are resting after a rate limit or a stall, keyed backend + NUL + model. */
    this.rests = /* @__PURE__ */ new Map();
    /** The models held: while one rests its work waits for it, keyed backend + NUL + model. */
    this.holds = /* @__PURE__ */ new Set();
    /** The last seeded-defect reviewer check of each backend (H32), refreshed while one runs. */
    this.evals = /* @__PURE__ */ new Map();
    /** Metered token usage by backend (AF-20), refreshed with the list. */
    this.usage = /* @__PURE__ */ new Map();
    /** role -> rows being edited; present only while the role has unsaved edits. */
    this.drafts = /* @__PURE__ */ new Map();
    this.limitsSlug = "";
    this.limitsHost = h("div");
    this.off = null;
    this.configPanel = null;
    /** One install panel per Ollama backend; each keeps its own list and event subscription. */
    this.panels = /* @__PURE__ */ new Map();
    this.pending = /* @__PURE__ */ new Set();
    this.refreshing = null;
    // ─── Per-project limits ──────────────────────────────────────────────────
    this.limitsAuto = null;
    this.warningsHost = h("div");
    this.backendHeader = h("div", { class: "section-header" });
    this.addHost = h("div");
    this.cardsHost = h("div", { class: "profile-list profile-grid" });
    this.usageHost = h("div");
    this.bulkHost = h("div");
    this.rolesHost = h("div", { class: "profile-list" });
    this.projectPicker = selectInput("project", [], "");
    this.roleUpdates = /* @__PURE__ */ new Map();
    this.deferredCards = /* @__PURE__ */ new WeakSet();
    this.cards = /* @__PURE__ */ new Map();
    this.signatures = /* @__PURE__ */ new Map();
    this.limitValues = {};
    this.limitRead = 0;
    this.limitInputs = /* @__PURE__ */ new Map();
    this.shellReady = false;
  }
  panelFor(name) {
    let p = this.panels.get(name);
    if (!p) {
      p = new InstallPanel(name, this.installDeps);
      this.panels.set(name, p);
      p.mount();
    }
    return p;
  }
  mount() {
    this.disposed = false;
    this.off = subscribe((ev) => {
      switch (ev.type) {
        case "backend.update":
          void this.refresh("backends", "runtime", "holds", "checks:" + (ev.backend || "*"));
          break;
        case "candidates.update":
          void this.refreshCandidates();
          break;
        case "state.changed":
        case "strikes.update":
          if (!this.runtimeTimer) this.runtimeTimer = setTimeout(() => {
            this.runtimeTimer = void 0;
            void this.refresh("backends", "runtime");
          }, checkPollMs);
          break;
        case "settings.update":
          void this.refresh("settings");
          break;
        case "snapshot":
          void this.load();
          break;
        case "project.update":
        case "project.delete":
          void this.refresh("projects");
          break;
      }
    });
    void this.load();
    return () => {
      this.off?.();
      this.off = null;
      this.disposed = true;
      clearTimeout(this.runtimeTimer);
      this.runtimeTimer = void 0;
      this.pending.clear();
      this.panels.forEach((p) => p.unmount());
      this.panels.clear();
    };
  }
  async load() {
    await this.refresh("backends", "runtime", "holds", "checks:*", "candidates", "projects", "settings", "families", "peers");
  }
  refreshCandidates() {
    return this.refresh("candidates");
  }
  refresh(...resources) {
    resources.forEach((r) => this.pending.add(r));
    if (!this.refreshing) this.refreshing = Promise.resolve().then(async () => {
      try {
        while (this.pending.size) {
          const wanted2 = this.pending;
          this.pending = /* @__PURE__ */ new Set();
          await this.fetchResources(wanted2);
          if (!this.disposed) this.render();
        }
      } finally {
        this.refreshing = null;
      }
    });
    return this.refreshing;
  }
  async fetchResources(wanted2) {
    if (wanted2.has("backends")) {
      try {
        this.backends = await this.deps.backends();
        this.loaded = true;
      } catch {
      }
    }
    const reads = [];
    if (wanted2.has("candidates")) reads.push(this.deps.candidates().then((v2) => {
      this.candidates = v2;
    }));
    if (wanted2.has("settings")) reads.push(this.deps.settings().then((v2) => {
      this.globals = v2;
    }));
    if (wanted2.has("projects")) reads.push(this.deps.projects().then((v2) => {
      this.projects = v2;
    }));
    if (wanted2.has("families")) reads.push(this.deps.listFamilies().then((v2) => {
      this.families = v2;
    }));
    if (wanted2.has("peers")) {
      if (this.deps.peers) reads.push(this.deps.peers({ quiet: true }).then((v2) => {
        this.peers = v2.peers ?? [];
      }).catch(() => {
        this.peers = [];
      }));
      else this.peers = [];
    }
    if (wanted2.has("holds")) reads.push(this.deps.holds().then((v2) => {
      this.holds = new Set(v2.map((r) => r.backend + "\0" + r.model));
    }));
    if (wanted2.has("runtime")) {
      reads.push(this.deps.rests().then((v2) => {
        this.rests = new Map(v2.map((r) => [r.backend + "\0" + r.model, r]));
      }));
      const metered = this.backends.filter((b2) => b2.metered);
      for (const name of this.usage.keys()) if (!metered.some((b2) => b2.name === name)) this.usage.delete(name);
      for (const b2 of metered) reads.push(this.deps.backendUsage(b2.name).then((v2) => this.usage.set(b2.name, v2)));
    }
    for (const b2 of this.backends) {
      if (!wanted2.has("checks:*") && !wanted2.has("checks:" + b2.name)) continue;
      reads.push(this.deps.checkStatus(b2.name).then((v2) => this.checks.set(b2.name, v2)));
      reads.push(this.deps.evalStatus(b2.name).then((v2) => this.evals.set(b2.name, v2)));
    }
    await Promise.allSettled(reads);
  }
  // ─── Backend list ────────────────────────────────────────────────────────
  showResult(res, what) {
    this.warnings = res.warnings ?? [];
    this.deps.notify(what);
  }
  backendForm(initial, done) {
    const errors = new FormErrors();
    let auto = null;
    const bump = () => auto?.touch();
    const name = textInput("name", initial?.name ?? "", { readOnly: !!initial });
    const host = textInput("host", initial?.host ?? "", { placeholder: "http://host:port" });
    const apiType = selectInput("api_type", API_TYPES, initial?.api_type ?? "ollama");
    const cliPath = textInput("cli_path", initial?.cli_path ?? "", { placeholder: "blank: auto-detect" });
    const slots = textInput("slots", String(initial?.slots ?? 1), { type: "number" });
    const budget = textInput("memory_budget_gb", initial?.memory_budget_mb ? String(Math.round(initial.memory_budget_mb / 1024)) : "", { type: "number", placeholder: "not set" });
    const cap = textInput("window_cap_tokens", initial?.window_cap_tokens ? String(initial.window_cap_tokens) : "", { type: "number", placeholder: "no cap" });
    const hosted = checkbox("hosted", initial?.hosted ?? false);
    const paid = checkbox("paid", initial?.paid ?? false);
    const metered = checkbox("metered", initial?.metered ?? false);
    const dailyCap = textInput("daily_token_cap", initial?.daily_token_cap ? String(initial.daily_token_cap) : "", { type: "number", placeholder: "no cap" });
    const monthlyCap = textInput("monthly_token_cap", initial?.monthly_token_cap ? String(initial.monthly_token_cap) : "", { type: "number", placeholder: "no cap" });
    const apiKey = textInput("api_key", "", { type: "password", placeholder: initial?.has_key ? "unchanged" : "API key" });
    apiKey.setAttribute("autocomplete", "new-password");
    let clearKey = false;
    const keyState = h("span", { class: "row-actions", attrs: { "data-role": "key-state" } });
    const drawKey = () => replace(
      keyState,
      initial?.has_key ? clearKey ? badge("key cleared on save", "warn") : badge("key set", "ok") : null,
      initial?.has_key ? button(clearKey ? "Keep key" : "Clear key", () => {
        clearKey = !clearKey;
        drawKey();
        bump();
      }, { field: "clear-key", icon: clearKey ? "cancel" : "remove", word: true }) : null
    );
    drawKey();
    const keyField = errors.add("api_key", fieldRow(
      "API key",
      h("div", { class: "row-actions" }, apiKey, keyState),
      "Sent to the server as its bearer credential, for a hosted service or a local one that asks for a key. Stored write-only; leave blank to keep the stored key"
    ));
    const hostField = errors.add("host", fieldRow("Host", host, "An http or https URL"));
    const cliField = errors.add("cli_path", fieldRow("CLI path", cliPath, "Program an opencode or Kilo backend runs; blank auto-detects (opencode for opencode, kilo for Kilo)"));
    const builtin = () => cliTypes.has(apiType.value);
    const canPickBinary = () => opencodeLike.has(apiType.value);
    const syncKey = () => {
      if (!builtin()) keyField.el.removeAttribute("hidden");
      else keyField.el.setAttribute("hidden", "");
      if (builtin()) hostField.el.setAttribute("hidden", "");
      else hostField.el.removeAttribute("hidden");
      if (canPickBinary()) cliField.el.removeAttribute("hidden");
      else cliField.el.setAttribute("hidden", "");
    };
    hosted.firstChild.addEventListener("change", syncKey);
    apiType.addEventListener("change", syncKey);
    syncKey();
    const models = [];
    let probed = [];
    let contexts = {};
    for (const m of initial?.models ?? []) if (m.context_tokens) contexts[m.model] = m.context_tokens;
    let tools = {};
    const modelControl = (m) => probed.length > 0 ? selectInput("model", probed.map((n) => [n, tools[n] === "no" ? `${n} (no tool support)` : n]), m) : textInput("model", m, { placeholder: "model name (or Probe host)" });
    const modelList = h("div", { class: "wizard-list" });
    const prefill = (_row) => {
    };
    const flag = (row) => {
      row.warn.hidden = tools[row.model.value] !== "no";
    };
    const draw = (row) => {
      row.model.addEventListener("change", () => {
        prefill(row);
        flag(row);
      });
      replace(
        row.el,
        row.model,
        row.warn,
        h("span", { class: "inline-check" }, row.paid, "paid"),
        h("span", { class: "inline-check", attrs: { title: "The context window the host serves this model with, in tokens. Blank keeps what agentflow knows (learned when a run is cut off, otherwise the context floor in Settings)." } }, "window", row.ctx),
        h("span", { class: "inline-check", attrs: { title: "How capable the model is. Light models are kept off planning roles; a reviewer is never weaker than the worker it checks." } }, "tier", row.tier),
        h("span", { class: "inline-check", attrs: { title: "Model family label; empty means unlabeled (derived from the name, or its own family)." } }, "family", row.family),
        h("span", { class: "inline-check" }, "at once", row.max),
        button("Remove", () => {
          models.splice(models.indexOf(row), 1);
          row.el.parentNode?.removeChild(row.el);
          bump();
        }, { field: "remove-model", icon: "remove" })
      );
    };
    const addModel = (m = "", p = false, max = 0, ctx = 0, tier = 0, family = "") => {
      const row = {
        model: modelControl(m),
        paid: checkbox("model_paid", p),
        max: textInput("max_concurrent", max > 0 ? String(max) : "", { type: "number", placeholder: "no limit" }),
        ctx: textInput("window_tokens", ctx > 0 ? String(ctx) : "", { type: "number", placeholder: "?" }),
        tier: selectInput("tier", TIERS2, String(tier)),
        family: selectInput("family", [["", "self"], ...this.families.map((f) => [f.name, f.name])], family),
        auto: "",
        warn: h("span", { class: "badge badge-warn", text: "no tool support: remove it", attrs: { "data-role": "no-tools", hidden: true, title: "The host says this model cannot make tool calls, which every agentflow role needs. It cannot be saved." } }),
        el: h("div", { class: "inline-row", attrs: { "data-role": "model-row" } })
      };
      models.push(row);
      draw(row);
      modelList.appendChild(row.el);
    };
    for (const m of initial?.models ?? []) addModel(m.model, m.paid, m.max_concurrent, m.window_tokens ?? 0, m.tier ?? 0, m.family ?? "");
    if (!initial) addModel();
    const probe = async () => {
      errors.clear();
      try {
        const res = await this.deps.probeBackend(builtin() ? "" : host.value.trim(), apiType.value, apiKey.value, initial?.name ?? "", canPickBinary() ? cliPath.value.trim() : "");
        probed = res.models;
        contexts = res.contexts ?? {};
        tools = res.tools ?? {};
        if (probed.length === 0) throw new Error("the host reported no models");
        for (const row of models) {
          const keep = row.model.value;
          row.model = modelControl(keep);
          draw(row);
          prefill(row);
          flag(row);
        }
        bump();
        this.deps.notify(`${probed.length} model(s) found${builtin() ? "" : ` on ${host.value.trim()}`}`);
      } catch (err) {
        errors.show(err);
      }
    };
    const modelsField = errors.add("models", fieldRow(
      "Models",
      modelList,
      'Probe lists what the host serves. A paid model is only used when listed for a role. "At once" caps how many stages run it together (blank = the slots limit)'
    ));
    modelsField.el.appendChild(button("Probe host for models", () => void probe(), { field: "probe-host", icon: "probe" }));
    modelsField.el.appendChild(button("Add model", () => addModel(), { field: "add-model", icon: "add" }));
    modelsField.el.appendChild(button("Families", () => void this.openFamiliesList(), { field: "families", icon: "edit", word: true }));
    const readBody = () => {
      const body = {
        name: name.value.trim(),
        host: builtin() ? "" : host.value.trim(),
        api_type: apiType.value,
        hosted: hosted.checked,
        paid: paid.checked,
        slots: Number(slots.value),
        memory_budget_mb: Math.max(0, Math.round((Number(budget.value) || 0) * 1024)),
        window_cap_tokens: Math.max(0, Math.round(Number(cap.value) || 0)),
        models: models.map((m) => ({ model: m.model.value.trim(), paid: m.paid.checked, max_concurrent: Number(m.max.value) || 0, context_tokens: contexts[m.model.value.trim()] ?? 0, window_tokens: Math.max(0, Math.round(Number(m.ctx.value) || 0)), tier: Number(m.tier.value) || 0, family: m.family.value })).filter((m) => m.model !== "")
      };
      if (initial || metered.checked || Number(dailyCap.value) > 0 || Number(monthlyCap.value) > 0) {
        body.metered = metered.checked;
        body.daily_token_cap = Math.max(0, Math.round(Number(dailyCap.value) || 0));
        body.monthly_token_cap = Math.max(0, Math.round(Number(monthlyCap.value) || 0));
      }
      if (canPickBinary()) body.cli_path = cliPath.value.trim();
      if (!builtin() && apiKey.value !== "") body.api_key = apiKey.value;
      else if (clearKey) body.api_key = "";
      return body;
    };
    const save = async () => {
      errors.clear();
      const body = readBody();
      try {
        const res = initial ? await this.deps.patchBackend(initial.name, body, { quiet: true }) : await this.deps.createBackend(body, { quiet: true });
        this.showResult(res, initial ? `Saved ${body.name}` : `Added ${body.name}`);
      } catch (err) {
        errors.show(err);
        return false;
      }
      if (!initial) done();
      return true;
    };
    auto = initial ? autosave({ snapshot: () => JSON.stringify(readBody()), save }) : null;
    const card = h(
      "div",
      { class: "profile-card", attrs: { "data-form": initial ? "edit" : "add" } },
      h(
        "div",
        { class: "profile-fields" },
        errors.add("name", fieldRow("Name", name, "Letters, digits and dashes; fixed once added")).el,
        hostField.el,
        errors.add("api_type", fieldRow("API type", apiType)).el,
        cliField.el,
        errors.add("slots", fieldRow("Slots", slots, "Stages this backend runs at once")).el,
        errors.add("memory_budget_mb", fieldRow("Memory budget (GB)", budget, "What one loaded model may use on the host, weights and context together. Needed to extend windows")).el,
        errors.add("window_cap_tokens", fieldRow("Window cap (tokens)", cap, "Never extend a window past this, for a host where a long context is too slow")).el,
        errors.add("hosted", fieldRow("Hosted", hosted, "A remote service rather than your own machine")).el,
        errors.add("paid", fieldRow("Paid", paid, "Every model on it costs money")).el,
        errors.add("metered", fieldRow("Metered", metered, "Tokens on this backend cost money; its daily and monthly caps below apply (AF-20)")).el,
        errors.add("daily_token_cap", fieldRow("Daily token cap", dailyCap, "Runner tokens per UTC day; blank or 0 is no cap")).el,
        errors.add("monthly_token_cap", fieldRow("Monthly token cap", monthlyCap, "Runner tokens per UTC month; blank or 0 is no cap")).el,
        keyField.el
      ),
      modelsField.el,
      errors.general,
      h(
        "div",
        { class: "settings-actions" },
        auto?.status ?? null,
        initial ? null : button("Cancel", done, { field: "cancel", icon: "cancel" }),
        initial ? button("Done", () => void auto?.flush().then(done), { primary: true, field: "close", icon: "approve" }) : button("Add backend", () => void save(), { primary: true, field: "save", icon: "approve" })
      )
    );
    if (auto) auto.watch(card);
    return card;
  }
  openFamiliesList() {
    const modal = openFamiliesList(this.deps);
    const close = modal.close.bind(modal);
    modal.close = () => {
      close();
      void this.refresh("families");
    };
  }
  renderSyncPlan(plan) {
    const group = (label, role, items) => h(
      "div",
      { class: "sync-group", attrs: { "data-role": role } },
      h("h5", { text: `${label} (${items.length})` }),
      items.length ? h("ul", { class: "sync-list" }, ...items.map((t) => h("li", { text: t }))) : h("p", { class: "field-hint", text: "none" })
    );
    return h(
      "div",
      { class: "sync-plan", attrs: { "data-role": "sync-plan" } },
      group("Create", "create", plan.create ?? []),
      group("Update", "update", (plan.update ?? []).map((u) => `${u.name}: ${(u.fields_changed ?? []).join(", ")}`)),
      group("Unchanged", "unchanged", plan.same ?? []),
      group("Skipped", "skipped", (plan.skipped ?? []).map((s15) => `${s15.name}: ${s15.reason}`))
    );
  }
  openSyncModal() {
    const peers = this.pairedEnabledPeers();
    const peerSelect = selectInput("peer", peers.map((p) => [p.name, p.name]), peers[0]?.name ?? "");
    const includeKeys = checkbox("include_keys", false);
    const tooltip = "Keys are copied to that node";
    includeKeys.setAttribute("title", tooltip);
    const planHost = h("div", { class: "sync-plan-host", attrs: { "data-role": "sync-plan" } });
    let previewed = false;
    const disableApply = () => {
      applyBtn.setAttribute("disabled", "true");
      applyBtn.disabled = true;
    };
    const enableApply = () => {
      applyBtn.removeAttribute("disabled");
      applyBtn.disabled = false;
    };
    const clearPreview = () => {
      previewed = false;
      disableApply();
    };
    const doApply = async () => {
      if (!previewed) return;
      const peer = peerSelect.value;
      const include = includeKeys.checked;
      try {
        const plan = await this.deps.syncBackends(peer, { include_keys: include, dry_run: false });
        replace(planHost, this.renderSyncPlan(plan));
        await this.load();
        this.deps.notify("Backends synced");
      } catch (err) {
        showToast6(err instanceof Error ? err.message : String(err), "error");
        return;
      }
    };
    const applyBtn = button("Apply", () => void doApply(), { field: "apply", icon: "approve", primary: true });
    disableApply();
    const doPreview = async () => {
      const peer = peerSelect.value;
      const include = includeKeys.checked;
      try {
        const plan = await this.deps.syncBackends(peer, { include_keys: include, dry_run: true });
        previewed = true;
        enableApply();
        replace(planHost, this.renderSyncPlan(plan));
      } catch (err) {
        showToast6(err instanceof Error ? err.message : String(err), "error");
        return;
      }
    };
    peerSelect.addEventListener("change", clearPreview);
    includeKeys.addEventListener("change", clearPreview);
    const previewBtn = button("Preview", () => void doPreview(), { field: "preview", icon: "view", primary: true });
    const body = h(
      "div",
      { class: "sync-modal", attrs: { "data-role": "sync-modal" } },
      fieldRow("Node", peerSelect, "Paired node to sync to").el,
      fieldRow("Include API keys", includeKeys, tooltip).el,
      h("div", { class: "row-actions" }, previewBtn, applyBtn),
      planHost
    );
    openModal4(body, { title: "Sync to node" });
  }
  retirePanel(b2) {
    const cancel = checkbox("cancel_running", true);
    const last = lastForRoles(this.candidates, b2.name);
    const onlyActive = this.backends.filter((x) => !x.retired && x.name !== b2.name).length === 0;
    const notes = [
      ...onlyActive ? ["This is the only active backend: while it is disabled nothing can be dispatched until you add one or enable one."] : [],
      ...last.length ? [`It is the only backend listed for: ${last.join(", ")}. Those roles will wait with no eligible backend.`] : []
    ];
    const run = async () => {
      let res;
      try {
        res = await this.deps.retireBackend(b2.name, cancel.checked);
      } catch {
        return;
      }
      this.retiring.delete(b2.name);
      this.showResult(res, `${b2.name} is disabled`);
      await this.refresh("backends", "runtime");
    };
    return h(
      "div",
      { class: "warn-box", attrs: { "data-panel": "retire" } },
      ...notes.map((n) => h("p", { text: n })),
      h("span", { class: "inline-check" }, cancel, "Stop what is running on this backend now"),
      h(
        "div",
        { class: "row-actions" },
        button("Disable", () => void run(), { primary: true, field: "confirm-retire", icon: "pause", word: true }),
        button("Keep enabled", () => {
          this.retiring.delete(b2.name);
          this.render();
        }, { field: "cancel-retire", icon: "cancel", word: true })
      )
    );
  }
  card(b2) {
    if (this.editing.has(b2.name)) {
      return this.backendForm(b2, () => {
        this.editing.delete(b2.name);
        void this.refresh("backends");
      });
    }
    const checked = new Map((this.checks.get(b2.name)?.results ?? []).map((c) => [c.Model, c]));
    const models = b2.models.map((m) => h(
      "div",
      { class: "model-row" },
      h("strong", { class: "model-name", text: m.model }),
      m.paid ? badge("paid") : null,
      this.checkBadge(checked.get(m.model), this.checks.get(b2.name)?.current === m.model),
      ...this.evalBadges(b2.name, m.model),
      m.max_concurrent > 0 ? badge(`max ${m.max_concurrent} at once`, "muted") : null,
      m.window_tokens ? badge(`window ${formatTokens(m.window_tokens)}${m.window_source === "observed" ? " (learned)" : ""}`, m.window_source === "observed" ? "warn" : "muted") : null,
      m.context_tokens ? badge(`max ${formatTokens(m.context_tokens)}`, "muted") : null,
      m.tier ? badge(`tier ${m.tier}`, m.tier === 3 ? "warn" : "muted") : null,
      m.too_big ? badge("too big for host", "warn") : null,
      ...this.restParts(b2.name, m.model),
      ...this.holdParts(b2, m.model),
      m.tools === "no" ? badge("no tools", "warn") : null
    ));
    return h(
      "div",
      { class: "profile-card", attrs: { "data-backend": b2.name } },
      h(
        "div",
        { class: "profile-header" },
        h(
          "span",
          { class: "row-actions" },
          h("strong", { text: b2.name }),
          b2.paid ? badge("paid") : null,
          b2.metered ? badge("metered", "warn") : null,
          b2.hosted ? badge("hosted", "muted") : null,
          b2.has_key ? badge("key set", "ok") : null,
          b2.hosted && !cliTypes.has(b2.api_type) && isPrivateHost(b2.host) ? h("span", { class: "badge badge-warn", text: "\u26A0 hosted?", attrs: { title: "Flagged hosted, but the host is a private or local address: it may be mis-flagged. Edit the backend and untick Hosted if it runs on your own machine or network.", "data-role": "hosted-warning" } }) : null,
          b2.retired ? badge("disabled", "warn") : null,
          b2.unconfined_verification ? badge("unconfined verification", "warn") : null,
          b2.suspended_since ? badge("suspended: not answering", "warn") : b2.down_until ? badge(b2.down_reason === "credential_rejected" ? "credential rejected" : "unreachable", "warn") : null
        ),
        h(
          "div",
          { class: "profile-actions" },
          b2.api_type === "ollama" && !b2.retired && (b2.memory_budget_mb ?? 0) > 0 ? button("Extend windows", () => void this.extend(b2.name), { field: "extend-windows", icon: "approve", word: true }) : null,
          b2.retired ? null : button(this.checks.get(b2.name)?.state === "running" ? "Checking\u2026" : "Check models", () => void this.check(b2.name), { field: "check-models", icon: "approve", word: true }),
          b2.retired ? null : button(this.evals.get(b2.name)?.state === "running" ? `Checking reviewers\u2026 ${this.evals.get(b2.name)?.done}/${this.evals.get(b2.name)?.total}` : "Check reviewers", () => void this.checkReviewers(b2.name), { field: "check-reviewers", icon: "approve", word: true }),
          button("Edit", () => {
            this.editing.add(b2.name);
            this.render();
          }, { field: "edit", icon: "edit" }),
          b2.retired ? button("Enable", () => void this.enable(b2.name), { field: "enable", icon: "approve", word: true }) : button("Disable", () => {
            this.retiring.add(b2.name);
            this.render();
          }, { field: "retire", icon: "pause", word: true }),
          button("Delete", () => void this.remove(b2), { field: "delete", icon: "trash", unavailable: this.whyNotDelete(b2) || void 0 })
        )
      ),
      h(
        "div",
        { class: "profile-fields" },
        cliTypes.has(b2.api_type) ? null : h("div", {}, h("label", { text: "Host" }), h("span", { text: b2.host })),
        h("div", {}, h("label", { text: "API type" }), h("span", { text: b2.api_type })),
        h("div", {}, h("label", { text: "Slots" }), h("span", { text: String(b2.slots) })),
        b2.metered ? h("div", {}, h("label", { text: "Token caps" }), h("span", { text: `${b2.daily_token_cap ? formatTokens(b2.daily_token_cap) + " / day" : "no daily cap"} \xB7 ${b2.monthly_token_cap ? formatTokens(b2.monthly_token_cap) + " / month" : "no monthly cap"}` })) : null,
        b2.retired ? null : h("div", {}, h("label", { text: "Pace" }), this.paceSelect(b2)),
        b2.memory_budget_mb ? h("div", {}, h("label", { text: "Memory budget" }), h("span", { text: `${Math.round(b2.memory_budget_mb / 1024)} GB${b2.window_cap_tokens ? `, windows capped at ${formatTokens(b2.window_cap_tokens)}` : ""}` })) : null,
        h("div", { class: "profile-wide" }, h("label", { text: "Models" }), h("div", { class: "model-list" }, ...models))
      ),
      b2.api_type === "ollama" && !b2.retired ? this.panelFor(b2.name).el : null,
      this.retiring.has(b2.name) ? this.retirePanel(b2) : null
    );
  }
  /** Pace is the duty cap (H20): how much of the time the backend may be kept busy. It applies at once, with no restart. */
  paceSelect(b2) {
    const now = b2.duty_percent && b2.duty_percent < 100 ? b2.duty_percent : 100;
    const opts = [["100", "Full speed"], ["75", "Busy 75% of the time"], ["50", "Busy 50% of the time"], ["25", "Busy 25% of the time"]];
    if (!opts.some(([v2]) => v2 === String(now))) opts.push([String(now), `Busy ${now}% of the time`]);
    const sel = selectInput("duty_percent", opts, String(now));
    sel.addEventListener("change", () => {
      void (async () => {
        try {
          await this.deps.patchBackend(b2.name, { duty_percent: Number(sel.value) }, { quiet: true });
          this.deps.notify(Number(sel.value) >= 100 ? `${b2.name} runs at full speed` : `${b2.name} is held to ${sel.value}% busy`);
        } catch {
        }
        await this.refresh("backends");
      })();
    });
    return sel;
  }
  /** One model's last check: answered, or why not. A failed model is passed over until it passes again. */
  checkBadge(c, now) {
    if (now) return badge("checking\u2026", "muted");
    if (!c) return null;
    const label = { failing: "not answering", rate_limited: "out of quota", unreachable: "unreachable", timeout: "too slow", empty: "empty reply" };
    const span = c.OK ? badge(`answers (${(c.Millis / 1e3).toFixed(1)}s)`, "ok") : badge(label[c.Class] ?? c.Class, "warn");
    span.setAttribute("title", `${c.OK ? "Passed" : c.Message || "Failed"} \u2014 checked ${new Date(c.Checked).toLocaleString()}`);
    span.setAttribute("data-role", c.OK ? "check-ok" : "check-failed");
    return span;
  }
  /**
   * One model's score on the seeded-defect cases (H32), one badge per layer:
   * how many planted defects it caught, and how many fixed versions it
   * wrongly flagged. A reviewer that misses defects, or flags clean code, is
   * not one to trust with a gate.
   */
  evalBadges(backend, mdl) {
    const ev = this.evals.get(backend);
    if (!ev) return [];
    const rows = ev.rows.filter((r) => r.model === mdl);
    return ev.summary.filter((s15) => s15.model === mdl).map((s15) => {
      const bad = s15.caught < s15.defects || s15.false_alarms > 0 || s15.unread > 0;
      const label = `${s15.layer === "task" ? "task review" : "acceptance"} ${s15.caught}/${s15.defects}${s15.false_alarms ? `, ${s15.false_alarms} false alarm${s15.false_alarms === 1 ? "" : "s"}` : ""}${s15.unread ? `, ${s15.unread} unread` : ""}`;
      const el2 = badge(label, bad ? "warn" : "ok");
      el2.setAttribute("title", rows.filter((r) => r.layer === s15.layer).map((r) => `${r.case} (${r.variant}): ${r.outcome}${r.detail ? ` \u2014 ${r.detail}` : ""}`).join("\n"));
      el2.setAttribute("data-role", "eval-score");
      return el2;
    });
  }
  /** Run the seeded-defect cases through every model of a backend (H32) and follow the run until it ends. */
  async checkReviewers(name) {
    try {
      this.evals.set(name, await this.deps.checkReviewers(name, { layers: ["task", "acceptance"] }));
    } catch {
      return;
    }
    this.drawCards();
    while (this.evals.get(name)?.state === "running") {
      await new Promise((r) => setTimeout(r, checkPollMs));
      if (this.disposed) return;
      try {
        this.evals.set(name, await this.deps.evalStatus(name));
      } catch {
        break;
      }
      if (this.disposed) return;
      this.drawCards();
    }
    const weak = (this.evals.get(name)?.summary ?? []).filter((s15) => s15.caught < s15.defects || s15.false_alarms > 0);
    this.deps.notify(weak.length ? `${weak.length} model score${weak.length === 1 ? "" : "s"} on ${name} missed a defect or raised a false alarm` : `Every model on ${name} caught every planted defect`);
  }
  /** Check every model of a backend, one after the other (H27), and follow the run until it ends. */
  async check(name) {
    try {
      this.checks.set(name, await this.deps.checkModels(name));
    } catch {
      return;
    }
    this.drawCards();
    while (this.checks.get(name)?.state === "running") {
      await new Promise((r) => setTimeout(r, checkPollMs));
      if (this.disposed) return;
      try {
        this.checks.set(name, await this.deps.checkStatus(name));
      } catch {
        break;
      }
      if (this.disposed) return;
      this.drawCards();
    }
    const bad = (this.checks.get(name)?.results ?? []).filter((c) => !c.OK);
    this.deps.notify(bad.length ? `${bad.length} model${bad.length === 1 ? "" : "s"} on ${name} did not answer: ${bad.map((c) => c.Model).join(", ")}` : `Every model on ${name} answered`);
  }
  /** Raise each model's served window as far as the backend's memory budget allows (H15d). */
  async extend(name) {
    try {
      const res = await this.deps.extendWindows(name);
      const done = res.filter((r) => r.applied).length;
      this.deps.notify(done > 0 ? `Extended ${done} of ${res.length} model windows on ${name}` : `No window changed on ${name}: ${res.map((r) => `${r.model}: ${r.note}`).join("; ")}`);
    } catch {
      return;
    }
    await this.refresh("backends");
  }
  pairedEnabledPeers() {
    return this.peers.filter((p) => p.enabled && (p.paired_at === void 0 || p.paired_at > 0));
  }
  /** Why a backend cannot be deleted yet, or '' when it can. The server enforces the same two rules. */
  whyNotDelete(b2) {
    if (!b2.retired) return "Disable this backend first; only a disabled backend can be deleted.";
    const lists = usedBy(this.candidates, b2.name);
    return lists.length > 0 ? `Still on these candidate lists: ${lists.join(", ")}. Remove it from them to delete it.` : "";
  }
  /** restParts shows a resting model with the time it comes back and a way to wake it now. */
  restParts(backend, model) {
    const r = this.rests.get(backend + "\0" + model);
    if (!r || r.until <= Date.now()) return [];
    const at2 = new Date(r.until).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
    return [
      badge(`resting until ${at2} (${r.reason}${r.streak > 1 ? `, ${r.streak} in a row` : ""})`, "warn"),
      button("Wake", () => void this.wake(backend, model), { field: "wake-model", word: true })
    ];
  }
  /** holdParts is the Hold toggle of a hosted model: held, its work waits while it rests instead of moving on. */
  holdParts(b2, model) {
    if (!b2.hosted) return [];
    const held = this.holds.has(b2.name + "\0" + model);
    return [
      held ? badge("held: work waits for it when it rests", "muted") : null,
      button(held ? "Release" : "Hold", () => void this.hold(b2.name, model, !held), { field: "hold-model", word: true })
    ];
  }
  async hold(backend, model, on2) {
    try {
      await this.deps.setHold(backend, model, on2);
      this.deps.notify(on2 ? `${model} is held: its work waits for it when it rests` : `${model} is released`);
    } catch {
      return;
    }
    await this.refresh("holds");
  }
  async wake(backend, model) {
    try {
      await this.deps.wakeModel(backend, model);
      this.deps.notify(`${model} is back in use`);
    } catch {
      return;
    }
    await this.refresh("runtime");
  }
  async remove(b2) {
    const sure = await this.deps.confirm(
      `Delete backend ${b2.name} and its ${b2.models.length} model${b2.models.length === 1 ? "" : "s"}? Past stages keep the name, so history stays. This cannot be undone.`,
      "Delete"
    );
    if (!sure) return;
    try {
      await this.deps.deleteBackend(b2.name);
      this.deps.notify(`${b2.name} is deleted`);
    } catch {
      return;
    }
    await this.refresh("backends", "runtime");
  }
  async enable(name) {
    try {
      this.showResult(await this.deps.enableBackend(name), `${name} is enabled`);
    } catch {
      return;
    }
    await this.refresh("backends", "runtime");
  }
  /** meteredUsageSection is the dashboard card that shows where metered tokens go (AF-20). */
  meteredUsageSection() {
    const rows = [...this.usage.values()];
    if (rows.length === 0) return null;
    return section(
      "Metered usage",
      h("p", { class: "field-hint", text: "Runner tokens per UTC day and month. A metered backend at its cap rests until the window resets; work moves to the next candidate." }),
      h("div", { class: "profile-list" }, ...rows.map((u) => h(
        "div",
        { class: "profile-card", attrs: { "data-role": "metered-usage", "data-backend": u.backend } },
        h("div", { class: "profile-header" }, h("strong", { text: u.backend }), u.at_cap ? badge(`at cap until ${new Date(u.cap_resets ?? 0).toLocaleString()} (${u.cap_window})`, "warn") : badge("under cap", "ok")),
        h("p", { text: `Today ${formatTokens(u.day_tokens)}${u.daily_token_cap ? ` of ${formatTokens(u.daily_token_cap)}` : " (no cap)"} \xB7 this month ${formatTokens(u.month_tokens)}${u.monthly_token_cap ? ` of ${formatTokens(u.monthly_token_cap)}` : " (no cap)"}` })
      )))
    );
  }
  // ─── Role candidates ─────────────────────────────────────────────────────
  bulkEditor() {
    return buildBulkEditor({
      backends: this.backends,
      editors: this.rolesHost,
      onCatalogUpdate: (update) => {
        this.bulkUpdate = update;
      },
      hasDraft: (role) => this.drafts.has(role),
      append: (body) => this.deps.appendCandidates(body, { quiet: true }),
      refresh: () => this.refreshCandidates()
    });
  }
  serverRows(role) {
    return this.candidates.filter((c) => c.scope === "global" && c.role === role).sort((a, b2) => a.position - b2.position).map((c) => ({ backend: c.backend, model: c.model, optIn: true }));
  }
  roleEditor(role) {
    return buildRoleEditor({
      role,
      onRefresh: (fn2) => this.roleUpdates.set(role, fn2),
      backends: this.backends,
      rows: () => this.drafts.get(role) ?? this.serverRows(role),
      hasDraft: () => this.drafts.has(role),
      setDraft: (rows) => {
        if (rows) this.drafts.set(role, rows);
        else this.drafts.delete(role);
      },
      save: async (body) => {
        this.candidates = await this.deps.putCandidates(role, body, { quiet: true });
        this.deps.notify(`Saved ${role} candidates`);
      },
      emptyNote: "No candidates: this role has no eligible backend and its stages wait."
    });
  }
  async drawLimits() {
    void this.limitsAuto?.flush();
    const slug = this.limitsSlug;
    const seq = ++this.limitRead;
    this.limitInputs = /* @__PURE__ */ new Map();
    if (!slug) {
      replace(this.limitsHost, h("p", { class: "field-hint", text: "No projects yet." }));
      return;
    }
    let overrides;
    try {
      overrides = (await this.deps.limits(slug)).limits ?? {};
    } catch {
      return;
    }
    if (this.disposed || seq !== this.limitRead) return;
    this.limitValues = overrides;
    const errors = new FormErrors();
    const inputs = /* @__PURE__ */ new Map();
    this.limitInputs = inputs;
    const rows = LIMIT_FIELDS.map((f) => {
      const input = textInput(f.key, overrides[f.key] ?? "", { placeholder: `inherit (${String(this.globals[f.key] ?? "")})` });
      inputs.set(f.key, input);
      return errors.add(f.key, fieldRow(f.label, input, "Blank uses the global value")).el;
    });
    const read = () => {
      const body = {};
      for (const [k, input] of inputs) body[k] = input.value.trim();
      return body;
    };
    const save = async () => {
      errors.clear();
      try {
        const saved = await this.deps.putLimits(slug, read(), { quiet: true });
        if (seq === this.limitRead) this.limitValues = saved.limits ?? {};
      } catch (err) {
        errors.show(err);
        return false;
      }
      return true;
    };
    const auto = autosave({ snapshot: () => JSON.stringify(read()), save });
    this.limitsAuto = auto;
    const box = h("div", { class: "profile-fields", attrs: { "data-role": "project-limits" } }, ...rows);
    replace(this.limitsHost, box, errors.general, h("div", { class: "settings-actions" }, auto.status));
    auto.watch(box);
  }
  // ─── Whole view ──────────────────────────────────────────────────────────
  /** The configuration file section: export, and a previewed import (H13). The panel keeps its state across renders. */
  configSection() {
    if (!this.configPanel) {
      this.configPanel = new ConfigPanel(defaultConfigDeps(), () => void this.load());
      this.configPanel.render();
    }
    return section("Configuration file", this.configPanel.el);
  }
  changed(key, value) {
    const signature = JSON.stringify(value);
    if (this.signatures.get(key) === signature) return false;
    this.signatures.set(key, signature);
    return true;
  }
  drawCards() {
    for (const [name, slot] of this.cards) {
      if (this.backends.some((b2) => b2.name === name)) continue;
      this.cardsHost.removeChild(slot);
      this.cards.delete(name);
      this.signatures.delete("card:" + name);
      this.panels.get(name)?.unmount();
      this.panels.delete(name);
    }
    for (const b2 of this.backends) {
      let slot = this.cards.get(b2.name);
      if (!slot) {
        slot = h("div");
        this.cards.set(b2.name, slot);
        this.cardsHost.appendChild(slot);
      }
      const state = this.editing.has(b2.name) ? "editing" : this.retiring.has(b2.name) ? "retiring" : [
        b2,
        this.checks.get(b2.name),
        this.evals.get(b2.name),
        this.whyNotDelete(b2),
        ...b2.models.map((m) => {
          const key = b2.name + "\0" + m.model;
          const rest = this.rests.get(key);
          return [rest && rest.until > Date.now() ? rest : null, this.holds.has(key)];
        })
      ];
      const active2 = document.activeElement;
      if (Array.isArray(state) && active2 && ["INPUT", "SELECT", "TEXTAREA"].includes(active2.tagName) && slot.contains(active2)) {
        if (!this.deferredCards.has(active2)) {
          this.deferredCards.add(active2);
          active2.addEventListener("blur", () => {
            this.deferredCards.delete(active2);
            queueMicrotask(() => {
              if (!this.disposed) this.drawCards();
            });
          }, { once: true });
        }
        continue;
      }
      if (this.changed("card:" + b2.name, state)) replace(slot, this.card(b2));
    }
  }
  render() {
    if (!this.loaded) return;
    if (!this.shellReady) {
      this.projectPicker.addEventListener("change", () => {
        this.limitsSlug = this.projectPicker.value;
        void this.drawLimits();
      });
      replace(this.host, h(
        "div",
        { class: "settings-host" },
        this.warningsHost,
        section("Backends", this.backendHeader, this.addHost, this.cardsHost),
        this.usageHost,
        section(
          "Role candidates",
          h("p", { class: "field-hint", text: "Tried in order; a paid model is used only when you list it here and opt in." }),
          this.bulkHost,
          this.rolesHost
        ),
        section("Project limits", fieldRow("Project", this.projectPicker).el, this.limitsHost),
        this.configSection()
      ));
      this.shellReady = true;
    }
    if (this.changed("warnings", this.warnings)) replace(
      this.warningsHost,
      this.warnings.length ? h(
        "div",
        { class: "warn-box", attrs: { "data-role": "warnings" } },
        ...this.warnings.map((w) => h("p", { text: w })),
        button("Dismiss", () => {
          this.warnings = [];
          this.render();
        }, { field: "dismiss", icon: "remove" })
      ) : null
    );
    if (this.changed("header", [this.backends.length, this.adding, this.pairedEnabledPeers().map((p) => p.name)])) {
      const hasPeer = this.pairedEnabledPeers().length > 0;
      replace(
        this.backendHeader,
        this.backends.length ? h("span", { class: "field-hint", text: `${this.backends.length} configured` }) : h(
          "div",
          { class: "plan-empty", attrs: { "data-role": "no-backends" } },
          h("h3", { text: "No backends configured" }),
          h("p", { text: "Nothing is dispatched until you add a backend that serves at least one model." })
        ),
        h(
          "div",
          { class: "row-actions" },
          hasPeer ? button("Sync to node", () => this.openSyncModal(), { field: "sync-backends", icon: "refresh" }) : null,
          this.adding ? null : button(
            "Add backend",
            () => {
              this.adding = true;
              this.render();
            },
            { primary: true, field: "add-backend", icon: "add" }
          )
        )
      );
    }
    if (this.changed("adding", this.adding)) replace(
      this.addHost,
      this.adding ? this.backendForm(null, () => {
        this.adding = false;
        void this.refresh("backends", "runtime", "checks:*");
      }) : null
    );
    this.drawCards();
    if (this.changed("usage", [...this.usage.values()])) replace(this.usageHost, this.meteredUsageSection());
    const catalogChanged = this.changed("choices", this.backends.map((b2) => [b2.name, b2.retired, b2.paid, b2.models.map((m) => [m.model, m.paid, m.tier, m.tools, m.too_big])]));
    if (catalogChanged) {
      if (this.bulkUpdate) this.bulkUpdate(this.backends);
      else replace(this.bulkHost, this.bulkEditor());
    }
    for (const role of ROLES) {
      const rowsChanged = this.changed("role:" + role, this.serverRows(role));
      const update = this.roleUpdates.get(role);
      if (!update) this.rolesHost.appendChild(this.roleEditor(role));
      else if (rowsChanged || catalogChanged) update(this.backends, catalogChanged);
    }
    const slugs = this.projects.map((p) => p.slug);
    if (this.changed("projects", slugs)) {
      replace(this.projectPicker, ...slugs.map((slug2) => h("option", { text: slug2, attrs: { value: slug2 } })));
      const slug = slugs.includes(this.limitsSlug) ? this.limitsSlug : slugs[0] ?? "";
      this.projectPicker.value = slug;
      if (slug !== this.limitsSlug || !slug) {
        this.limitsSlug = slug;
        void this.drawLimits();
      }
    }
    const stored = this.projects.find((p) => p.slug === this.limitsSlug)?.limits ?? {};
    if (this.changed("limits", [this.limitsSlug, stored]) && this.limitInputs.size) {
      for (const [key, input] of this.limitInputs) {
        if (input.value === (this.limitValues[key] ?? "")) input.value = stored[key] ?? "";
      }
      this.limitValues = stored;
    }
    for (const [key, input] of this.limitInputs) {
      const hint = `inherit (${String(this.globals[key] ?? "")})`;
      if (input.getAttribute("placeholder") !== hint) input.setAttribute("placeholder", hint);
    }
  }
};
function mountBackends(host) {
  return new BackendsView(host, defaultBackendsDeps()).mount();
}

// web/agentflow/js/activity.ts
function describe2(ef, draft, tasks) {
  const n = `#${ef.id}`;
  if (ef.release?.state === "merged") {
    return { kind: "rest", text: `${n}: merged into ${ef.release.branch}`, tab: "board", since: 0 };
  }
  switch (ef.status) {
    case "draft":
      if (draft?.state === "running") {
        const what = draft.purpose === "split" ? "Splitting the FRD into parts" : draft.purpose === "polish" ? "Tidying the FRD" : "Drafting the FRD";
        return { kind: "busy", text: `${what}\u2026`, tab: "frd", since: draft.started ?? 0 };
      }
      if (ef.frd?.latest) return { kind: "wait", text: `${n}: review the FRD and approve it`, tab: "frd", since: 0 };
      return { kind: "wait", text: `${n}: describe what to build`, tab: "frd", since: 0 };
    case "planning":
      return { kind: "busy", text: `${n}: planning\u2026`, tab: "plan", since: ef.updated };
    case "plan_ready":
      return { kind: "wait", text: `${n}: review the plan and approve it`, tab: "plan", since: 0 };
    case "plan_approved":
    case "compiling":
      return { kind: "busy", text: `${n}: turning the plan into tasks\u2026`, tab: "queue", since: ef.updated };
    case "queue_draft":
      return { kind: "wait", text: `${n}: review the queue and approve it`, tab: "queue", since: 0 };
    case "queue_approved":
      return { kind: "wait", text: `${n}: queue approved; start the run`, tab: "board", since: 0 };
    case "running": {
      const halted = tasks.find((t) => t.halted);
      if (halted) return { kind: "wait", text: `${n}: ${halted.key} needs attention`, tab: "board", since: 0 };
      const waiting = tasks.find((t) => t.status === "blocked" || (t.waiting_reason ?? "") !== "" || t.waiting_on_gate);
      if (waiting) return { kind: "wait", text: `${n}: ${waiting.key} waiting`, tab: "board", since: 0 };
      const cur = tasks.map((t) => t.current).find((c) => c);
      const done = tasks.filter((t) => t.status === "passed").length;
      const progress = tasks.length ? ` (${done}/${tasks.length} done)` : "";
      const anyCur = cur;
      const started = Number(anyCur?.started ?? anyCur?.since ?? anyCur?.updated ?? 0);
      const stallMinutes = Number(ef.stall_minutes ?? 10);
      const stalled = started > 0 && Date.now() - started > stallMinutes * 60 * 1e3;
      const note = anyCur?.progress_note;
      const text = cur ? `${n}: ${cur.task} ${cur.role} on ${cur.backend}/${cur.model}${progress}${note ? ` \u2014 ${note}` : ""}` : `${n}: running${progress}`;
      return {
        kind: stalled ? "stalled" : "busy",
        text,
        tab: "board",
        since: started > 0 ? started : 0,
        seat: anyCur?.seat
      };
    }
    case "paused":
      return { kind: "rest", text: `${n}: paused`, tab: "board", since: 0 };
    case "complete":
      return { kind: "rest", text: `${n}: complete; ready to merge`, tab: "board", since: 0 };
    case "abandoned":
      return { kind: "rest", text: `${n}: abandoned`, tab: "history", since: 0 };
    default:
      return { kind: "rest", text: `${n}: ${ef.status.replace(/_/g, " ")}`, tab: "frd", since: 0 };
  }
}
function clock(ms2) {
  const s15 = Math.max(0, Math.floor(ms2 / 1e3));
  return s15 < 60 ? `${s15}s` : `${Math.floor(s15 / 60)}m ${String(s15 % 60).padStart(2, "0")}s`;
}
var Activity = class {
  constructor(el2, open, deps = { efforts: api.efforts, draftState: (s15, i) => api.draftState(s15, i, { quiet: true }), tasks: api.tasks }) {
    this.el = el2;
    this.open = open;
    this.deps = deps;
    this.slug = "";
    this.line = null;
    this.ticker = null;
    this.clockEl = null;
    this.off = null;
    this.stopPoll = null;
    this.disposed = false;
    this.seq = 0;
  }
  mount(slug) {
    this.slug = slug;
    this.off = subscribe((ev) => {
      if (["state.changed", "effort.update", "project.update", "draft.update"].includes(ev.type)) void this.refresh();
    });
    this.stopPoll = startPoll(() => this.line?.kind === "busy", () => this.refresh());
    void this.refresh();
    return () => {
      this.disposed = true;
      this.stopTicker();
      this.off?.();
      this.stopPoll?.();
    };
  }
  /** setProject points the strip at another project. */
  setProject(slug) {
    this.slug = slug;
    this.line = null;
    this.render();
    void this.refresh();
  }
  async refresh() {
    if (this.disposed) return;
    const slug = this.slug;
    const seq = ++this.seq;
    let line2 = null;
    try {
      const ef = slug ? chooseEffort(slug, await this.deps.efforts(slug)) : void 0;
      if (ef) {
        const draft = ef.status === "draft" ? await this.deps.draftState(slug, ef.id).catch(() => null) : null;
        const tasks = ef.status === "running" ? await this.deps.tasks(slug, ef.id).catch(() => []) : [];
        line2 = describe2(ef, draft, tasks);
      }
    } catch {
      return;
    }
    if (this.disposed || seq !== this.seq || slug !== this.slug) return;
    if (JSON.stringify(this.line) === JSON.stringify(line2)) return;
    this.line = line2;
    this.render();
  }
  stopTicker() {
    if (this.ticker) clearInterval(this.ticker);
    this.ticker = null;
    this.clockEl = null;
  }
  render() {
    this.stopTicker();
    const l = this.line;
    if (!l) {
      replace(this.el);
      this.el.setAttribute("hidden", "");
      return;
    }
    this.el.removeAttribute("hidden");
    this.el.setAttribute("data-kind", l.kind);
    const clockEl = l.since > 0 ? h("span", { class: "field-hint", attrs: { "data-role": "elapsed" }, text: clock(Date.now() - l.since) }) : null;
    this.clockEl = clockEl;
    if (clockEl && l.since > 0) {
      const since = l.since;
      this.ticker = setInterval(() => {
        if (this.clockEl) this.clockEl.textContent = clock(Date.now() - since);
      }, 1e3);
    }
    const terminalLink = l.seat ? h("a", { class: "activity-terminal-link", text: "Open terminal", attrs: { "data-role": "open-terminal", href: seatTerminalURL(String(l.seat)) } }) : null;
    replace(
      this.el,
      h("span", { class: "activity-dot", attrs: { "aria-hidden": "true" } }),
      h("span", { class: "activity-text", text: l.text, attrs: { "data-role": "activity-text" } }),
      clockEl,
      terminalLink,
      h("button", {
        class: "ui-modal-btn af-has-icon af-icon-only",
        attrs: { type: "button", title: "Open it", "aria-label": "Open it", "data-action": "open-activity" },
        on: { click: () => this.open(l.tab) }
      }, icon("next"))
    );
  }
};

// web/agentflow/js/board.ts
import { confirmDialog as confirmDialog7, copyText as copyText3, showToast as showToast7 } from "/shared/dist/shared.mjs";

// web/agentflow/js/effort-cleanup.ts
function effortCleanup(ef) {
  const summary = ef.clean_summary;
  const leftovers = summary?.leftovers ?? [];
  const leftoverText = leftovers.length === 0 ? "leftovers: (none)" : `leftovers: ${leftovers.map((l) => `${l.path} \u2014 ${l.reason}`).join("; ")}`;
  return h(
    "div",
    { class: "effort-cleanup", attrs: { "data-role": "cleanup", "data-component": "effort-cleanup" } },
    h("div", { attrs: { "data-role": "bytes-freed" }, text: `Bytes freed: ${summary?.bytes_freed ?? 0}` }),
    h("div", { attrs: { "data-role": "leftovers" }, text: leftoverText }),
    h("div", { attrs: { "data-role": "disk-use" }, text: `Disk use: ${ef.disk_use ?? 0}` }),
    h("div", { attrs: { "data-role": "total-disk-use" }, text: `Total disk use: ${ef.total_disk_use ?? 0}` })
  );
}

// web/agentflow/js/stream.ts
var defaultStreamDeps = () => ({ open: (url) => new EventSource(url) });
var MAX_LINES = 2e3;
var StreamPanel = class {
  constructor(panel, deps) {
    this.panel = panel;
    this.deps = deps;
    this.source = null;
    this.out = h("div", { class: "stream-output", attrs: { "data-role": "stream-output" } });
    this.status = h("span", { class: "stream-status", attrs: { "data-role": "stream-status" } });
    this.lines = 0;
    /** The stage being shown; 0 when closed. */
    this.stageId = 0;
  }
  /** open shows a stage: live output for a running one, the stored output otherwise. */
  open(st2) {
    this.closeSource();
    this.stageId = st2.id;
    this.lines = 0;
    replace(this.out);
    replace(
      this.panel,
      h(
        "div",
        { class: "stream-header" },
        h("strong", { text: `${st2.role} \xB7 ${st2.backend}/${st2.model}` }),
        this.status,
        button("Close", () => this.close(), { field: "close-stream", icon: "cancel" })
      ),
      this.out
    );
    this.panel.removeAttribute("hidden");
    if (st2.state === "running") {
      this.setStatus("running", "running");
      const es2 = this.deps.open(stageStreamURL(st2.id));
      this.source = es2;
      es2.addEventListener("output", (ev) => this.onOutput(ev.data ?? ""));
      es2.addEventListener("status", (ev) => this.setStatus(ev.data ?? "", ev.data === "completed" ? "completed" : "running"));
      es2.addEventListener("done", () => {
        this.setStatus("finished", "completed");
        this.closeSource();
      });
      es2.addEventListener("error", () => {
        this.setStatus("stream ended", "");
        this.closeSource();
      });
    } else {
      this.setStatus(st2.outcome || st2.state, st2.outcome === "pass" ? "completed" : "");
      this.append(st2.raw_output || "(no output recorded)");
    }
  }
  close() {
    this.closeSource();
    this.stageId = 0;
    this.panel.setAttribute("hidden", "");
    replace(this.panel);
  }
  closeSource() {
    this.source?.close();
    this.source = null;
  }
  setStatus(text, cls) {
    this.status.textContent = text;
    this.status.className = "stream-status" + (cls ? " " + cls : "");
  }
  onOutput(data) {
    let line2 = data;
    try {
      const parsed = JSON.parse(data);
      if (typeof parsed.line === "string") line2 = parsed.line;
    } catch {
    }
    this.append(line2);
  }
  append(text) {
    this.out.appendChild(document.createTextNode(text + "\n"));
    this.lines++;
    while (this.lines > MAX_LINES && this.out.childNodes.length > 0) {
      this.out.removeChild(this.out.childNodes[0]);
      this.lines--;
    }
    this.out.scrollTop = this.out.scrollHeight;
  }
};

// web/agentflow/js/board.ts
var defaultBoardDeps = () => ({
  project: api.project,
  efforts: api.efforts,
  tasks: api.tasks,
  task: api.task,
  run: api.run,
  retryTask: api.retryTask,
  applyResolution: api.applyResolution,
  editTask: api.editTask,
  overrideTask: api.overrideTask,
  abandonEffort: api.abandonEffort,
  reviewDrySpell: api.reviewDrySpell,
  reviewDrySpellEffort: api.reviewDrySpellEffort,
  drySpell: api.drySpell,
  gitCommands: api.gitCommands,
  confirm: (m, label = "Confirm") => confirmDialog7(m, { confirmLabel: label }),
  copy: (t) => void copyText3(t),
  notify: (m) => void showToast7(m, "success")
});
var rec = (v2) => v2 && typeof v2 === "object" ? v2 : {};
var strs = (v2) => Array.isArray(v2) ? v2.map((x) => String(x)) : [];
function counts(tasks) {
  const out = { total: tasks.length };
  for (const t of tasks) out[t.status] = (out[t.status] ?? 0) + 1;
  return out;
}
var stageOf = (a, role) => a.stages.filter((s15) => s15.role === role).pop();
function block(title, ...children) {
  return h("div", { class: "detail-section" }, h("h4", { text: title }), ...children);
}
var mono = (text) => h("pre", { class: "detail-mono", text });
var bullets = (items) => h("ul", { class: "plan-review-notes" }, ...items.map((i) => h("li", { text: i })));
function renderVerify(parsed) {
  const r = rec(parsed);
  const checks = Array.isArray(r.checks) ? r.checks : [];
  return h(
    "div",
    { attrs: { "data-role": "verify-report" } },
    h("div", { class: "row-actions" }, chip(r.pass === false ? "failed" : "passed"), h("span", { class: "field-hint", text: `${checks.length} check${checks.length === 1 ? "" : "s"}` })),
    checks.length ? h("ul", { class: "plan-review-notes" }, ...checks.map((c) => h("li", {}, h("strong", { text: String(c.name ?? "") }), ` ${c.pass ? "passed" : "failed"}`, c.detail ? ` \u2014 ${String(c.detail)}` : null))) : null,
    strs(r.new_failures).length ? block("New failures", bullets(strs(r.new_failures))) : null,
    strs(r.baseline_failures).length ? block("Baseline failures", bullets(strs(r.baseline_failures))) : null,
    strs(r.warnings).length ? block("Warnings", bullets(strs(r.warnings))) : null
  );
}
function renderReviewOut(parsed) {
  const r = rec(parsed);
  const issues = Array.isArray(r.issues) ? r.issues : [];
  return h(
    "div",
    { attrs: { "data-role": "reviewer-report" } },
    h("div", { class: "row-actions" }, r.verdict ? chip(String(r.verdict)) : null),
    r.summary ? h("p", { text: String(r.summary) }) : null,
    issues.length ? h("ul", { class: "plan-review-notes" }, ...issues.map((i) => h("li", {}, h("strong", { text: String(i.severity ?? "") }), ` ${String(i.description ?? "")}`, i.file ? ` (${String(i.file)}${i.line ? ":" + String(i.line) : ""})` : null))) : null,
    r.repair_prompt ? block("Repair prompt", mono(String(r.repair_prompt))) : null,
    r.blocked ? h("p", { text: `Blocked: ${String(r.blocked)}` }) : null
  );
}
var Board = class {
  constructor(host, panel, slug, deps, streamDeps, yolo = defaultYoloDeps()) {
    this.host = host;
    this.panel = panel;
    this.slug = slug;
    this.deps = deps;
    this.yolo = yolo;
    this.efforts = [];
    this.tasks = [];
    this.selected = "";
    this.detail = null;
    /** runState is the LIVE state (project.run_state); the effort's persisted run_state is only a hint. */
    this.runState = "stopped";
    /** stopReason is why the system stopped the run ("budget"), else empty. */
    this.stopReason = "";
    this.git = null;
    this.editing = false;
    this.header = h("div");
    this.left = h("div", { class: "console-left" });
    this.detailHost = h("div", { class: "board-detail-slot" });
    this.body = h("div", { class: "console-body" }, this.left, this.detailHost);
    this.headerKey = "";
    this.taskKey = "";
    this.detailKey = "";
    this.detailEl = null;
    this.reasonEl = null;
    this.cleanEl = null;
    this.actionEls = [];
    this.fresh = true;
    // rebuild the detail pane on the next render
    this.stateSeq = 0;
    // bumped by run-state events so a slower fetch cannot overwrite them
    this.gitFailed = null;
    // effort id whose git commands failed
    this.loaded = false;
    this.off = null;
    this.stopPoll = null;
    this.errors = new FormErrors();
    this.stream = new StreamPanel(panel, streamDeps);
  }
  mount() {
    this.off = subscribe((ev) => this.handle(ev));
    this.stopPoll = startPoll(() => isTransient(this.current?.status) || this.runState === "running" && this.current?.run_state === "running", () => this.refresh());
    void this.load();
    return () => {
      this.off?.();
      this.off = null;
      this.stopPoll?.();
      this.stopPoll = null;
      this.stream.close();
    };
  }
  /** handle applies one stream event: a run-state change shows at once, the rest refetch. */
  handle(ev) {
    if (ev.type === "state.changed") {
      void this.refresh();
    } else if (ev.type === "project.run_state" && ev.project === this.slug) {
      this.stateSeq++;
      this.runState = ev.state;
      if (ev.state !== "stopped") this.stopReason = "";
      this.render();
      void this.refresh();
    } else if ((ev.type === "effort.update" || ev.type === "task.update" || ev.type === "project.update") && ev.project === this.slug) {
      void this.refresh();
    }
  }
  async load() {
    try {
      this.efforts = await this.deps.efforts(this.slug);
    } catch {
      if (!this.loaded) return;
    }
    this.loaded = true;
    this.current = chooseEffort(this.slug, this.efforts);
    this.selected = "";
    this.detail = null;
    this.git = null;
    this.fresh = true;
    this.stream.close();
    await this.refresh();
  }
  /** refresh refetches the efforts, the task list and the open task. */
  async refresh() {
    const seq = this.stateSeq;
    try {
      const live = await this.deps.project(this.slug);
      if (seq === this.stateSeq) {
        this.runState = live.run_state;
        this.stopReason = live.stop_reason ?? "";
      }
    } catch {
    }
    try {
      this.efforts = await this.deps.efforts(this.slug);
      this.current = this.efforts.find((e) => e.id === this.current?.id) ?? chooseEffort(this.slug, this.efforts);
      this.loaded = true;
      const ef = this.current;
      this.tasks = ef ? await this.deps.tasks(this.slug, ef.id) : [];
      const key = this.selected;
      if (ef && key && this.tasks.some((t) => t.key === key)) {
        const detail = await this.deps.task(this.slug, ef.id, key);
        if (this.selected === key && this.current?.id === ef.id) this.detail = detail;
      }
      if (ef?.status === "complete" && !ef.release && !this.git && this.gitFailed !== ef.id) {
        try {
          this.git = await this.deps.gitCommands(this.slug, ef.id, { quiet: true });
        } catch {
          this.gitFailed = ef.id;
        }
      }
    } catch {
    }
    this.render();
  }
  async select(key) {
    const ef = this.current;
    if (!ef) return;
    this.selected = key;
    this.editing = false;
    this.fresh = true;
    try {
      const detail = await this.deps.task(this.slug, ef.id, key);
      if (this.selected !== key || this.current?.id !== ef.id) return;
      this.detail = detail;
    } catch {
      return;
    }
    this.render();
  }
  async control(op) {
    if (op === "stop" && !await this.deps.confirm(`Stop ${this.slug}? Running stages are cancelled.`, "Stop")) return;
    try {
      await this.deps.run(this.slug, op);
    } catch {
      return;
    }
    await this.refresh();
  }
  // ─── Halted-task actions (AT9) ───────────────────────────────────────────
  async retry(key, clean) {
    const ef = this.current;
    if (!ef || !await this.deps.confirm(`Retry ${key}? Its attempt counters are reset${clean ? " and its worktree is recreated clean" : ""}.`, "Retry")) return;
    try {
      await this.deps.retryTask(this.slug, ef.id, key, clean);
    } catch {
      return;
    }
    this.fresh = true;
    this.deps.notify(`Retrying ${key}`);
    await this.refresh();
  }
  async applyAdvice(key) {
    const ef = this.current;
    const apply = this.deps.applyResolution;
    if (!ef || !apply || !await this.deps.confirm(`Apply the resolver's advice to ${key} and retry it in the same worktree?`, "Apply")) return;
    try {
      await apply(this.slug, ef.id, key);
    } catch {
      return;
    }
    this.fresh = true;
    this.deps.notify(`Applied the resolver's advice to ${key}`);
    await this.refresh();
  }
  async override(key, reason, action) {
    const ef = this.current;
    if (!ef) return;
    if (reason.trim() === "") {
      this.errors.show(new ApiError(400, "A reason is required", "reason"));
      return;
    }
    const fromEls = this.actionEls.map((el2) => el2.value).find((v2) => v2.trim() !== "") ?? "";
    const chosen = (action && action.trim() !== "" ? action : fromEls).trim();
    const confirmMsg = chosen === "cancel" ? `Cancel the override for ${key}? No task state changes.` : chosen === "deliver" ? `Submit ${key}'s verified work for merge?` : `Mark ${key} as passed without a passing attempt? The reason is recorded.`;
    if (!await this.deps.confirm(confirmMsg, "Override")) return;
    try {
      await this.deps.overrideTask(this.slug, ef.id, key, reason.trim(), chosen);
    } catch {
      return;
    }
    this.fresh = true;
    if (chosen === "deliver") {
      this.deps.notify(`The merge was queued for ${key}.`);
    } else if (chosen !== "cancel") {
      this.deps.notify(`Overrode ${key}`);
    }
    await this.refresh();
  }
  async abandon() {
    const ef = this.current;
    if (!ef || !await this.deps.confirm(`Abandon effort #${ef.id}? It ends the effort; its tasks and history stay for reference.`, "Abandon")) return;
    try {
      await this.deps.abandonEffort(this.slug, ef.id);
    } catch {
      return;
    }
    this.fresh = true;
    this.deps.notify("Effort abandoned");
    await this.refresh();
  }
  async reviewDrySpell(action) {
    const ef = this.current;
    const call = this.deps.reviewDrySpell ?? this.deps.reviewDrySpellEffort ?? this.deps.drySpell;
    if (!ef || !call) return;
    try {
      await call(this.slug, ef.id, action);
    } catch {
      return;
    }
    this.fresh = true;
    this.deps.notify(action === "continue" ? "Continuing with a weaker review" : "Holding for another family");
    await this.refresh();
  }
  /** saveEdit stores an edited task. An approved queue stays approved and a run goes on, so the edit needs no second approval. The form stays as it is. */
  async saveEdit(def) {
    const ef = this.current;
    if (!ef) return false;
    this.errors.clear();
    try {
      await this.deps.editTask(this.slug, ef.id, def.key, def, { quiet: true });
    } catch (err) {
      this.errors.show(err);
      return false;
    }
    this.deps.notify(`Saved ${def.key}`);
    return true;
  }
  editForm(d) {
    this.errors = new FormErrors();
    const title = textInput("title", d.title);
    const phase = textInput("phase", d.phase);
    const prompt = textArea("prompt", d.prompt, 6);
    const acceptance = textArea("acceptance", (d.acceptance ?? []).join("\n"), 3);
    const files = textArea("files_touched", (d.files_touched ?? []).join("\n"), 3);
    const deps = textInput("depends_on", (d.depends_on ?? []).join(", "));
    const split = (s15) => s15.split("\n").map((l) => l.trim()).filter((l) => l !== "");
    const e = this.errors;
    const read = () => ({
      key: d.key,
      title: title.value.trim(),
      phase: phase.value.trim(),
      prompt: prompt.value,
      acceptance: split(acceptance.value),
      files_touched: split(files.value),
      depends_on: deps.value.split(",").map((s15) => s15.trim()).filter((s15) => s15 !== "")
    });
    const auto = autosave({ snapshot: () => JSON.stringify(read()), save: () => this.saveEdit(read()) });
    const form = h(
      "div",
      { attrs: { "data-role": "edit-task" } },
      h("p", { class: "field-hint", text: "A saved change to an approved queue is approved with it, and a run carries on. Stages built on the old task are discarded." }),
      e.add("title", fieldRow("Title", title)).el,
      e.add("phase", fieldRow("Phase", phase)).el,
      e.add("prompt", fieldRow("Prompt", prompt)).el,
      e.add("acceptance", fieldRow("Acceptance criteria", acceptance, "One per line")).el,
      e.add("files_touched", fieldRow("Files touched", files, "One path per line")).el,
      e.add("depends_on", fieldRow("Depends on", deps, "Task keys, comma separated")).el,
      e.general,
      h(
        "div",
        { class: "row-actions" },
        auto.status,
        button("Done", () => void auto.flush().then(() => {
          this.editing = false;
          this.fresh = true;
          return this.refresh();
        }), { primary: true, field: "close-edit", icon: "approve" })
      )
    );
    auto.watch(form);
    return form;
  }
  actions(d) {
    const clean = checkbox("clean_worktree", false);
    const reason = textArea("override_reason", "", 2);
    this.errors = new FormErrors();
    this.reasonEl = reason;
    this.cleanEl = clean;
    this.actionEls = [];
    const opts = [["", "No action"], ["deliver", "Deliver"], ["skip", "Skip"], ["cancel", "Cancel"]];
    const makeSelect = (name) => {
      const el2 = selectInput(name, opts, "");
      this.actionEls.push(el2);
      el2.addEventListener("change", () => {
        for (const other of this.actionEls) if (other !== el2) other.value = el2.value;
      });
      return el2;
    };
    const primaryAction = makeSelect("override_action");
    const aliasAction = makeSelect("action");
    aliasAction.setAttribute("hidden", "");
    const reasonRow = this.errors.add("reason", fieldRow("Override reason", reason, "Recorded when you mark the task passed"));
    const actionRow = fieldRow("Override action", primaryAction, "Deliver, skip or cancel undelivered work with dependents");
    return h(
      "div",
      { class: "detail-section", attrs: { "data-panid": "actions" } },
      h("h4", { text: "Halted" }),
      h("span", { class: "inline-check" }, clean, "Clean worktree on retry"),
      button("Retry", () => void this.retry(d.key, clean.checked), { field: "retry", icon: "retry" }),
      button("Edit task", () => {
        this.editing = true;
        this.fresh = true;
        this.render();
      }, { field: "edit", icon: "edit" }),
      reasonRow.el,
      actionRow.el,
      aliasAction,
      button("Override as passed", () => void this.override(d.key, reason.value, primaryAction.value), { field: "override", icon: "approve", word: true }),
      button("Abandon effort", () => void this.abandon(), { field: "abandon", icon: "trash", word: true }),
      this.errors.general
    );
  }
  // ─── Detail pane ─────────────────────────────────────────────────────────
  attempt(a) {
    const verify = stageOf(a, "verify");
    const review = stageOf(a, "reviewer");
    const worker = stageOf(a, "worker");
    return h(
      "div",
      { class: "profile-card", attrs: { "data-attempt": a.n } },
      h(
        "div",
        { class: "row-actions" },
        h("strong", { text: `Attempt ${a.n}` }),
        a.kind === "repair" ? badge("repair", "warn") : null,
        chip(a.outcome || "running"),
        h("span", { class: "field-hint", text: `worker ${a.worker_model || "-"} \xB7 reviewer ${a.reviewer_model || "-"}` }),
        a.review_independence === "same_family" ? badge("reviewer is the worker's model family", "warn") : null,
        a.review_independence === "same_model" ? badge("reviewer is the worker's model", "warn") : null
      ),
      h("div", { class: "wizard-list" }, ...a.stages.map((s15) => h(
        "div",
        { class: "inline-row", attrs: { "data-stage": s15.id } },
        h("span", { text: `${s15.role} \xB7 ${s15.backend ? `${s15.backend}/${s15.model}` : "engine"} \xB7 ${s15.outcome || s15.state}` }),
        s15.relaxations?.length ? badge(`relaxed: ${s15.relaxations.join(", ")}`, "warn") : null,
        button("Output", () => this.stream.open(s15), { field: "open-stream", icon: "view" })
      ))),
      worker?.parsed ? block("Worker summary", h("p", { text: String(rec(worker.parsed).summary ?? "") })) : null,
      verify?.parsed ? block("VerifyReport", renderVerify(verify.parsed)) : null,
      review?.parsed ? block("Reviewer", renderReviewOut(review.parsed)) : null
    );
  }
  detailPane() {
    const d = this.detail;
    if (!d) return h("div", { class: "console-right", attrs: { "data-role": "detail-pane", hidden: true } });
    const cur = d.current;
    return h(
      "div",
      { class: "console-right", attrs: { "data-role": "detail-pane" } },
      h(
        "div",
        { class: "detail-body" },
        h(
          "div",
          { class: "detail-header" },
          h("h3", { text: `${d.key} \xB7 ${d.title}` }),
          chip(d.status),
          button("Close", () => {
            this.selected = "";
            this.detail = null;
            this.editing = false;
            this.fresh = true;
            this.render();
          }, { field: "close-detail", icon: "cancel" })
        ),
        h("div", { class: "detail-attempts", text: `Attempts: ${d.attempts}` }),
        d.waiting_reason ? block("Waiting", h("p", { text: d.waiting_reason, attrs: { "data-role": "waiting-reason" } })) : null,
        cur ? block(
          "Running now",
          h("p", { text: `${cur.role} \xB7 ${cur.backend}/${cur.model} \xB7 ${cur.state}` }),
          h("div", { class: "row-actions" }, button("Watch live", () => this.stream.open({
            id: cur.stage,
            role: cur.role,
            backend: cur.backend,
            model: cur.model,
            state: cur.state === "running" ? "running" : cur.state,
            outcome: "",
            raw_output: ""
          }), { field: "watch-live", icon: "view" }))
        ) : null,
        this.editing ? this.editForm(d) : null,
        d.halted && !this.editing ? this.actions(d) : null,
        block("Prompt", mono(d.prompt)),
        d.acceptance?.length ? block("Acceptance", bullets(d.acceptance ?? [])) : null,
        d.files_touched?.length ? block("Files touched", mono((d.files_touched ?? []).join("\n"))) : null,
        d.depends_on?.length ? block("Depends on", h("p", { text: (d.depends_on ?? []).join(", ") })) : null,
        block("Attempts", ...d.attempt_list.length ? d.attempt_list.map((a) => this.attempt(a)) : [h("p", { class: "field-hint", text: "No attempts yet." })]),
        d.resolutions?.length ? block(
          "Resolver",
          bullets(d.resolutions.map((r) => `${r.pending ? "advised" : "resolved"} by ${r.model ? `${r.model} on ${r.backend}` : "the engine"}: ${r.decision}: ${r.reason}${r.pending ? " (not applied yet)" : ""}`)),
          d.resolutions.some((r) => r.pending) && this.deps.applyResolution ? h("button", { text: "Apply the resolver's advice and retry", attrs: { type: "button", "data-role": "apply-resolution" }, on: { click: () => void this.applyAdvice(d.key) } }) : null
        ) : null,
        d.progress.length ? block("Progress log", bullets(d.progress)) : null
      )
    );
  }
  render() {
    if (!this.loaded) {
      replace(this.host, h("p", { class: "field-hint", text: "Loading board\u2026" }));
      return;
    }
    const ef = this.current;
    if (!ef) {
      replace(this.host, h("div", { class: "plan-empty" }, h("h3", { text: "No effort yet" }), h("p", { text: "Create an effort on the FRD tab; its tasks appear here once the queue is approved." })));
      return;
    }
    if (this.body.parentNode !== this.host) replace(this.host, this.header, this.body);
    const { pct: pct2, text } = progressText(counts(this.tasks));
    const typed = (this.reasonEl?.value ?? "") !== "" || this.cleanEl?.checked === true || this.actionEls.some((el2) => (el2.value ?? "") !== "");
    const detailKey = JSON.stringify(this.detail);
    const keep = !this.fresh && this.detailEl !== null && (this.editing || typed || detailKey === this.detailKey);
    if (!keep) {
      this.reasonEl = null;
      this.cleanEl = null;
      this.actionEls = [];
      this.detailEl = this.detailPane();
      replace(this.detailHost, this.detailEl);
      this.detailKey = detailKey;
    }
    this.fresh = false;
    const headerKey = JSON.stringify([this.efforts, ef.id, this.runState, this.stopReason, this.git, pct2, text, ef.review_dry_spell]);
    if (this.headerKey !== headerKey) {
      this.headerKey = headerKey;
      const bar = h("div", { class: "progress-bar-wrap" }, h("div", { class: "progress-bar", attrs: { style: `width: ${pct2}%` } }));
      const controls = buttonsFor(this.runState).map((b2) => button(b2.label, () => void this.control(b2.op), { primary: b2.primary, op: b2.op, icon: b2.icon, word: b2.word }));
      replace(
        this.header,
        effortBar(this.slug, this.efforts, ef, (id) => {
          this.current = this.efforts.find((e) => e.id === id);
          void this.load();
        }, { deps: this.yolo, onChanged: () => void this.refresh() }),
        h(
          "div",
          { class: "console-header" },
          h("span", { class: "pane-title", text: "Progress" }),
          bar,
          h("span", { class: "progress-pct", text }),
          chip(this.runState),
          ef.run_state !== this.runState && ef.run_state === "running" ? h("span", { class: "field-hint", text: "was running before restart", attrs: { "data-role": "was-running" } }) : null,
          ...controls
        ),
        ef.status === "complete" || ef.release ? mergeCard(ef, this.git, this.deps.copy) : null,
        ef.budget ? budgetBar(ef.budget) : null,
        effortCleanup(ef),
        ef.review_dry_spell ? h(
          "div",
          { class: "warn-box", attrs: { "data-role": "dry-spell" } },
          h(
            "div",
            { attrs: { "data-role": "review-dry-spell" } },
            h("p", { text: ef.review_dry_spell, attrs: { "data-role": "dry-spell-warning" } }),
            h(
              "div",
              { class: "row-actions" },
              button("Continue", () => void this.reviewDrySpell("continue"), { field: "dry-spell-continue", word: true, icon: "approve" }),
              button("Hold", () => void this.reviewDrySpell("hold"), { field: "dry-spell-hold", word: true, icon: "pause" })
            )
          )
        ) : null,
        this.runState === "stopped" && this.stopReason === "budget" ? h(
          "div",
          { class: "warn-box", attrs: { "data-role": "budget-stop" } },
          h("p", { text: "The run was stopped because the effort used up its budget. Nothing failed: raise the budget on the FRD tab and start the run again." })
        ) : null
      );
    }
    const taskKey = JSON.stringify([this.tasks, this.selected, !!ef.queue]);
    if (this.taskKey !== taskKey) {
      this.taskKey = taskKey;
      replace(
        this.left,
        h("h3", { class: "pane-title", text: "Tasks" }),
        this.tasks.length === 0 ? h("p", { class: "field-hint", text: ef.queue ? "The queue has no tasks." : "No queue yet: plan, compile and approve the queue first." }) : h("ul", { class: "task-list" }, ...this.tasks.map((t) => h(
          "li",
          { class: `task-item status-${statusKey(t.status)}` + (t.key === this.selected ? " selected" : ""), attrs: { "data-task": t.key }, on: {
            click: () => void this.select(t.key)
          } },
          h("div", { class: "task-item-title", text: t.title }),
          h("div", { class: "task-item-meta" }, chip(t.status), h("span", { text: `${t.key} \xB7 attempts ${t.attempts}` })),
          t.waiting_reason ? h("div", { class: "task-item-meta", text: t.waiting_reason }) : null,
          t.current ? h("div", { class: "task-item-meta", text: `${t.current.role} \xB7 ${t.current.backend}/${t.current.model}` }) : null
        )))
      );
    }
  }
};
function mountBoard(host, slug) {
  const panel = document.getElementById("stream-panel");
  if (!panel) throw new Error("board: #stream-panel is missing from the page");
  return withPeerVisibility(host, (local) => new Board(local, panel, slug, defaultBoardDeps(), defaultStreamDeps()).mount(), slug);
}

// web/agentflow/js/history.ts
import { showToast as showToast8 } from "/shared/dist/shared.mjs";
var defaultHistoryDeps = () => ({
  efforts: api.efforts,
  importFRD: api.importFRD,
  readFile: (f) => f.text(),
  notify: (m) => void showToast8(m, "success")
});
var when = (ms2) => ms2 ? new Date(ms2).toLocaleString() : "";
function link(label, href, name) {
  return h("a", { class: "ui-modal-btn", text: label, attrs: { href, download: "", "data-export": name } });
}
var History = class {
  constructor(host, slug, deps, yolo) {
    this.host = host;
    this.slug = slug;
    this.deps = deps;
    this.yolo = yolo;
    this.efforts = [];
    this.loaded = false;
    this.errors = new FormErrors();
    this.fileInput = h("input", { attrs: { type: "file", accept: ".json,application/json", name: "frd_file", "data-field": "frd_file" } });
    this.off = null;
    this.stopPoll = null;
  }
  mount() {
    this.off = subscribe((ev) => {
      const mine = "project" in ev && ev.project === this.slug;
      if (ev.type === "state.changed" || mine && (ev.type === "effort.update" || ev.type === "project.update")) void this.load();
    });
    this.stopPoll = startPoll(() => this.efforts.some((e) => isTransient(e.status)), () => this.load());
    void this.load();
    return () => {
      this.off?.();
      this.off = null;
      this.stopPoll?.();
      this.stopPoll = null;
    };
  }
  async load() {
    try {
      const efforts = await this.deps.efforts(this.slug);
      if (this.loaded && JSON.stringify(efforts) === JSON.stringify(this.efforts)) return;
      this.efforts = efforts;
    } catch {
      if (!this.loaded) return;
    }
    this.loaded = true;
    this.render();
  }
  /** importFile posts the chosen FRD JSON; the server validates it and names a bad field. */
  async importFile() {
    this.errors.clear();
    const file = this.fileInput.files?.[0];
    if (!file) {
      this.errors.show(new Error("Choose a JSON file first"));
      return;
    }
    try {
      const text = await this.deps.readFile(file);
      const ef = await this.deps.importFRD(this.slug, text, { quiet: true });
      rememberEffort(this.slug, ef.id);
    } catch (err) {
      this.errors.show(err);
      return;
    }
    this.deps.notify("FRD imported as a new effort");
    await this.load();
  }
  row(e) {
    return h(
      "li",
      { class: "profile-card", attrs: { "data-effort": e.id } },
      h(
        "div",
        { class: "profile-header" },
        h("span", { class: "row-actions" }, h("strong", { text: `#${e.id} ${e.title}` }), chip(e.status), e.yolo ? yoloBadge() : null),
        h("span", { class: "field-hint", text: when(e.created) })
      ),
      h("div", { class: "task-item-meta", text: `FRD ${e.frd.latest ? `revision ${e.frd.latest}${e.frd.approved ? ` (approved ${e.frd.approved})` : ""}` : "none"} \xB7 plan ${e.plan.latest ? `revision ${e.plan.latest}${e.plan.approved ? ` (approved ${e.plan.approved})` : ""}` : "none"} \xB7 queue ${e.queue ? `revision ${e.queue.revision} ${e.queue.status}` : "none"}` }),
      h(
        "div",
        { class: "row-actions" },
        link("Effort JSON", exportURL(e.id, "json"), "effort-json"),
        link("Effort Markdown", exportURL(e.id, "md"), "effort-md"),
        e.frd.latest ? link("FRD JSON", exportURL(e.id, "json", "frd"), "frd-json") : null,
        e.frd.latest ? link("FRD Markdown", exportURL(e.id, "md", "frd"), "frd-md") : null,
        e.plan.latest ? link("Plan JSON", exportURL(e.id, "json", "plan"), "plan-json") : null,
        e.plan.latest ? link("Plan Markdown", exportURL(e.id, "md", "plan"), "plan-md") : null
      ),
      yoloControl(this.slug, e, this.yolo, () => void this.load())
    );
  }
  render() {
    if (!this.loaded) {
      replace(this.host, h("p", { class: "field-hint", text: "Loading efforts\u2026" }));
      return;
    }
    this.errors = new FormErrors();
    const fileRow = this.errors.add("body", fieldRow("FRD file", this.fileInput, "A JSON FRD, for example one exported from here; it becomes a new effort at revision 1"));
    this.errors.add("frd", fileRow);
    replace(
      this.host,
      h(
        "div",
        { class: "settings-host" },
        section(
          "Efforts",
          this.efforts.length ? h("ul", { class: "profile-list", attrs: { "data-role": "history-list" } }, ...[...this.efforts].reverse().map((e) => this.row(e))) : h("p", { class: "field-hint", text: "No efforts yet." })
        ),
        section(
          "Import an FRD",
          fileRow.el,
          this.errors.general,
          h("div", { class: "settings-actions" }, button("Import FRD", () => void this.importFile(), { primary: true, field: "import-frd", icon: "import" }))
        )
      )
    );
  }
};
function mountHistory(host, slug) {
  return new History(host, slug, defaultHistoryDeps(), defaultYoloDeps()).mount();
}

// web/agentflow/js/frd-editor.ts
import { alertDialog as alertDialog2, showToast as showToast9 } from "/shared/dist/shared.mjs";
var defaultFrdDeps = () => ({
  efforts: api.efforts,
  createEffort: api.createEffort,
  patchEffort: api.patchEffort,
  frd: api.frd,
  putFRD: api.putFRD,
  frdRevisions: api.frdRevisions,
  frdRevision: api.frdRevision,
  approveFRD: api.approveFRD,
  draftFRD: api.draftFRD,
  draftState: api.draftState,
  definitionOfDone: api.definitionOfDone,
  frdSize: api.frdSize,
  splitFRD: api.splitFRD,
  frdParts: api.frdParts,
  startPart: api.startPart,
  notify: (m) => void showToast9(m, "success")
});
var PRIORITIES = [["", "(none)"], ["must", "must"], ["should", "should"], ["could", "could"], ["wont", "won't"]];
var lines = (s15) => s15.split("\n").map((l) => l.trim()).filter((l) => l !== "");
var commaList = (s15) => s15.split(",").map((l) => l.trim()).filter((l) => l !== "");
var when2 = (ms2) => ms2 ? new Date(ms2).toLocaleString() : "";
function blankFRD(slug, effort) {
  return {
    id: `FRD-${slug}-${effort.id}`.toUpperCase(),
    title: effort.title,
    objective: "",
    requirements: [{ id: "", priority: "must", description: "" }],
    acceptance_criteria: []
  };
}
var FrdForm = class {
  constructor(base, onChange) {
    this.base = base;
    this.errors = new FormErrors();
    this.f = {
      id: textInput("id", base.id ?? "", { readOnly: true }),
      title: textInput("title", base.title ?? ""),
      status: textInput("status", base.status ?? "", { readOnly: true }),
      objective: textArea("objective", base.objective ?? "", 3),
      context: textArea("context", base.context ?? "", 3),
      constraints: textArea("constraints", (base.constraints ?? []).join("\n"), 3),
      toolchains: textInput("toolchains", (base.toolchains ?? []).join(", "), { placeholder: "dotnet" }),
      out_of_scope: textArea("out_of_scope", (base.out_of_scope ?? []).join("\n"), 3)
    };
    for (const c of Object.values(this.f)) c.addEventListener("input", onChange);
    this.groups = new RowsEditor((g) => {
      const id = textInput("group_id", g.id, { placeholder: "id" });
      const title = textInput("group_title", g.title, { placeholder: "title" });
      const summary = textInput("group_summary", g.summary ?? "", { placeholder: "summary" });
      return { el: h("div", { class: "row-actions" }, id, title, summary), read: () => ({ id: id.value.trim(), title: title.value.trim(), summary: summary.value.trim() || void 0 }) };
    }, base.groups ?? [], () => ({ id: "", title: "" }), "Add group", onChange);
    this.reqs = new RowsEditor((r) => {
      const group = textInput("req_group", r.group ?? "", { placeholder: "group" });
      const prio = selectInput("req_priority", PRIORITIES, r.priority ?? "");
      const desc = textArea("req_description", r.description, 2);
      return {
        el: h("div", { class: "wizard-field" }, h("div", { class: "row-actions" }, group, prio), desc),
        read: () => ({ ...r, group: group.value.trim() || void 0, priority: prio.value || void 0, description: desc.value.trim() })
      };
    }, base.requirements ?? [], () => ({ id: "", description: "" }), "Add requirement", onChange);
    this.acs = new RowsEditor((a) => {
      const crit = textArea("ac_criterion", a.criterion, 2);
      return { el: h("div", { class: "wizard-field" }, crit), read: () => ({ ...a, criterion: crit.value.trim() }) };
    }, base.acceptance_criteria ?? [], () => ({ id: "", criterion: "" }), "Add acceptance criterion", onChange);
    this.decisions = new RowsEditor((d) => {
      const id = textInput("decision_id", d.id, { placeholder: "id" });
      const dec = textInput("decision_text", d.decision, { placeholder: "decision" });
      const why = textInput("decision_rationale", d.rationale ?? "", { placeholder: "rationale" });
      return { el: h("div", { class: "row-actions" }, id, dec, why), read: () => ({ id: id.value.trim(), decision: dec.value.trim(), rationale: why.value.trim() || void 0 }) };
    }, base.decisions ?? [], () => ({ id: "", decision: "" }), "Add decision", onChange);
    const e = this.errors;
    const verbatim = ["state_model", "findings", "planning_spikes"].filter((k) => base[k] !== void 0);
    this.el = h(
      "div",
      { class: "detail-body", attrs: { "data-role": "frd-form" } },
      h(
        "div",
        { class: "profile-fields" },
        e.add("id", fieldRow("ID", this.f.id)).el,
        e.add("title", fieldRow("Title", this.f.title)).el,
        e.add("status", fieldRow("Status", this.f.status)).el
      ),
      e.add("objective", fieldRow("Objective", this.f.objective)).el,
      e.add("context", fieldRow("Context", this.f.context)).el,
      e.add("constraints", fieldRow("Constraints", this.f.constraints, "One per line")).el,
      e.add("toolchains", fieldRow("Toolchains", this.f.toolchains, "Comma-separated, for example dotnet")).el,
      e.add("groups", fieldRow("Groups", this.groups.el)).el,
      e.add("requirements", fieldRow("Requirements", this.reqs.el)).el,
      e.add("acceptance_criteria", fieldRow("Acceptance criteria", this.acs.el)).el,
      e.add("decisions", fieldRow("Decisions", this.decisions.el)).el,
      e.add("out_of_scope", fieldRow("Out of scope", this.f.out_of_scope, "One per line")).el,
      verbatim.length ? h("p", { class: "field-hint", text: `Kept as they are: ${verbatim.join(", ")}` }) : null,
      e.general
    );
  }
  /** read assembles the FRD: the loaded document with the edited fields replaced. */
  read() {
    const v2 = (k) => this.f[k].value.trim();
    const some = (a) => a.length ? a : void 0;
    const requirements = this.reqs.read().filter((r) => r.id || r.description);
    const ids = new Set(requirements.map((r) => r.id));
    const acs = this.acs.read().filter((a) => a.id || a.criterion).map((a) => a.requirements ? { ...a, requirements: a.requirements.filter((id) => ids.has(id)) } : a);
    return {
      ...this.base,
      id: v2("id"),
      title: v2("title"),
      status: v2("status") || void 0,
      objective: v2("objective"),
      context: v2("context") || void 0,
      constraints: some(lines(this.f.constraints.value)),
      toolchains: some(commaList(this.f.toolchains.value)),
      groups: some(this.groups.read().filter((g) => g.id || g.title)),
      requirements,
      acceptance_criteria: acs,
      decisions: some(this.decisions.read().filter((d) => d.id || d.decision)),
      out_of_scope: some(lines(this.f.out_of_scope.value))
    };
  }
};
var FrdEditor = class {
  constructor(host, slug, deps) {
    this.host = host;
    this.slug = slug;
    this.deps = deps;
    this.efforts = [];
    this.revisions = [];
    this.latest = null;
    this.viewing = null;
    this.form = null;
    this.dirty = false;
    this.loaded = false;
    this.off = null;
    this.createErrors = new FormErrors();
    this.stopPoll = null;
    // Review mode shows the FRD as a card; editing swaps in the structured editor.
    this.editing = false;
    this.desc = "";
    /** The description last sent for drafting; it is cleared from the box when the draft finishes unchanged. */
    this.sentDesc = "";
    /** The describe box lives across renders so a refresh never rebuilds it under the cursor. */
    this.box = null;
    this.draftBtn = null;
    this.root = null;
    this.top = h("div", {});
    this.slot = h("div", {});
    this.slotDyn = h("div", {});
    this.slotFor = 0;
    this.bottom = h("div", {});
    this.draft = null;
    this.draftError = "";
    this.dod = null;
    this.size = null;
    this.parts = [];
    this.partErrors = /* @__PURE__ */ new Map();
    this.splitError = "";
    this.disposed = false;
    this.docRequest = 0;
    this.lastDocSnapshot = "";
    this.ticker = null;
    this.clocks = [];
    this.auto = null;
    this.revHost = h("div");
    this.hintEl = null;
  }
  mount() {
    this.off = subscribe((ev) => {
      const mine = "project" in ev && ev.project === this.slug;
      if (!this.editing && !this.dirty && (ev.type === "state.changed" || mine && (ev.type === "effort.update" || ev.type === "project.update"))) void this.load(true);
    });
    this.stopPoll = startPoll(() => !this.editing && !this.dirty && (isTransient(this.current?.status) || this.draft?.state === "running"), () => this.load(true));
    void this.load();
    return () => {
      this.disposed = true;
      if (this.ticker) clearInterval(this.ticker);
      this.ticker = null;
      this.off?.();
      this.off = null;
      this.stopPoll?.();
      this.stopPoll = null;
    };
  }
  async load(background = false) {
    try {
      const efforts = await this.deps.efforts(this.slug);
      if (this.disposed || background && (this.editing || this.dirty)) return;
      this.efforts = efforts;
    } catch {
      if (!this.loaded) return;
    }
    this.loaded = true;
    this.current = chooseEffort(this.slug, this.efforts);
    await this.loadDoc(background);
  }
  async loadDoc(background = false) {
    const request = ++this.docRequest;
    const ef = this.current;
    if (ef) {
      let latest = null;
      let revisions = [];
      try {
        latest = await this.deps.frd(this.slug, ef.id, { quiet: true });
        revisions = await this.deps.frdRevisions(this.slug, ef.id);
      } catch (err) {
        if (!(err instanceof ApiError && err.status === 404)) void alertDialog2(err instanceof Error ? err.message : String(err));
      }
      const q2 = { quiet: true };
      const none = () => null;
      const [draft, dod, size2, parts] = await Promise.all([
        this.deps.draftState(this.slug, ef.id, q2).catch(none),
        this.deps.definitionOfDone(this.slug, q2).catch(none),
        latest ? this.deps.frdSize(this.slug, ef.id, q2).catch(none) : null,
        this.deps.frdParts(this.slug, ef.id, q2).catch(none)
      ]);
      if (this.disposed || request !== this.docRequest || background && (this.dirty || this.editing)) return;
      const snapshot = JSON.stringify([this.efforts, ef.id, latest, revisions, draft, dod, size2, parts]);
      if (background && snapshot === this.lastDocSnapshot) return;
      this.lastDocSnapshot = snapshot;
      this.latest = latest;
      this.revisions = revisions;
      if (!background) this.viewing = null;
      this.dirty = false;
      if (this.draft?.state === "running" && draft?.state === "idle" && this.draft.purpose !== "split" && this.draft.purpose !== "polish" && this.desc.trim() === this.sentDesc) this.desc = "";
      this.draft = draft;
      this.draftError = "";
      this.dod = dod;
      this.size = size2;
      this.parts = parts ?? [];
      this.form = new FrdForm(this.latest?.json ?? blankFRD(this.slug, ef), () => {
        this.dirty = true;
        this.auto?.touch();
      });
      this.armAuto();
    } else {
      if (background && this.lastDocSnapshot === "empty") return;
      this.lastDocSnapshot = "empty";
      this.latest = this.viewing = null;
      this.revisions = [];
      this.dirty = false;
      this.form = null;
      this.auto?.stop();
    }
    if (!this.latest) this.editing = false;
    this.render();
  }
  async startDraft(polish) {
    const ef = this.current;
    const description = polish ? "" : this.desc.trim();
    if (!ef || !polish && description === "") return;
    this.draftError = "";
    try {
      await this.deps.draftFRD(this.slug, ef.id, description, polish, { quiet: true });
    } catch (err) {
      this.draftError = err instanceof Error ? err.message : String(err);
      this.render();
      return;
    }
    this.sentDesc = description;
    this.draft = { state: "running", purpose: polish ? "polish" : "draft", started: Date.now() };
    this.render();
  }
  async split() {
    const ef = this.current;
    if (!ef) return;
    this.splitError = "";
    try {
      await this.deps.splitFRD(this.slug, ef.id, { quiet: true });
    } catch (err) {
      this.splitError = err instanceof Error ? err.message : String(err);
      this.render();
      return;
    }
    this.draft = { state: "running", purpose: "split", started: Date.now() };
    this.render();
  }
  async startPart(n) {
    const ef = this.current;
    if (!ef || this.efforts.some((e) => !isFinished(e))) return;
    this.partErrors.delete(n);
    try {
      const started = await this.deps.startPart(this.slug, ef.id, n, { quiet: true });
      if (started?.id) rememberEffort(this.slug, started.id);
    } catch (err) {
      this.partErrors.set(n, err instanceof Error ? err.message : String(err));
      this.render();
      return;
    }
    this.deps.notify(`Started part ${n}`);
    await this.load();
  }
  async create(title, deliberate, tokens, minutes) {
    this.createErrors.clear();
    try {
      const ef = await this.deps.createEffort(this.slug, title.trim(), deliberate, { quiet: true }, {
        budget_tokens: Math.max(0, Math.round(Number(tokens) || 0)),
        budget_seconds: Math.max(0, Math.round((Number(minutes) || 0) * 60))
      });
      rememberEffort(this.slug, ef.id);
    } catch (err) {
      this.createErrors.show(err);
      return;
    }
    this.deps.notify("Effort created");
    await this.load();
  }
  /** armAuto starts watching the form that was just built; a pause after a change stores a new revision. */
  armAuto(startDirty = false) {
    this.auto?.stop();
    this.auto = autosave({ snapshot: () => JSON.stringify(this.form?.read() ?? null), save: () => this.save(), startDirty });
    if (this.form) this.auto.watch(this.form.el);
    if (startDirty) this.auto.touch();
  }
  /** save stores the form as a new revision and stays in the editor, so typing is not interrupted. */
  async save() {
    const ef = this.current;
    if (!ef || !this.form) return false;
    this.form.errors.clear();
    try {
      const saved = await this.deps.putFRD(this.slug, ef.id, this.form.read(), { quiet: true });
      this.latest = { ...this.latest ?? { created_by: "", created: 0, approved: false }, ...saved };
      this.revisions = await this.deps.frdRevisions(this.slug, ef.id);
    } catch (err) {
      this.form.errors.show(err);
      return false;
    }
    this.dirty = false;
    replace(this.revHost, this.revisionList());
    if (this.hintEl) this.hintEl.textContent = `Latest revision ${this.latest?.revision ?? ""}; not approved`;
    return true;
  }
  /** closeEditor saves a pending change, then shows the saved revision for review and approval. */
  async closeEditor() {
    await this.auto?.flush();
    this.editing = false;
    await this.loadDoc();
  }
  async approve() {
    const ef = this.current;
    if (!ef || !this.latest) return;
    try {
      await this.deps.approveFRD(this.slug, ef.id, this.latest.revision);
    } catch {
      return;
    }
    this.deps.notify(`Approved revision ${this.latest.revision}`);
    await this.load();
  }
  async view(n) {
    const ef = this.current;
    if (!ef) return;
    try {
      this.viewing = await this.deps.frdRevision(this.slug, ef.id, n);
    } catch {
      return;
    }
    this.render();
  }
  loadIntoEditor(doc) {
    this.form = new FrdForm(doc, () => {
      this.dirty = true;
      this.auto?.touch();
    });
    this.armAuto(true);
    this.dirty = true;
    this.editing = true;
    this.viewing = null;
    this.render();
  }
  newEffortForm() {
    const title = textInput("effort_title", "", { placeholder: "What this effort delivers" });
    const deliberate = checkbox("deliberate", false);
    const tokens = textInput("budget_tokens", "", { type: "number", placeholder: "no limit" });
    const minutes = textInput("budget_minutes", "", { type: "number", placeholder: "no limit" });
    this.createErrors = new FormErrors();
    return section(
      "New effort",
      this.createErrors.add("title", fieldRow("Title", title)).el,
      fieldRow("Deliberate planning", deliberate, "Adds a pre-mortem and test plan to the planner prompt; after the FRD is written you are told when it mentions auth, migration or personal data").el,
      this.createErrors.add("budget_tokens", fieldRow("Token budget", tokens, "Optional; blank is no limit")).el,
      this.createErrors.add("budget_seconds", fieldRow("Time budget (minutes)", minutes, "Optional; blank is no limit")).el,
      this.createErrors.general,
      h("div", { class: "settings-actions" }, button("Create effort", () => void this.create(title.value, deliberate.checked, tokens.value, minutes.value), { primary: true, field: "create-effort", icon: "add", word: true }))
    );
  }
  list() {
    return h("ul", { class: "task-list", attrs: { "data-role": "frd-list" } }, ...this.efforts.map((e) => h(
      "li",
      { class: "task-item" + (e.id === this.current?.id ? " selected" : ""), attrs: { "data-effort": e.id }, on: {
        click: () => {
          rememberEffort(this.slug, e.id);
          this.current = e;
          void this.loadDoc();
        }
      } },
      h("div", { class: "task-item-title", text: e.title }),
      h(
        "div",
        { class: "task-item-meta" },
        chip(e.status),
        h("span", { text: e.frd.latest ? `FRD revision ${e.frd.latest}${e.frd.approved ? `, approved ${e.frd.approved}` : ", not approved"}` : "no FRD yet" })
      )
    )));
  }
  revisionList() {
    const rows = this.revisions.map((r) => h(
      "div",
      { class: "inline-row", attrs: { "data-revision": r.revision } },
      h("span", { text: `Revision ${r.revision} \xB7 ${r.created_by} \xB7 ${when2(r.created)}` }),
      r.approved ? badge("approved", "ok") : null,
      button("View", () => void this.view(r.revision), { field: "view-revision", icon: "view" })
    ));
    const viewing = this.viewing;
    return section(
      "Revisions",
      rows.length ? h("div", { class: "wizard-list" }, ...rows) : h("p", { class: "field-hint", text: "No revisions yet." }),
      viewing ? h(
        "div",
        { class: "detail-section", attrs: { "data-role": "revision-view" } },
        h("h4", { text: `Revision ${viewing.revision}${viewing.approved ? " (approved)" : ""}` }),
        h("pre", { class: "detail-mono", text: JSON.stringify(viewing.json, null, 2) }),
        h(
          "div",
          { class: "row-actions" },
          button("Load into editor", () => viewing.json && this.loadIntoEditor(viewing.json), { field: "load-revision", icon: "import", word: true }),
          button("Close", () => {
            this.viewing = null;
            this.render();
          }, { field: "close-revision", icon: "cancel" })
        )
      ) : null
    );
  }
  /** strip is the progress strip of a running draft or split: label, elapsed time and an animated bar. */
  strip(label, since) {
    const elapsed = h("span", { class: "field-hint", text: since > 0 ? elapsedText(Date.now() - since) : "", attrs: { "data-role": "elapsed" } });
    this.clocks.push({ el: elapsed, since });
    return h(
      "div",
      { class: "progress-strip", attrs: { "data-role": "progress-strip", role: "status" } },
      h("div", { class: "row-actions" }, h("strong", { text: label }), elapsed),
      h("div", { class: "progress-bar-wrap" }, h("div", { class: "progress-bar progress-indeterminate" }))
    );
  }
  /** syncTicker keeps one timer alive while any strip is on screen. */
  syncTicker() {
    if (this.clocks.length === 0 || this.disposed) {
      if (this.ticker) clearInterval(this.ticker);
      this.ticker = null;
      return;
    }
    if (!this.ticker) {
      this.ticker = setInterval(() => {
        for (const c of this.clocks) if (c.since > 0) c.el.textContent = elapsedText(Date.now() - c.since);
      }, 1e3);
    }
  }
  /** stripLabel names what the server is running, from the draft state's purpose. */
  stripLabel() {
    const p = this.draft?.purpose;
    return p === "split" ? "Splitting the FRD" : p === "polish" ? "Tidying the FRD" : "Drafting the FRD";
  }
  /** describeBody is the part of the describe section that changes: the strip, the error and the buttons. */
  describeBody() {
    const running = this.draft?.state === "running";
    const mine = this.draft?.purpose !== "split";
    const draftBtn = button("Draft the FRD", () => void this.startDraft(false), { primary: true, field: "draft-frd", icon: "sparkle" });
    this.draftBtn = draftBtn;
    if (this.desc.trim() === "") draftBtn.className += " af-disabled";
    const error = this.draftError || (this.draft?.state === "failed" && mine ? this.draft.error ?? "The draft failed" : "");
    return [
      running && mine ? this.strip(this.stripLabel(), this.draft?.started ?? 0) : null,
      error ? h("div", { class: "field-error", attrs: { role: "alert", "data-role": "draft-error" }, text: error }) : null,
      running ? null : h(
        "div",
        { class: "settings-actions" },
        this.latest ? null : button("Write it by hand", () => {
          this.editing = true;
          this.render();
        }, { field: "edit-frd", icon: "edit" }),
        draftBtn
      )
    ];
  }
  bullets(title, items) {
    return items.length ? h("div", { class: "plan-section" }, h("h4", { text: title }), h("ul", {}, ...items.map((t) => h("li", { text: t })))) : null;
  }
  /** reviewCard shows the latest FRD as a document: title, objective, requirements and criteria as plain lists. */
  reviewCard(doc, approvedRev, canApprove) {
    const rev = this.latest?.revision ?? 0;
    const running = this.draft?.state === "running";
    const open = this.current?.status === "draft" && !running;
    return h(
      "div",
      { class: "settings-section", attrs: { "data-role": "frd-review" } },
      h(
        "div",
        { class: "row-actions" },
        h("h3", { text: doc.title }),
        h("span", { class: "field-hint", text: `rev ${rev}` }),
        approvedRev === rev ? badge("approved", "ok") : badge(approvedRev ? `rev ${approvedRev} approved` : "not approved", "warn")
      ),
      doc.objective ? h("p", { text: doc.objective }) : null,
      this.bullets("Requirements", (doc.requirements ?? []).map((r) => (r.priority ? `${r.priority}: ` : "") + r.description)),
      this.bullets("Acceptance criteria", (doc.acceptance_criteria ?? []).map((a) => a.criterion)),
      this.bullets("Out of scope", doc.out_of_scope ?? []),
      running ? null : h(
        "div",
        { class: "settings-actions" },
        open ? button("Tidy the text", () => void this.startDraft(true), { field: "polish-frd", icon: "sparkle" }) : null,
        open ? button("Edit", () => {
          this.editing = true;
          this.render();
        }, { field: "edit-frd", icon: "edit" }) : null,
        canApprove ? button(`Approve revision ${rev}`, () => void this.approve(), { primary: true, field: "approve-frd", icon: "approve" }) : null
      )
    );
  }
  dodSection() {
    const items = this.dod?.items ?? [];
    if (items.length === 0) return null;
    return h(
      "div",
      { class: "detail-section", attrs: { "data-role": "definition-of-done" } },
      h("h4", { text: "Definition of done", attrs: { title: "Applies to every task, so it need not be written as acceptance criteria" } }),
      h("ul", { class: "field-hint" }, ...items.map((t) => h("li", { text: t })))
    );
  }
  /** sizeRow is the FRD's token count against the smallest planning context, with the split offer when it is over. */
  sizeRow() {
    const z2 = this.size;
    if (!z2 || !(z2.budget_tokens > 0) || typeof z2.over !== "boolean") {
      return h(
        "div",
        { class: "console-header", attrs: { "data-role": "size-unknown" } },
        h("span", { class: "field-hint", attrs: { title: "Set context sizes in Backends", "aria-label": "Set context sizes in Backends" } }, icon("gauge"))
      );
    }
    const pct2 = Math.min(100, Math.round(z2.frd_tokens / z2.budget_tokens * 100));
    const unknown = z2.unknown_models ?? [];
    const unknownTip = `Context size unknown for: ${unknown.map((m) => `${m.backend}/${m.model}`).join(", ")}`;
    return h(
      "div",
      { class: "console-header", attrs: { "data-role": "size" } },
      h("span", { class: "field-hint", attrs: { title: "Size of the FRD against what the smallest planning model can read", "aria-label": "Size of the FRD against what the smallest planning model can read" } }, icon("gauge")),
      unknown.length ? h("span", { class: "field-hint", attrs: { "data-role": "unknown-models", title: unknownTip, "aria-label": unknownTip } }, icon("warn")) : null,
      h("div", { class: "progress-bar-wrap" }, h("div", { class: "progress-bar" + (z2.over ? " progress-over" : ""), attrs: { style: `width: ${pct2}%` } })),
      h("span", { class: z2.over ? "progress-pct field-error" : "progress-pct", text: `${formatTokens(z2.frd_tokens)} / ${formatTokens(z2.budget_tokens)} tokens`, attrs: { title: z2.advice, "aria-label": z2.advice } }),
      z2.over && this.draft?.state !== "running" ? button("Split into smaller parts", () => void this.split(), { field: "split-frd", icon: "split" }) : null
    );
  }
  partsList() {
    if (this.parts.length === 0) return null;
    const busy = this.efforts.find((e) => !isFinished(e));
    return h("div", { class: "wizard-list", attrs: { "data-role": "frd-parts" } }, ...this.parts.map((p) => {
      const started = p.started_effort > 0;
      const pending = !started && p.n > 1;
      const start = pending ? button("Start this part", () => void this.startPart(p.n), { field: "start-part", icon: "start" }) : null;
      if (start && busy) {
        start.className += " af-disabled";
        start.setAttribute("aria-disabled", "true");
        start.setAttribute("title", `Finish or abandon #${busy.id} first`);
      }
      return h(
        "div",
        { class: "wizard-field", attrs: { "data-part": p.n } },
        h(
          "div",
          { class: "inline-row" },
          h("strong", { text: `${p.n}. ${p.title}` }),
          badge(`${formatTokens(p.tokens)} tokens`, "muted"),
          started ? badge("started", "ok") : null,
          start
        ),
        p.summary ? h("p", { class: "field-hint", text: p.summary }) : null,
        this.partErrors.get(p.n) ? h("div", { class: "field-error", attrs: { role: "alert" }, text: this.partErrors.get(p.n) }) : null
      );
    }));
  }
  /** renderDescribe keeps the describe box element across renders (so typing is never lost) and refreshes everything around it. */
  renderDescribe(ef) {
    if (!ef) {
      replace(this.slot);
      this.slotFor = 0;
      return;
    }
    if (!this.box) {
      this.box = textArea("description", this.desc, 4);
      this.box.setAttribute("placeholder", "What do you want?");
      this.box.addEventListener("input", () => {
        this.desc = this.box.value;
        const b2 = this.draftBtn;
        if (b2) b2.className = b2.className.replace(" af-disabled", "") + (this.desc.trim() === "" ? " af-disabled" : "");
      });
    }
    if (this.box.value !== this.desc) this.box.value = this.desc;
    replace(this.slotDyn, ...this.describeBody());
    if (this.slotFor !== ef.id || this.slot.firstChild === null) {
      replace(this.slot, section(`FRD for #${ef.id}`, this.box, this.slotDyn));
      this.slotFor = ef.id;
    }
  }
  render() {
    if (this.disposed) return;
    if (!this.loaded) {
      this.root = null;
      replace(this.host, h("p", { class: "field-hint", text: "Loading efforts\u2026" }));
      return;
    }
    this.clocks = [];
    const ef = this.current;
    const approvedRev = this.revisions.find((r) => r.approved)?.revision;
    const canApprove = !!ef && !!this.latest && this.latest.revision !== approvedRev && !this.dirty && !isFinished(ef);
    const editor = ef && this.form ? section(
      `FRD for #${ef.id}`,
      h(
        "div",
        { class: "row-actions" },
        this.hintEl = h("span", { class: "field-hint", text: this.latest ? `Latest revision ${this.latest.revision}${approvedRev ? `; revision ${approvedRev} approved` : "; not approved"}` : "Not saved yet" })
      ),
      this.form.el,
      h(
        "div",
        { class: "settings-actions" },
        this.auto?.status ?? null,
        button("Done", () => void this.closeEditor(), { primary: true, field: "close-editor", icon: "approve" })
      )
    ) : null;
    const splitError = this.splitError || (this.draft?.state === "failed" && this.draft.purpose === "split" ? this.draft.error ?? "The split failed" : "");
    const review = ef && !this.editing && this.latest?.json ? [
      this.reviewCard(this.latest.json, approvedRev, canApprove),
      this.dodSection(),
      this.draft?.state === "running" && this.draft.purpose === "split" ? this.strip(this.stripLabel(), this.draft.started ?? 0) : this.sizeRow(),
      splitError ? h("div", { class: "field-error", attrs: { role: "alert", "data-role": "split-error" }, text: splitError }) : null,
      this.partsList()
    ] : [];
    const active2 = this.efforts.find((e) => !isFinished(e));
    const bar = this.efforts.length ? effortBar(this.slug, this.efforts, ef, (id) => {
      this.current = this.efforts.find((e) => e.id === id);
      void this.loadDoc();
    }) : null;
    if (bar && active2) {
      bar.appendChild(h("button", {
        class: "ui-modal-btn af-disabled",
        text: "+",
        attrs: {
          type: "button",
          "data-action": "new-effort",
          "aria-disabled": "true",
          "aria-label": "New effort",
          title: `New effort is unavailable: a project has one active effort at a time. Finish or abandon #${active2.id} (${active2.status.replace(/_/g, " ")}) first.`
        }
      }));
    }
    const showDescribe = !!ef && !this.editing && ef.status === "draft";
    replace(
      this.top,
      bar,
      active2 ? null : this.efforts.length ? null : h("div", { class: "plan-empty" }, h("h3", { text: "No efforts yet" }), h("p", { text: "An effort is one FRD, plan and queue. Create the first one below." })),
      active2 ? null : this.newEffortForm()
    );
    this.renderDescribe(showDescribe ? ef : void 0);
    replace(
      this.bottom,
      ...review,
      this.editing ? editor : null,
      ef && !isFinished(ef) ? effortSettings(ef, this.form ? JSON.stringify(this.form.read()) : "", this.deps, () => void this.load()) : null,
      ef ? (replace(this.revHost, this.revisionList()), this.revHost) : null,
      this.efforts.length ? section("Efforts", this.list()) : null
    );
    if (!this.root || this.host.firstChild !== this.root) {
      this.root = h("div", { class: "settings-host" }, this.top, this.slot, this.bottom);
      replace(this.host, this.root);
    }
    this.syncTicker();
  }
};
function mountFrd(host, slug) {
  return new FrdEditor(host, slug, defaultFrdDeps()).mount();
}

// web/agentflow/js/queue.ts
import { confirmDialog as confirmDialog8, showToast as showToast10 } from "/shared/dist/shared.mjs";
var defaultQueueDeps = () => ({
  efforts: api.efforts,
  queue: api.queue,
  compile: api.compile,
  approveQueue: api.approveQueue,
  confirm: (m, label = "Confirm") => confirmDialog8(m, { confirmLabel: label }),
  notify: (m) => void showToast10(m, "success")
});
var list2 = (title, items) => h(
  "div",
  { class: "detail-section" },
  h("h4", { text: title }),
  items?.length ? h("ul", { class: "plan-review-notes" }, ...items.map((i) => h("li", { text: i }))) : h("p", { class: "field-hint", text: "none" })
);
var QueueApproval = class {
  constructor(host, slug, deps) {
    this.host = host;
    this.slug = slug;
    this.deps = deps;
    this.efforts = [];
    this.queue = null;
    this.loaded = false;
    this.errors = new FormErrors();
    this.off = null;
    this.stopPoll = null;
    this.lastView = "";
  }
  mount() {
    this.off = subscribe((ev) => {
      const mine = "project" in ev && ev.project === this.slug;
      if (ev.type === "state.changed" || mine && (ev.type === "effort.update" || ev.type === "task.update" || ev.type === "project.update")) void this.refresh();
    });
    this.stopPoll = startPoll(() => isTransient(this.current?.status), () => this.refresh());
    void this.load();
    return () => {
      this.off?.();
      this.off = null;
      this.stopPoll?.();
      this.stopPoll = null;
    };
  }
  async load() {
    try {
      this.efforts = await this.deps.efforts(this.slug);
    } catch {
      if (!this.loaded) return;
    }
    this.loaded = true;
    this.current = chooseEffort(this.slug, this.efforts);
    await this.loadQueue();
  }
  async refresh() {
    try {
      this.efforts = await this.deps.efforts(this.slug);
      this.current = this.efforts.find((e) => e.id === this.current?.id) ?? chooseEffort(this.slug, this.efforts);
    } catch {
      return;
    }
    await this.loadQueue();
  }
  async loadQueue() {
    const ef = this.current;
    this.queue = null;
    if (ef) {
      try {
        this.queue = await this.deps.queue(this.slug, ef.id, { quiet: true });
      } catch (err) {
        if (!(err instanceof ApiError && (err.status === 404 || err.status === 409))) this.errors.show(err);
      }
    }
    this.render();
  }
  async compile() {
    const ef = this.current;
    if (!ef) return;
    try {
      await this.deps.compile(this.slug, ef.id);
    } catch {
      return;
    }
    this.deps.notify("Compiling the plan into tasks");
    await this.refresh();
  }
  /** approve sends the hash of the queue on screen; a 409 means it changed, so it reloads for another review. */
  async approve() {
    const ef = this.current;
    const q2 = this.queue;
    if (!ef || !q2) return;
    if (!await this.deps.confirm(`Approve all ${q2.tasks.length} task${q2.tasks.length === 1 ? "" : "s"} of revision ${q2.revision}? Once approved the queue can run.`, "Approve queue")) return;
    this.errors.clear();
    try {
      await this.deps.approveQueue(this.slug, ef.id, q2.hash, { quiet: true });
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        this.deps.notify("The queue changed since you opened it; review it again");
        await this.refresh();
        this.errors.show(new Error(`The queue changed while you were reviewing it, so nothing was approved. (${err.message})`));
        return;
      }
      this.errors.show(err);
      return;
    }
    this.deps.notify("Queue approved; start the run from the Board tab");
    await this.refresh();
  }
  taskCard(t) {
    return h(
      "div",
      { class: "profile-card", attrs: { "data-task": t.key } },
      h("div", { class: "profile-header" }, h("strong", { text: `${t.key} \xB7 ${t.title}` }), t.phase ? badge(t.phase, "muted") : null),
      t.waiting_reason ? h("p", { class: "field-hint", text: t.waiting_reason }) : null,
      h("div", { class: "detail-section" }, h("h4", { text: "Prompt" }), h("pre", { class: "detail-mono", text: t.prompt })),
      list2("Acceptance criteria", t.acceptance),
      list2("Files touched", t.files_touched),
      list2("Depends on", t.depends_on)
    );
  }
  render() {
    const next = JSON.stringify([this.loaded, this.efforts, this.current?.id, this.queue]);
    if (next === this.lastView) return;
    this.lastView = next;
    if (!this.loaded) {
      replace(this.host, h("p", { class: "field-hint", text: "Loading efforts\u2026" }));
      return;
    }
    const ef = this.current;
    if (!ef) {
      replace(this.host, h("div", { class: "plan-empty" }, h("h3", { text: "No effort yet" }), h("p", { text: "Create an effort on the FRD tab first." })));
      return;
    }
    const q2 = this.queue;
    const canCompile = ef.status === "queue_draft" && !!q2;
    const compiling = ef.status === "compiling";
    const notStarted = ef.status === "plan_approved";
    const draft = !!q2 && q2.status === "draft";
    replace(
      this.host,
      h(
        "div",
        { class: "settings-host" },
        effortBar(this.slug, this.efforts, ef, (id) => {
          this.current = this.efforts.find((e) => e.id === id);
          void this.loadQueue();
        }),
        q2 ? h(
          "div",
          { class: "plan-header", attrs: { "data-role": "queue-header" } },
          h(
            "div",
            { class: "plan-meta" },
            chip(q2.status),
            h("span", { class: "plan-frd-id", text: `revision ${q2.revision} \xB7 ${q2.tasks.length} task${q2.tasks.length === 1 ? "" : "s"}` }),
            h("code", { class: "plan-frd-id", text: `hash ${q2.hash.slice(0, 12)}`, attrs: { "data-role": "queue-hash" } }),
            q2.approved_by ? badge(`approved by ${q2.approved_by}`, "ok") : null
          ),
          h(
            "div",
            { class: "plan-actions" },
            canCompile ? button("Recompile", () => void this.compile(), { field: "compile", icon: "refresh" }) : null,
            draft ? button("Approve whole queue", () => void this.approve(), { primary: true, field: "approve-queue", icon: "approve" }) : null
          )
        ) : h(
          "div",
          { class: "plan-empty" },
          h("h3", { text: "No queue yet" }),
          h("p", { attrs: { "data-role": "queue-note" }, text: compiling ? "Compiling the plan into tasks..." : notStarted ? "The plan is approved but its compile has not started or has stopped. Press Compile." : "Approve a plan first; it is compiled into tasks automatically." }),
          notStarted ? button("Compile", () => void this.compile(), { field: "compile", icon: "refresh" }) : null
        ),
        this.errors.general,
        q2 ? section("Tasks", h("div", { class: "profile-list" }, ...q2.tasks.map((t) => this.taskCard(t)))) : null
      )
    );
  }
};
function mountQueue(host, slug) {
  return new QueueApproval(host, slug, defaultQueueDeps()).mount();
}

// web/agentflow/js/projects.ts
import { confirmDialog as confirmDialog9, showToast as showToast11 } from "/shared/dist/shared.mjs";
var defaultProjectDeps = () => ({
  createProject: api.createProject,
  patchProject: api.patchProject,
  gitInit: api.gitInit,
  deleteProject: api.deleteProject,
  backends: api.backends,
  candidates: api.candidates,
  putProjectCandidates: api.putProjectCandidates,
  appendProjectCandidates: api.appendProjectCandidates,
  clearProjectCandidates: api.clearProjectCandidates,
  definitionOfDone: api.definitionOfDone,
  confirm: (m, label = "Confirm") => confirmDialog9(m, { confirmLabel: label }),
  pickDir: (start) => pickDirectory(start),
  notify: (m) => void showToast11(m, "success"),
  showCommands: defaultUnregisterDeps().showCommands
});
function splitArgv(s15) {
  return s15.split(/\s+/).filter((t) => t !== "");
}
function joinArgv(argv) {
  return argv.join(" ");
}
var SHELL_TOKENS = /* @__PURE__ */ new Set(["|", "||", "&", "&&", ";", ">", ">>", "<", "2>&1"]);
function shellOperators(argv) {
  return argv.filter((t) => SHELL_TOKENS.has(t) || t.includes("$(") || t.includes("`"));
}
function isNotARepo(err) {
  return err instanceof ApiError && err.field === "repo_path" && /not a git repository/.test(err.message);
}
var SCOPES = [["local", "local (only local backends)"], ["any", "any (hosted backends allowed)"]];
var TOOLCHAINS = [["dotnet", ".NET SDK and the host NuGet cache, read-only and offline"]];
var ProjectForm = class {
  constructor(host, deps, mode, done) {
    this.host = host;
    this.deps = deps;
    this.mode = mode;
    this.done = done;
    this.errors = new FormErrors();
    this.toolchains = /* @__PURE__ */ new Map();
    this.backends = [];
    this.cands = [];
    this.drafts = /* @__PURE__ */ new Map();
    this.rolesHost = h("div");
    this.roleCards = /* @__PURE__ */ new Map();
    /** Definition of done: the detected list, and the override rows once the project has or starts one. */
    this.dodDetected = [];
    this.dodRows = null;
    this.dodReset = false;
    this.dodHost = h("div", { attrs: { "data-role": "dod-editor" } });
    /** An existing project saves its edits by itself; creating one is one explicit step. */
    this.auto = null;
    this.bump = () => this.auto?.touch();
    const p = mode.project;
    this.slug = textInput("slug", p?.slug ?? "", { readOnly: !!p, placeholder: "my-project" });
    this.repoPath = p?.repo_path ?? "";
    this.repoBtn = h("button", {
      class: "ui-modal-btn repo-pick",
      attrs: { type: "button", "data-field": "repo_path", title: "Choose the repository folder" },
      on: { click: () => void this.pickRepo() }
    });
    this.drawRepo();
    this.scope = selectInput("model_scope", SCOPES, p?.model_scope ?? "local");
    this.baseBranch = textInput("base_branch", p?.base_branch ?? "", { placeholder: "feature/diplomacy-screen" });
    this.releaseBranch = textInput("release_branch", p?.release_branch ?? "");
    this.releaseBranch.addEventListener("input", () => this.bump());
    this.baseBranch.addEventListener("input", () => this.bump());
    this.maxRunning = textInput("max_running_efforts", String(p?.max_running_efforts ?? 1), { type: "number", placeholder: "1" });
    this.maxRunning.addEventListener("input", () => this.bump());
    this.cleanup = checkbox("cleanup_enabled", p?.cleanup_enabled ?? false);
    for (const [name] of TOOLCHAINS) this.toolchains.set(name, checkbox(`toolchain_${name}`, (p?.toolchains ?? []).includes(name)));
    this.verifyInCopy = checkbox("verify_in_copy", p?.verify_in_copy ?? false);
    this.sameFamilyReview = checkbox("allow_same_family_review", p?.allow_same_family_review ?? false);
    this.cmds = new RowsEditor((c) => {
      const input = textInput("feedback_cmd", c, { placeholder: "go test ./..." });
      const preview = h("code", { class: "field-hint", attrs: { "data-role": "argv" } });
      const warn = h("div", { class: "field-error", attrs: { "data-role": "shell-warning", hidden: true } });
      const sync = () => {
        const argv = splitArgv(input.value);
        preview.textContent = argv.length ? `argv: ${JSON.stringify(argv)}` : "";
        const ops = shellOperators(argv);
        warn.textContent = ops.length ? `No shell is used: ${ops.join(" ")} would be passed as a plain argument` : "";
        if (ops.length) warn.removeAttribute("hidden");
        else warn.setAttribute("hidden", "");
      };
      input.addEventListener("input", sync);
      sync();
      return { el: h("div", { class: "wizard-field" }, input, preview, warn), read: () => joinArgv(splitArgv(input.value)) };
    }, p?.feedback_cmds ?? [], () => "", "Add command", () => this.bump());
    this.env = new RowsEditor((row) => {
      const key = textInput("feedback_env_key", row.key, { placeholder: "CIV3_PATH" });
      const value = textInput("feedback_env_value", row.value, { placeholder: "/path/to/civ3" });
      return { el: h("div", { class: "row-actions" }, key, value), read: () => ({ key: key.value.trim(), value: value.value }) };
    }, Object.entries(p?.feedback_env ?? {}).map(([key, value]) => ({ key, value })), () => ({ key: "", value: "" }), "Add variable", () => this.bump());
    this.plugins = new RowsEditor((pl) => {
      const name = textInput("plugin_name", pl.name, { placeholder: "package-name" });
      const version = textInput("plugin_version", pl.version, { placeholder: "1.2.3" });
      return { el: h("div", { class: "row-actions" }, name, version), read: () => ({ name: name.value.trim(), version: version.value.trim() }) };
    }, p?.plugins ?? [], () => ({ name: "", version: "" }), "Add plugin", () => this.bump());
  }
  drawRepo() {
    this.repoBtn.textContent = this.repoPath || "Choose a folder...";
  }
  /** pickRepo lets the user choose the repository folder on the server. */
  async pickRepo() {
    const chosen = await this.deps.pickDir(this.repoPath);
    if (chosen === null) return;
    this.repoPath = chosen;
    this.drawRepo();
    this.bump();
  }
  async mount() {
    if (this.mode.project) {
      try {
        [this.backends, this.cands] = await Promise.all([this.deps.backends(), this.deps.candidates()]);
      } catch {
      }
      try {
        const dod = await this.deps.definitionOfDone(this.mode.project.slug, { quiet: true });
        if (dod.source === "project") this.startDod(dod.items);
        else this.dodDetected = dod.items;
      } catch {
      }
    }
    this.render();
  }
  body() {
    return {
      slug: this.slug.value.trim(),
      repo_path: this.repoPath,
      model_scope: this.scope.value,
      base_branch: this.baseBranch.value.trim(),
      release_branch: this.releaseBranch.value.trim(),
      max_running_efforts: Number(this.maxRunning.value) || 1,
      feedback_cmds: this.cmds.read().filter((c) => c !== ""),
      cleanup_enabled: this.cleanup.checked,
      plugins: this.plugins.read().filter((pl) => pl.name !== "" || pl.version !== ""),
      toolchains: TOOLCHAINS.map(([name]) => name).filter((name) => this.toolchains.get(name)?.checked),
      feedback_env: Object.fromEntries(this.env.read().filter((r) => r.key !== "").map((r) => [r.key, r.value])),
      verify_in_copy: this.verifyInCopy.checked,
      allow_same_family_review: this.sameFamilyReview.checked
    };
  }
  /** save creates or updates the project; a repo path that is not yet a repository offers git init (PJ1). */
  async save() {
    this.errors.clear();
    const body = this.body();
    const attempt = () => this.mode.project ? this.deps.patchProject(this.mode.project.slug, { repo_path: body.repo_path, model_scope: body.model_scope, base_branch: body.base_branch, release_branch: body.release_branch, max_running_efforts: body.max_running_efforts, feedback_cmds: body.feedback_cmds, cleanup_enabled: body.cleanup_enabled, plugins: body.plugins, toolchains: body.toolchains, feedback_env: body.feedback_env, verify_in_copy: body.verify_in_copy, allow_same_family_review: body.allow_same_family_review, ...this.dodPatch() }, { quiet: true }) : this.deps.createProject(body, { quiet: true });
    let saved;
    try {
      saved = await attempt();
    } catch (err) {
      if (!isNotARepo(err)) {
        this.errors.show(err);
        return;
      }
      if (!await this.deps.confirm(`${body.repo_path} is not a git repository. Run "git init" there? Agentflow needs a repository to work in.`, "Run git init")) {
        this.errors.show(err);
        return;
      }
      try {
        await this.deps.gitInit(body.repo_path);
        saved = await attempt();
      } catch (err2) {
        this.errors.show(err2);
        return;
      }
    }
    this.deps.notify(this.mode.project ? `Saved ${saved.slug}` : `Created ${saved.slug}`);
    this.done(saved.slug);
  }
  /** autoSave stores an edit of an existing project: no prompt, no navigation, and the form stays as it is. */
  async autoSave() {
    const p = this.mode.project;
    if (!p) return false;
    this.errors.clear();
    const b2 = this.body();
    try {
      await this.deps.patchProject(p.slug, { repo_path: b2.repo_path, model_scope: b2.model_scope, base_branch: b2.base_branch, release_branch: b2.release_branch, max_running_efforts: b2.max_running_efforts, feedback_cmds: b2.feedback_cmds, cleanup_enabled: b2.cleanup_enabled, plugins: b2.plugins, toolchains: b2.toolchains, feedback_env: b2.feedback_env, verify_in_copy: b2.verify_in_copy, allow_same_family_review: b2.allow_same_family_review, ...this.dodPatch() }, { quiet: true });
    } catch (err) {
      this.errors.show(err);
      return false;
    }
    this.dodReset = false;
    return true;
  }
  async remove() {
    const p = this.mode.project;
    if (!p || unregisterBlock(p)) return;
    const showCommands = this.deps.showCommands ?? (() => {
    });
    if (await unregister({ ...this.deps, showCommands }, p.slug)) this.done("");
  }
  // ─── Definition of done: detected from the toolchain, optionally overridden per project ───
  startDod(items) {
    this.dodRows = new RowsEditor((t) => {
      const input = textInput("dod_item", t);
      return { el: input, read: () => input.value.trim() };
    }, items, () => "", "Add item", () => this.bump());
    this.dodReset = false;
  }
  /** dodPatch is the patch fields for the list: the override rows, null to go back to detected, nothing when untouched. */
  dodPatch() {
    if (this.dodReset) return { definition_of_done: null };
    return this.dodRows ? { definition_of_done: this.dodRows.read().filter((t) => t !== "") } : {};
  }
  drawDod() {
    if (!this.mode.project) return;
    replace(
      this.dodHost,
      this.dodRows ? h("div", {}, this.dodRows.el, button("Reset to detected", () => {
        this.dodRows = null;
        this.dodReset = true;
        this.drawDod();
        this.bump();
      }, { field: "reset-dod", icon: "retry" })) : h(
        "div",
        {},
        h("ul", { class: "field-hint" }, ...this.dodDetected.map((t) => h("li", { text: t }))),
        button("Override for this project", () => {
          this.startDod(this.dodDetected);
          this.drawDod();
        }, { field: "override-dod", icon: "edit" })
      )
    );
  }
  // ─── Role preferences: a per-project candidate list overriding the global one ───
  projectRows(role) {
    const slug = this.mode.project?.slug;
    return this.cands.filter((c) => c.scope === "project" && c.project === slug && c.role === role).sort((a, b2) => a.position - b2.position).map((c) => ({ backend: c.backend, model: c.model, optIn: true }));
  }
  drawRoles(roles = ROLES) {
    const p = this.mode.project;
    if (!p) return;
    for (const role of roles) {
      const overridden = this.projectRows(role).length > 0;
      const global = this.cands.filter((c) => c.scope === "global" && c.role === role).sort((a, b2) => a.position - b2.position);
      let card = this.roleCards.get(role);
      if (!card) {
        card = h("div");
        this.rolesHost.appendChild(card);
        this.roleCards.set(role, card);
      }
      replace(card, buildRoleEditor({
        role,
        backends: this.backends,
        rows: () => this.drafts.get(role) ?? this.projectRows(role),
        hasDraft: () => this.drafts.has(role),
        setDraft: (rows) => {
          if (rows) this.drafts.set(role, rows);
          else this.drafts.delete(role);
        },
        save: async (body) => {
          this.cands = await this.deps.putProjectCandidates(p.slug, role, body, { quiet: true });
          this.deps.notify(`Saved ${role} override for ${p.slug}`);
        },
        emptyNote: global.length ? `Uses the global list: ${global.map((c) => `${c.backend}/${c.model}`).join(", ")}` : "Uses the global list, which is empty.",
        extra: overridden ? [button("Use global list", () => void this.clearRole(role), { field: "clear-override", icon: "retry", word: true })] : []
      }));
    }
  }
  async clearRole(role) {
    const p = this.mode.project;
    if (!p) return;
    try {
      await this.deps.clearProjectCandidates(p.slug, role);
      this.cands = await this.deps.candidates();
    } catch {
      return;
    }
    this.drafts.delete(role);
    this.drawRoles([role]);
  }
  unregisterButton(p) {
    const why = unregisterBlock(p);
    const b2 = button("Unregister", () => void this.remove(), { field: "delete-project", icon: "trash", word: true });
    if (why) {
      b2.disabled = true;
      b2.setAttribute("title", why);
      b2.setAttribute("aria-label", `Unregister: ${why}`);
    }
    return b2;
  }
  /** drawToolchains is one checkbox per known toolchain, with what it mounts. */
  drawToolchains() {
    return h("div", {}, ...TOOLCHAINS.map(([name, hint]) => {
      const box = this.toolchains.get(name);
      return h("div", { class: "field-hint" }, box ?? h("span"), " " + hint);
    }));
  }
  render() {
    const p = this.mode.project;
    const e = this.errors;
    this.drawRoles();
    this.drawDod();
    this.auto?.stop();
    this.auto = p ? autosave({ snapshot: () => JSON.stringify([this.body(), this.dodPatch()]), save: () => this.autoSave() }) : null;
    const root = h(
      "div",
      { class: "settings-host", attrs: { "data-form": p ? "project-edit" : "project-create" } },
      section(
        p ? `Edit ${p.slug}` : "New project",
        h(
          "div",
          { class: "profile-fields" },
          e.add("slug", fieldRow("Slug", this.slug, "Lowercase letters, digits and dashes; fixed once created")).el,
          e.add("repo_path", fieldRow("Repository", this.repoBtn, "A git repository on this machine; if the folder is not one you are offered git init")).el,
          e.add("model_scope", fieldRow("Model scope", this.scope, "local keeps this project off hosted backends")).el,
          e.add("base_branch", fieldRow("Base branch", this.baseBranch, "A new effort fetches and starts from this branch tip (AF-15); empty uses the clone HEAD")).el,
          e.add("release_branch", fieldRow("Local release branch", this.releaseBranch, "Leave blank to merge completed efforts manually.")).el,
          e.add("max_running_efforts", fieldRow("Max running efforts", this.maxRunning, "How many efforts of this project may run at once; auto-start uses it as the per-project cap (AF-15)")).el,
          e.add("cleanup_enabled", fieldRow(
            "Cleanup pass",
            this.cleanup,
            "After a task passes review, run a cleanup agent and verify again; if that breaks verification the cleanup is rolled back"
          )).el
        ),
        e.add("feedback_env", fieldRow(
          "Feedback environment",
          this.env.el,
          "Set for every feedback command, for values such as an install path; never a secret"
        )).el,
        e.add("toolchains", fieldRow(
          "Toolchains",
          this.drawToolchains(),
          "Mounted read-only in every sandbox for this project; dotnet brings the SDK and the host NuGet cache, so build and test run offline"
        )).el,
        e.add("verify_in_copy", fieldRow(
          "Verify in a copy",
          this.verifyInCopy,
          "Run feedback commands on a throwaway copy of the worktree, without .git, bin or obj; needed when the toolchain writes build output"
        )).el,
        e.add("allow_same_family_review", fieldRow(
          "Allow same-family review",
          this.sameFamilyReview,
          "TEST PROJECTS ONLY. Lets a reviewer from the worker's own model family, or the worker's own model, review its work. This is a much weaker check; leave it off for real work"
        )).el,
        e.add("feedback_cmds", fieldRow(
          "Feedback commands",
          this.cmds.el,
          "Run in the sandbox to verify each task, as a program and arguments, never through a shell. Blank: detected from go.mod, pyproject.toml or package.json"
        )).el,
        p ? e.add("definition_of_done", fieldRow("Definition of done", this.dodHost, "Applies to every task; need not be written as acceptance criteria")).el : null,
        e.add("plugins", fieldRow(
          "Runner plugins",
          this.plugins.el,
          "Opt-in only: none are loaded unless listed here. Each is pinned to an exact version such as 1.2.3 (no latest, no ranges); listed plugins are fetched by the runner when a stage starts"
        )).el,
        e.general,
        h(
          "div",
          { class: "settings-actions" },
          p ? this.unregisterButton(p) : null,
          this.auto?.status ?? null,
          p ? null : button("Cancel", () => this.done(""), { field: "cancel", icon: "cancel" }),
          p ? button("Done", () => void (this.auto?.flush() ?? Promise.resolve()).then(() => this.done(p.slug)), { primary: true, field: "close", icon: "approve" }) : button("Create project", () => void this.save(), { primary: true, field: "save-project", icon: "approve" })
        )
      ),
      p ? section(
        "Role preferences",
        h("p", { class: "field-hint", text: "Override the global candidate list for one role in this project; a role without an override uses the global list." }),
        buildBulkEditor({
          backends: this.backends,
          project: p.slug,
          editors: this.rolesHost,
          hasDraft: (role) => this.drafts.has(role),
          append: (body) => this.deps.appendProjectCandidates(p.slug, body, { quiet: true }),
          refresh: async (roles) => {
            const next = await this.deps.candidates();
            const lists = (rows, role) => rows.filter((c) => c.role === role && (c.scope === "global" || c.project === p.slug));
            const changed2 = roles.filter((role) => JSON.stringify(lists(this.cands, role)) !== JSON.stringify(lists(next, role)));
            this.cands = next;
            this.drawRoles(changed2);
          }
        }),
        this.rolesHost
      ) : h("p", { class: "field-hint", text: "Role preferences can be set once the project exists." })
    );
    replace(this.host, root);
    this.auto?.watch(root);
  }
};
function showProjectForm(host, mode, done) {
  void new ProjectForm(host, defaultProjectDeps(), mode, done).mount();
}

// web/agentflow/js/projecttab.ts
var SUB_TABS = [
  { id: "frd", label: "FRD", mount: mountFrd },
  { id: "plan", label: "Plan", mount: mountPlan },
  { id: "queue", label: "Queue", mount: mountQueue },
  { id: "board", label: "Board", mount: mountBoard },
  { id: "history", label: "History", mount: mountHistory }
];
var KEY = "agentflow:project";
function remembered() {
  try {
    return localStorage.getItem(KEY) ?? "";
  } catch {
    return "";
  }
}
function remember(slug) {
  try {
    localStorage.setItem(KEY, slug);
  } catch {
  }
}
function mountProjectTab(host, wanted2) {
  let dispose2;
  let disposed = false;
  let sub = SUB_TABS[0].id;
  let slug = wanted2 === "+new" ? remembered() : wanted2 || remembered();
  let projects = [];
  let blocked = /* @__PURE__ */ new Map();
  const picker = h("select", { class: "settings-input", attrs: { "aria-label": "Project" } });
  const bar = h("div", { class: "tab-bar", attrs: { role: "tablist" } });
  const body = h("div", { class: "project-body" });
  const activityEl = h("div", { class: "activity-strip", attrs: { role: "status", hidden: true, "data-role": "activity" } });
  const activity = new Activity(activityEl, (id) => {
    if (!blocked.has(id)) {
      sub = id;
      showSub();
    }
  });
  const stopActivity = activity.mount("");
  const closeSub = () => {
    if (typeof dispose2 === "function") dispose2();
    dispose2 = void 0;
  };
  const drawBar = () => {
    replace(bar, ...SUB_TABS.map((t) => {
      const why = blocked.get(t.id) ?? "";
      return h("button", {
        class: "tab-btn" + (t.id === sub ? " active" : ""),
        text: t.label,
        attrs: { type: "button", "data-sub": t.id, disabled: why !== "", title: why || void 0, "aria-disabled": why !== "" ? "true" : void 0 },
        on: { click: () => {
          if (blocked.has(t.id) || sub === t.id) return;
          sub = t.id;
          showSub();
        } }
      });
    }));
  };
  let blockRequest = 0;
  const readBlocks = async () => {
    const request = ++blockRequest;
    let efforts = [];
    if (slug) {
      try {
        efforts = await api.efforts(slug);
      } catch {
        return false;
      }
    }
    if (disposed || request !== blockRequest) return false;
    const ef = chooseEffort(slug, efforts);
    const next = new Map(SUB_TABS.map((t) => [t.id, subTabBlock(t.id, ef)]).filter(([, why]) => why !== ""));
    if (blocked.size === next.size && [...next].every(([id, why]) => blocked.get(id) === why)) return false;
    blocked = next;
    return true;
  };
  const showSub = () => {
    closeSub();
    drawBar();
    if (!slug) {
      replace(body, h("p", { class: "field-hint", text: "Pick a project, or create one with New project." }));
      return;
    }
    if (blocked.has(sub)) {
      sub = SUB_TABS[0].id;
      drawBar();
    }
    const tab = SUB_TABS.find((t) => t.id === sub) ?? SUB_TABS[0];
    const mount = h("div", { class: "view-mount" });
    replace(body, mount);
    dispose2 = tab.mount(mount, slug);
  };
  let navigation = 0;
  const reload = async () => {
    const token = ++navigation;
    try {
      projects = await api.projects();
    } catch {
      projects = [];
    }
    if (disposed || token !== navigation) return;
    if (!projects.some((p) => p.slug === slug)) {
      slug = projects[0]?.slug ?? "";
      remember(slug);
    }
    const active2 = (p) => p.run_state === "running" || p.run_state === "pausing";
    replace(picker, ...projects.map((p) => h("option", { text: active2(p) ? `${p.slug}  \u25CF running` : p.slug, attrs: { value: p.slug, selected: p.slug === slug } })));
    picker.value = slug;
    activity.setProject(slug);
    await readBlocks();
    if (disposed || token !== navigation) return;
    showSub();
  };
  const showForm = (project) => {
    navigation++;
    closeSub();
    replace(bar);
    const mount = h("div", { class: "view-mount" });
    replace(body, mount);
    showProjectForm(mount, { project }, (saved) => {
      if (saved) {
        slug = saved;
        remember(saved);
      }
      void reload();
    });
  };
  picker.addEventListener("change", () => {
    const token = ++navigation;
    slug = picker.value;
    remember(slug);
    activity.setProject(slug);
    void readBlocks().then(() => {
      if (!disposed && token === navigation) showSub();
    });
  });
  replace(
    host,
    h(
      "div",
      { class: "console-header" },
      h("span", { class: "pane-title", text: "Project" }),
      picker,
      button("New project", () => showForm(), { field: "new-project", icon: "add" }),
      button("Edit project", () => {
        const cur = projects.find((p) => p.slug === slug);
        if (cur) showForm(cur);
      }, { field: "edit-project", icon: "edit" })
    ),
    activityEl,
    bar,
    body
  );
  const off = subscribe((ev) => {
    if (!slug || !bar.firstChild || !["effort.update", "project.update", "state.changed", "task.update"].includes(ev.type)) return;
    if ("project" in ev && ev.project !== slug) return;
    void readBlocks().then((changed2) => {
      if (!changed2 || disposed || !bar.firstChild) return;
      if (blocked.has(sub)) showSub();
      else drawBar();
    });
  });
  if (wanted2 === "+new") showForm();
  else void reload();
  return () => {
    disposed = true;
    off();
    stopActivity();
    closeSub();
  };
}

// web/agentflow/js/stats.ts
var defaultStatsDeps = () => ({
  stats: (project) => api.modelStats(project),
  projects: () => api.projects(),
  clear: (backend, model, role) => api.clearStrikes(backend, model, role),
  strikes: (project) => api.strikeHistory(project)
});
var pct = (r) => `${Math.round(r * 100)}%`;
function duration(ms2) {
  if (ms2 <= 0) return "-";
  const s15 = ms2 / 1e3;
  if (s15 < 90) return `${Math.round(s15)}s`;
  if (s15 < 5400) return `${(s15 / 60).toFixed(1)}m`;
  return `${(s15 / 3600).toFixed(1)}h`;
}
function tokensShort(n) {
  if (n <= 0) return "-";
  if (n < 1e3) return String(n);
  if (n < 1e6) return `${(n / 1e3).toFixed(1)}k`;
  return `${(n / 1e6).toFixed(1)}M`;
}
var ROLES2 = ["", "planner", "architect", "critic", "compiler", "worker", "reviewer", "merger", "coordinator"];
var StatsView = class {
  constructor(host, deps) {
    this.host = host;
    this.deps = deps;
    this.rows = [];
    this.history = { events: [], daily: [], total: 0 };
    this.projects = [];
    this.role = "";
    this.project = "";
    this.loaded = false;
    this.disposed = false;
    this.busy = false;
    this.lastData = "";
  }
  mount() {
    void this.load();
    const off = subscribe((ev) => {
      if (ev.type === "state.changed" || ev.type === "effort.update" || ev.type === "backend.update" || ev.type === "strikes.update") void this.load();
    });
    return () => {
      this.disposed = true;
      off();
    };
  }
  async load() {
    if (this.busy) return;
    this.busy = true;
    try {
      const [rows, projects, history] = await Promise.all([this.deps.stats(this.project), this.deps.projects(), this.deps.strikes(this.project)]);
      if (this.disposed) return;
      const snapshot = JSON.stringify([this.project, rows, projects.map((p) => p.slug), history]);
      if (snapshot === this.lastData) return;
      this.lastData = snapshot;
      Object.assign(this, { rows, projects, history, loaded: true });
      this.render();
    } catch {
    } finally {
      this.busy = false;
    }
  }
  /** strikeCell shows a model's strikes out of three, a benched badge at three, and a Clear button. */
  strikeCell(s15) {
    const total = s15.strikes_total > s15.strikes ? ` (${s15.strikes_total} ever)` : "";
    if (!s15.strikes) return h("td", { text: s15.strikes_total ? `0${total}` : "0" });
    return h(
      "td",
      {},
      s15.benched ? badge("benched", "warn") : h("span", { text: `${s15.strikes}/3` }),
      h("span", { class: "field-hint", text: `${total} ` }),
      button("Clear", () => {
        void this.deps.clear(s15.backend, s15.model, s15.role).then(() => this.load());
      }, { field: "clear-strikes" })
    );
  }
  table() {
    const shown = this.rows.filter((r) => this.role === "" || r.role === this.role);
    if (shown.length === 0) return h("p", { class: "field-hint", text: "No finished stages yet." });
    const head = ["Model", "Backend", "Tier", "Family", "Role", "Stages", "Passed", "Failed", "Infra", "Pass rate", "Avg time", "Total time", "Tokens", "Worker attempts passed", "Strikes"];
    return h(
      "table",
      { class: "stats-table", attrs: { "data-role": "pass-rates" } },
      h("thead", {}, h("tr", {}, ...head.map((t) => h("th", { text: t })))),
      h("tbody", {}, ...shown.map((s15) => h(
        "tr",
        {},
        h("td", { text: s15.model }),
        h("td", { text: s15.backend }),
        h("td", {}, s15.tier ? badge(`tier ${s15.tier}`, s15.tier === 3 ? "warn" : "muted") : h("span", { class: "field-hint", text: "not rated" })),
        h("td", { text: s15.family }),
        h("td", { text: s15.role }),
        h("td", { text: String(s15.stages) }),
        h("td", { text: String(s15.passed) }),
        h("td", { text: String(s15.failed) }),
        h("td", { text: String(s15.infra) }),
        h("td", { text: s15.passed + s15.failed > 0 ? pct(s15.pass_rate) : "-" }),
        h("td", { text: duration(s15.avg_ms) }),
        h("td", { text: duration(s15.total_ms) }),
        h("td", { text: tokensShort(s15.tokens) }),
        h("td", { text: s15.role === "worker" ? `${s15.attempts_passed}/${s15.attempts_total}` : "-" }),
        this.strikeCell(s15)
      )))
    );
  }
  /** historySection lists the recent strikes and the days they fell on; nothing in it is ever deleted. */
  historySection() {
    const hist = this.history;
    if (hist.total === 0) return section("Strike history", h("p", { class: "field-hint", text: "No strikes yet." }));
    const status = (e) => e.counted ? "counting" : `ended: ${e.ended ?? ""}`;
    const where = (e) => [e.project, e.effort ? `effort ${e.effort}` : "", e.task ? `task ${e.task}` : ""].filter(Boolean).join(" ");
    const day = (d) => `${d.day} ${d.model} ${d.role} ${d.kind} \xD7${d.count}`;
    return section(
      "Strike history",
      h("p", { class: "field-hint", text: `${hist.total} strike(s) in all. Only an unbroken run of three benches a model: a success in that role, or Clear, starts the count again. The strikes stay here.` }),
      h(
        "table",
        { class: "stats-table", attrs: { "data-role": "strike-history" } },
        h("thead", {}, h("tr", {}, ...["When", "Model", "Backend", "Role", "Kind", "Where", "Status"].map((t) => h("th", { text: t })))),
        h("tbody", {}, ...hist.events.map((e) => h(
          "tr",
          {},
          h("td", { text: new Date(e.at).toLocaleString() }),
          h("td", { text: e.model }),
          h("td", { text: e.backend }),
          h("td", { text: e.role }),
          h("td", { text: e.kind }),
          h("td", { text: where(e) }),
          h("td", { text: status(e) })
        )))
      ),
      h("p", { class: "field-hint", attrs: { "data-role": "strike-days" }, text: "By day: " + hist.daily.slice(0, 20).map(day).join("; ") })
    );
  }
  render() {
    if (!this.loaded) {
      replace(this.host, h("p", { class: "field-hint", text: "Loading stats\u2026" }));
      return;
    }
    const role = selectInput("role", ROLES2.map((r) => [r, r === "" ? "All roles" : r]), this.role);
    role.addEventListener("change", () => {
      this.role = role.value;
      this.render();
    });
    const project = selectInput("project", [["", "All projects"], ...this.projects.map((p) => [p.slug, p.slug])], this.project);
    project.addEventListener("change", () => {
      this.project = project.value;
      void this.load();
    });
    replace(
      this.host,
      h(
        "div",
        { class: "settings-host" },
        section(
          "Model results",
          h("div", { class: "inline-row" }, fieldRow("Role", role).el, fieldRow("Project", project).el),
          h("p", { class: "field-hint", text: "Infra failures (a crash, a timeout) say nothing about the model and are left out of the pass rate. Rate a model on the Backends tab once these numbers say how it does. A strike is output the engine could not read, a git policy break, or the same failure twice in a row on one task; three strikes bench a model in that role (local, free or paid alike) until you clear them here." }),
          this.table()
        ),
        this.historySection()
      )
    );
  }
};
function mountStats(host) {
  return new StatsView(host, defaultStatsDeps()).mount();
}

// web/agentflow/js/seatspage.ts
import { copyText as copyText4, openModal as openModal5 } from "/shared/dist/shared.mjs";

// web/agentflow/js/seatbacklog.ts
var STATES = ["ready", "fed", "done"];
function seatsOf(tasks) {
  return [...new Set(tasks.flatMap((t) => t.eligible_seats))].sort();
}
function nextState(state) {
  if (state === "ready") return "fed";
  if (state === "fed") return "done";
  return "";
}
var SeatTaskBacklog = class {
  constructor(host, deps) {
    this.host = host;
    this.deps = deps;
    this.tasks = [];
    /** the filters; empty means every state, every seat */
    this.stateFilter = "";
    this.seatFilter = "";
    this.msg = "";
    /** the seats the seat filter offers: every seat in the backlog, not just the filtered rows */
    this.knownSeats = [];
    this.seatsLoaded = false;
    this.disposed = false;
  }
  mount() {
    void this.load();
    return () => {
      this.disposed = true;
    };
  }
  unmount() {
    this.disposed = true;
  }
  async load() {
    try {
      if (!this.seatsLoaded) {
        this.knownSeats = seatsOf(await this.deps.seatTasks("", "", { quiet: true }));
        this.seatsLoaded = true;
      }
      this.tasks = await this.deps.seatTasks(this.stateFilter, this.seatFilter, { quiet: true });
      this.knownSeats = [.../* @__PURE__ */ new Set([...this.knownSeats, ...seatsOf(this.tasks)])].sort();
    } catch (err) {
      this.msg = `The seat task backlog is unavailable: ${err instanceof Error ? err.message : String(err)}`;
    }
    if (this.disposed) return;
    this.render();
    if (this.seatFilter && !this.knownSeats.includes(this.seatFilter)) {
      this.seatFilter = "";
      await this.load();
    }
  }
  render() {
    replace(
      this.host,
      h("h3", { text: "Seat task backlog" }),
      this.msg ? h("p", { class: "field-hint", attrs: { "data-role": "backlog-msg" }, text: this.msg }) : null,
      this.filters(this.knownSeats),
      this.tasks.length ? h("ul", { attrs: { "data-role": "seat-backlog" } }, ...this.tasks.map((t) => this.row(t))) : h("p", { class: "field-hint", text: "No seat tasks yet." }),
      this.form()
    );
  }
  filters(seats) {
    const select = (field, values, any, pick, set) => {
      const el2 = h("select", {
        attrs: { "data-field": field },
        on: { change: (ev) => pick(ev.target.value) }
      }, ...["", ...values].map((v2) => h("option", { attrs: { value: v2 }, text: v2 || any })));
      el2.value = set;
      return el2;
    };
    const refilter = (pick) => (v2) => {
      this.msg = "";
      pick(v2);
      void this.load();
    };
    return h(
      "div",
      { class: "row-actions" },
      select("backlog-state", STATES, "all states", refilter((v2) => {
        this.stateFilter = v2;
      }), this.stateFilter),
      select("backlog-seat", seats, "any seat", refilter((v2) => {
        this.seatFilter = v2;
      }), this.seatFilter)
    );
  }
  row(t) {
    const next = nextState(t.state);
    const facts = [t.state, t.eligible_seats.join(", ") || "any seat", t.priority ? `priority ${t.priority}` : ""];
    return h(
      "li",
      { attrs: { "data-task": String(t.id) } },
      h("span", { class: "mono", text: `#${t.id}` }),
      " ",
      h("strong", { text: t.title }),
      h("span", { class: "field-hint", text: ` \u2014 ${facts.filter(Boolean).join(" \xB7 ")}` }),
      next ? h("button", {
        attrs: { type: "button", "data-role": "backlog-advance", "data-task": String(t.id) },
        text: next === "fed" ? "Feed" : "Done",
        on: { click: () => void this.advance(t, next) }
      }) : null,
      h("button", {
        attrs: { type: "button", "data-role": "backlog-delete", "data-task": String(t.id) },
        text: "Delete",
        on: { click: () => {
          if (typeof window === "undefined" || !window.confirm || window.confirm(`Delete #${t.id}?`)) void this.remove(t.id);
        } }
      })
    );
  }
  form() {
    const title = h("input", { attrs: { placeholder: "title", "data-field": "backlog-title" } });
    const objective = h("input", { attrs: { placeholder: "objective (optional)", "data-field": "backlog-objective" } });
    const seats = h("input", { attrs: { placeholder: "eligible seats, comma separated", "data-field": "backlog-seats" } });
    const priority = h("input", { attrs: { type: "number", placeholder: "priority", "data-field": "backlog-priority" } });
    return h(
      "section",
      { class: "seat-add" },
      h("h3", { text: "Add a seat task" }),
      title,
      objective,
      seats,
      priority,
      h("button", {
        attrs: { type: "button", "data-role": "backlog-add" },
        text: "Add task",
        on: { click: () => void this.add(title, objective, seats, priority) }
      })
    );
  }
  async add(title, objective, seats, priority) {
    const n = Number(priority.value.trim());
    const input = {
      title: title.value.trim(),
      objective: objective.value.trim() || void 0,
      eligible_seats: seats.value.split(",").map((s15) => s15.trim()).filter(Boolean),
      // An empty or non-numeric priority is left out, so the server's default applies.
      priority: priority.value.trim() && Number.isFinite(n) ? n : void 0
    };
    await this.run(() => this.deps.createSeatTask(input), (created) => `added #${created.id} ${created.title}`);
  }
  async advance(t, state) {
    await this.run(() => this.deps.setSeatTaskState(t.id, state), (updated) => `#${updated.id} is ${updated.state}`);
  }
  async remove(id) {
    await this.run(() => this.deps.deleteSeatTask(id), () => `deleted #${id}`);
  }
  /** run sends one change, keeps its outcome in msg, then re-reads the list. */
  async run(send2, done) {
    this.msg = "";
    try {
      this.msg = done(await send2());
    } catch (err) {
      this.msg = err instanceof Error ? err.message : String(err);
    }
    await this.load();
  }
};

// web/agentflow/js/seatsterminals.ts
function setText(node, text) {
  if (node.textContent !== text) node.textContent = text;
}
function setHidden(node, hidden) {
  if (node.hasAttribute("hidden") === hidden) return;
  if (hidden) node.setAttribute("hidden", "");
  else node.removeAttribute("hidden");
}
var SeatTerminalWorkspace = class {
  constructor(deps) {
    this.deps = deps;
    this.tabs = [];
    this.activeKey = "";
    this.status = "";
    this.title = h("span", { class: "ui-term-title", text: "Seat terminals", attrs: { "data-role": "seat-terminal-title" } });
    this.state = h("span", { class: "ui-term-status", attrs: { "data-role": "seat-terminal-state" } });
    this.tabBar = h("nav", { class: "seat-terminal-tabs", attrs: { role: "tablist", "data-role": "seat-terminal-tabs", hidden: true } });
    this.meta = h("p", { class: "seat-terminal-meta", attrs: { "data-role": "seat-terminal-meta" } });
    this.notice = h("p", { class: "seat-terminal-notice", attrs: { "data-role": "seat-terminal-status", hidden: true } });
    this.hint = h("p", { class: "seat-terminal-hint", text: "Select a seat to attach its terminal." });
    this.terminalHost = h("div", { class: "seat-terminal-host", attrs: { "data-role": "seat-terminal-host" } });
    this.input = h("input", {
      class: "seat-terminal-input",
      attrs: { type: "text", placeholder: "Send text to the selected seat", "data-role": "seat-terminal-input" }
    });
    this.send = h("button", {
      text: "Send",
      class: "ui-modal-btn ui-modal-btn-primary",
      attrs: { type: "button", "data-role": "seat-terminal-send" },
      on: { click: () => this.sendLine() }
    });
    this.disconnect = h("button", {
      text: "Disconnect",
      class: "ui-modal-btn",
      attrs: { type: "button", "data-role": "seat-terminal-disconnect" },
      on: { click: () => this.disconnectView() }
    });
    this.reattach = h("button", {
      text: "Reattach",
      class: "ui-modal-btn",
      attrs: { type: "button", "data-role": "seat-terminal-reattach" },
      on: { click: () => this.select(this.activeKey, true) }
    });
    this.actions = h("div", { class: "seat-terminal-actions" }, this.reattach, this.disconnect);
    this.closeButton = null;
    this.view = null;
    this.connected = false;
    this.tabButtons = /* @__PURE__ */ new Map();
    const header = h(
      "header",
      { class: "ui-term-header" },
      h("span", { class: "ui-term-dot" }),
      this.title,
      this.state,
      this.tabBar,
      h("span", { class: "ui-term-spacer" }),
      this.actions
    );
    const body = h("div", { class: "ui-term-body seat-terminal-pane" }, this.hint, this.terminalHost);
    const footer = h("footer", { class: "seat-terminal-footer" }, this.input, this.send);
    this.el = h(
      "section",
      { class: "ui-term seat-terminal-workspace", attrs: { "data-role": "seat-terminal-workspace", "data-status": "disconnected" } },
      header,
      this.meta,
      this.notice,
      body,
      footer
    );
    this.input.addEventListener("keydown", (ev) => {
      if (ev.key === "Enter") {
        ev.preventDefault();
        this.sendLine();
      }
    });
    this.updateControls();
  }
  /** isTerminal treats a managed seat's string attach command the same as a boolean flag. */
  isTerminal(tab) {
    const t = tab.terminal;
    if (typeof t === "boolean") return t;
    if (typeof t === "string") return t.trim().length > 0;
    return !!t;
  }
  /** open adds a terminal tab for a seat if missing and selects it, creating its renderer. */
  open(tab) {
    if (!this.tabs.some((t) => t.key === tab.key)) this.tabs = [...this.tabs, tab];
    this.sync(this.tabs);
    this.select(tab.key, true);
  }
  /** Aliases used by callers and tests. */
  openTab(tab) {
    this.open(tab);
  }
  openTerminal(tab) {
    this.open(tab);
  }
  addTab(tab) {
    this.open(tab);
  }
  /** sync updates tabs from lightweight metadata only. It never creates a renderer. */
  sync(tabs) {
    this.tabs = tabs;
    const present = new Set(tabs.map((t) => t.key));
    if (this.activeKey && !present.has(this.activeKey)) {
      this.disposeView();
      this.activeKey = "";
    }
    this.renderTabs();
    if (this.activeKey) {
      const tab = this.activeTab();
      if (tab) this.showTab(tab, false);
      else this.showNone();
    } else {
      this.showNone();
    }
  }
  activeTab() {
    return this.tabs.find((t) => t.key === this.activeKey);
  }
  select(key, force = false) {
    if (!key || !force && key === this.activeKey) return;
    const tab = this.tabs.find((t) => t.key === key);
    if (!tab) return;
    this.disposeView();
    this.activeKey = key;
    this.status = "";
    this.showStatus("");
    this.showTab(tab, true);
    void this.loadMetadata(tab);
  }
  /** loadMetadata enriches a tab after selection without delaying the attach. */
  async loadMetadata(tab) {
    if (!this.deps.metadata) return;
    try {
      const patch = await this.deps.metadata(tab);
      if (this.activeKey !== tab.key) return;
      const live = this.activeTab();
      if (!live) return;
      Object.assign(live, patch);
      this.showTab(live, false);
    } catch {
    }
  }
  showNone() {
    this.activeKey = "";
    this.disposeView();
    setText(this.title, "Seat terminals");
    setText(this.meta, "");
    this.setState("");
    setHidden(this.hint, false);
    setHidden(this.terminalHost, true);
    this.status = "";
    this.showStatus("");
    this.updateControls();
    this.renderTabs();
  }
  showTab(tab, attach) {
    this.activeKey = tab.key;
    const where = tab.session ? ` \xB7 session ${tab.session}` : "";
    const queue = tab.queueFile ? ` \xB7 queue ${tab.queueFile}` : "";
    setText(this.title, tab.callsign);
    setText(this.meta, `${tab.node} \xB7 ${tab.provider ? `Provider ${tab.provider}` : "Provider not configured"} \xB7 ${tab.kind}${where} \xB7 seat ${tab.callsign} \xB7 ${tab.account ? `account ${tab.account}` : "not signed in"}${queue}`);
    this.renderTabs();
    if (!this.isTerminal(tab)) {
      this.disposeView();
      setHidden(this.hint, false);
      setText(this.hint, "This is a GUI-only seat or has no terminal session: use its existing controls.");
      setHidden(this.terminalHost, true);
      this.updateControls();
      return;
    }
    if (!this.deps.factory) {
      this.disposeView();
      setHidden(this.hint, false);
      setText(this.hint, "The terminal renderer is not available on this page.");
      setHidden(this.terminalHost, true);
      this.updateControls();
      return;
    }
    setHidden(this.hint, true);
    setHidden(this.terminalHost, false);
    if (attach || !this.view) {
      replace(this.terminalHost);
      this.view = this.deps.factory(this.terminalHost, this.deps.url(tab), (status, message) => this.onStatus(status, message));
    }
    this.updateControls();
  }
  onStatus(status, message) {
    this.connected = status === "connected";
    this.status = message ? `${status}: ${message}` : status;
    this.setState(status);
    this.showStatus(message ? this.status : "");
    this.updateControls();
  }
  /** setState shows the connection state beside the seat's name; the shared terminal styles read data-status. */
  setState(status) {
    setText(this.state, status);
    this.el.setAttribute("data-status", status || "disconnected");
  }
  /** setCloser adds a Close button to the header that calls fn, or removes it for null. A lightbox hosting the workspace sets it. */
  setCloser(fn2) {
    this.closeButton = fn2 ? h("button", { text: "Close", class: "ui-modal-btn", attrs: { type: "button", "data-role": "seat-terminal-close", "aria-label": "Close terminal" }, on: { click: fn2 } }) : null;
    replace(this.actions, this.reattach, this.disconnect, this.closeButton);
  }
  showStatus(text) {
    setText(this.notice, text);
    setHidden(this.notice, !text);
  }
  renderTabs() {
    const live = new Set(this.tabs.map((t) => t.key));
    for (const [key, node] of this.tabButtons) {
      if (live.has(key)) continue;
      this.tabBar.removeChild(node);
      this.tabButtons.delete(key);
    }
    const counts2 = /* @__PURE__ */ new Map();
    for (const tab of this.tabs) counts2.set(tab.callsign, (counts2.get(tab.callsign) ?? 0) + 1);
    const nodes = this.tabs.map((tab) => {
      let node = this.tabButtons.get(tab.key);
      if (!node) {
        node = h("button", {
          attrs: {
            type: "button",
            role: "tab",
            "data-role": "seat-terminal-tab",
            "data-seat": tab.key,
            title: `${tab.node}: ${tab.session ?? tab.kind}`
          },
          on: { click: () => this.select(tab.key) }
        });
        this.tabButtons.set(tab.key, node);
      }
      const nodeLabel = tab.key.startsWith("local:") ? "this node" : tab.node;
      setText(node, counts2.get(tab.callsign) === 1 ? tab.callsign : `${tab.callsign} (${nodeLabel})`);
      const active2 = tab.key === this.activeKey;
      node.setAttribute("aria-selected", active2 ? "true" : "false");
      node.className = "seat-terminal-tab tab-btn" + (active2 ? " active" : "");
      return node;
    });
    replace(this.tabBar, ...nodes);
    setHidden(this.tabBar, nodes.length < 2);
  }
  sendLine() {
    const text = this.input.value;
    if (!this.view || !this.connected || !this.isTerminal(this.activeTab())) return;
    if (!text.trim()) return;
    this.view.sendLine(text);
    this.input.value = "";
  }
  disconnectView() {
    if (this.view && typeof this.view.disconnect === "function") this.view.disconnect();
    this.connected = false;
    this.setState("disconnected");
    this.updateControls();
    this.showStatus("disconnected; the seat session keeps running");
  }
  updateControls() {
    const tab = this.activeTab();
    const term = tab ? this.isTerminal(tab) : false;
    const live = term && !!this.view && this.connected;
    this.input.disabled = !live;
    this.send.disabled = !live;
    this.disconnect.disabled = !live;
    this.reattach.disabled = !term;
  }
  disposeView() {
    this.view?.dispose();
    this.view = null;
    this.connected = false;
  }
  /** close detaches the current viewer without killing the underlying session. */
  close() {
    this.disconnectView();
  }
  /** closeTab is an alias used by callers that think in tabs. */
  closeTab() {
    this.disconnectView();
  }
  /** detach leaves the session running and drops only the viewer. */
  detach() {
    this.disconnectView();
  }
  destroy() {
    this.disposeView();
    this.el.remove();
  }
};

// ../../../../../../node_modules/@xterm/xterm/lib/xterm.mjs
var zs = Object.defineProperty;
var Rl = Object.getOwnPropertyDescriptor;
var Ll = (s15, t) => {
  for (var e in t) zs(s15, e, { get: t[e], enumerable: true });
};
var M = (s15, t, e, i) => {
  for (var r = i > 1 ? void 0 : i ? Rl(t, e) : t, n = s15.length - 1, o2; n >= 0; n--) (o2 = s15[n]) && (r = (i ? o2(t, e, r) : o2(r)) || r);
  return i && r && zs(t, e, r), r;
};
var S = (s15, t) => (e, i) => t(e, i, s15);
var Gs = "Terminal input";
var mi = { get: () => Gs, set: (s15) => Gs = s15 };
var $s = "Too much output to announce, navigate to rows manually to read";
var _i = { get: () => $s, set: (s15) => $s = s15 };
function Al(s15) {
  return s15.replace(/\r?\n/g, "\r");
}
function kl(s15, t) {
  return t ? "\x1B[200~" + s15 + "\x1B[201~" : s15;
}
function Vs(s15, t) {
  s15.clipboardData && s15.clipboardData.setData("text/plain", t.selectionText), s15.preventDefault();
}
function qs(s15, t, e, i) {
  if (s15.stopPropagation(), s15.clipboardData) {
    let r = s15.clipboardData.getData("text/plain");
    Cn(r, t, e, i);
  }
}
function Cn(s15, t, e, i) {
  s15 = Al(s15), s15 = kl(s15, e.decPrivateModes.bracketedPasteMode && i.rawOptions.ignoreBracketedPasteMode !== true), e.triggerDataEvent(s15, true), t.value = "";
}
function Mn(s15, t, e) {
  let i = e.getBoundingClientRect(), r = s15.clientX - i.left - 10, n = s15.clientY - i.top - 10;
  t.style.width = "20px", t.style.height = "20px", t.style.left = `${r}px`, t.style.top = `${n}px`, t.style.zIndex = "1000", t.focus();
}
function Pn(s15, t, e, i, r) {
  Mn(s15, t, e), r && i.rightClickSelect(s15), t.value = i.selectionText, t.select();
}
function Ce(s15) {
  return s15 > 65535 ? (s15 -= 65536, String.fromCharCode((s15 >> 10) + 55296) + String.fromCharCode(s15 % 1024 + 56320)) : String.fromCharCode(s15);
}
function It(s15, t = 0, e = s15.length) {
  let i = "";
  for (let r = t; r < e; ++r) {
    let n = s15[r];
    n > 65535 ? (n -= 65536, i += String.fromCharCode((n >> 10) + 55296) + String.fromCharCode(n % 1024 + 56320)) : i += String.fromCharCode(n);
  }
  return i;
}
var er = class {
  constructor() {
    this._interim = 0;
  }
  clear() {
    this._interim = 0;
  }
  decode(t, e) {
    let i = t.length;
    if (!i) return 0;
    let r = 0, n = 0;
    if (this._interim) {
      let o2 = t.charCodeAt(n++);
      56320 <= o2 && o2 <= 57343 ? e[r++] = (this._interim - 55296) * 1024 + o2 - 56320 + 65536 : (e[r++] = this._interim, e[r++] = o2), this._interim = 0;
    }
    for (let o2 = n; o2 < i; ++o2) {
      let l = t.charCodeAt(o2);
      if (55296 <= l && l <= 56319) {
        if (++o2 >= i) return this._interim = l, r;
        let a = t.charCodeAt(o2);
        56320 <= a && a <= 57343 ? e[r++] = (l - 55296) * 1024 + a - 56320 + 65536 : (e[r++] = l, e[r++] = a);
        continue;
      }
      l !== 65279 && (e[r++] = l);
    }
    return r;
  }
};
var tr = class {
  constructor() {
    this.interim = new Uint8Array(3);
  }
  clear() {
    this.interim.fill(0);
  }
  decode(t, e) {
    let i = t.length;
    if (!i) return 0;
    let r = 0, n, o2, l, a, u = 0, h3 = 0;
    if (this.interim[0]) {
      let _2 = false, p = this.interim[0];
      p &= (p & 224) === 192 ? 31 : (p & 240) === 224 ? 15 : 7;
      let m = 0, f;
      for (; (f = this.interim[++m] & 63) && m < 4; ) p <<= 6, p |= f;
      let A = (this.interim[0] & 224) === 192 ? 2 : (this.interim[0] & 240) === 224 ? 3 : 4, R = A - m;
      for (; h3 < R; ) {
        if (h3 >= i) return 0;
        if (f = t[h3++], (f & 192) !== 128) {
          h3--, _2 = true;
          break;
        } else this.interim[m++] = f, p <<= 6, p |= f & 63;
      }
      _2 || (A === 2 ? p < 128 ? h3-- : e[r++] = p : A === 3 ? p < 2048 || p >= 55296 && p <= 57343 || p === 65279 || (e[r++] = p) : p < 65536 || p > 1114111 || (e[r++] = p)), this.interim.fill(0);
    }
    let c = i - 4, d = h3;
    for (; d < i; ) {
      for (; d < c && !((n = t[d]) & 128) && !((o2 = t[d + 1]) & 128) && !((l = t[d + 2]) & 128) && !((a = t[d + 3]) & 128); ) e[r++] = n, e[r++] = o2, e[r++] = l, e[r++] = a, d += 4;
      if (n = t[d++], n < 128) e[r++] = n;
      else if ((n & 224) === 192) {
        if (d >= i) return this.interim[0] = n, r;
        if (o2 = t[d++], (o2 & 192) !== 128) {
          d--;
          continue;
        }
        if (u = (n & 31) << 6 | o2 & 63, u < 128) {
          d--;
          continue;
        }
        e[r++] = u;
      } else if ((n & 240) === 224) {
        if (d >= i) return this.interim[0] = n, r;
        if (o2 = t[d++], (o2 & 192) !== 128) {
          d--;
          continue;
        }
        if (d >= i) return this.interim[0] = n, this.interim[1] = o2, r;
        if (l = t[d++], (l & 192) !== 128) {
          d--;
          continue;
        }
        if (u = (n & 15) << 12 | (o2 & 63) << 6 | l & 63, u < 2048 || u >= 55296 && u <= 57343 || u === 65279) continue;
        e[r++] = u;
      } else if ((n & 248) === 240) {
        if (d >= i) return this.interim[0] = n, r;
        if (o2 = t[d++], (o2 & 192) !== 128) {
          d--;
          continue;
        }
        if (d >= i) return this.interim[0] = n, this.interim[1] = o2, r;
        if (l = t[d++], (l & 192) !== 128) {
          d--;
          continue;
        }
        if (d >= i) return this.interim[0] = n, this.interim[1] = o2, this.interim[2] = l, r;
        if (a = t[d++], (a & 192) !== 128) {
          d--;
          continue;
        }
        if (u = (n & 7) << 18 | (o2 & 63) << 12 | (l & 63) << 6 | a & 63, u < 65536 || u > 1114111) continue;
        e[r++] = u;
      }
    }
    return r;
  }
};
var ir = "";
var we = " ";
var De = class s {
  constructor() {
    this.fg = 0;
    this.bg = 0;
    this.extended = new rt();
  }
  static toColorRGB(t) {
    return [t >>> 16 & 255, t >>> 8 & 255, t & 255];
  }
  static fromColorRGB(t) {
    return (t[0] & 255) << 16 | (t[1] & 255) << 8 | t[2] & 255;
  }
  clone() {
    let t = new s();
    return t.fg = this.fg, t.bg = this.bg, t.extended = this.extended.clone(), t;
  }
  isInverse() {
    return this.fg & 67108864;
  }
  isBold() {
    return this.fg & 134217728;
  }
  isUnderline() {
    return this.hasExtendedAttrs() && this.extended.underlineStyle !== 0 ? 1 : this.fg & 268435456;
  }
  isBlink() {
    return this.fg & 536870912;
  }
  isInvisible() {
    return this.fg & 1073741824;
  }
  isItalic() {
    return this.bg & 67108864;
  }
  isDim() {
    return this.bg & 134217728;
  }
  isStrikethrough() {
    return this.fg & 2147483648;
  }
  isProtected() {
    return this.bg & 536870912;
  }
  isOverline() {
    return this.bg & 1073741824;
  }
  getFgColorMode() {
    return this.fg & 50331648;
  }
  getBgColorMode() {
    return this.bg & 50331648;
  }
  isFgRGB() {
    return (this.fg & 50331648) === 50331648;
  }
  isBgRGB() {
    return (this.bg & 50331648) === 50331648;
  }
  isFgPalette() {
    return (this.fg & 50331648) === 16777216 || (this.fg & 50331648) === 33554432;
  }
  isBgPalette() {
    return (this.bg & 50331648) === 16777216 || (this.bg & 50331648) === 33554432;
  }
  isFgDefault() {
    return (this.fg & 50331648) === 0;
  }
  isBgDefault() {
    return (this.bg & 50331648) === 0;
  }
  isAttributeDefault() {
    return this.fg === 0 && this.bg === 0;
  }
  getFgColor() {
    switch (this.fg & 50331648) {
      case 16777216:
      case 33554432:
        return this.fg & 255;
      case 50331648:
        return this.fg & 16777215;
      default:
        return -1;
    }
  }
  getBgColor() {
    switch (this.bg & 50331648) {
      case 16777216:
      case 33554432:
        return this.bg & 255;
      case 50331648:
        return this.bg & 16777215;
      default:
        return -1;
    }
  }
  hasExtendedAttrs() {
    return this.bg & 268435456;
  }
  updateExtended() {
    this.extended.isEmpty() ? this.bg &= -268435457 : this.bg |= 268435456;
  }
  getUnderlineColor() {
    if (this.bg & 268435456 && ~this.extended.underlineColor) switch (this.extended.underlineColor & 50331648) {
      case 16777216:
      case 33554432:
        return this.extended.underlineColor & 255;
      case 50331648:
        return this.extended.underlineColor & 16777215;
      default:
        return this.getFgColor();
    }
    return this.getFgColor();
  }
  getUnderlineColorMode() {
    return this.bg & 268435456 && ~this.extended.underlineColor ? this.extended.underlineColor & 50331648 : this.getFgColorMode();
  }
  isUnderlineColorRGB() {
    return this.bg & 268435456 && ~this.extended.underlineColor ? (this.extended.underlineColor & 50331648) === 50331648 : this.isFgRGB();
  }
  isUnderlineColorPalette() {
    return this.bg & 268435456 && ~this.extended.underlineColor ? (this.extended.underlineColor & 50331648) === 16777216 || (this.extended.underlineColor & 50331648) === 33554432 : this.isFgPalette();
  }
  isUnderlineColorDefault() {
    return this.bg & 268435456 && ~this.extended.underlineColor ? (this.extended.underlineColor & 50331648) === 0 : this.isFgDefault();
  }
  getUnderlineStyle() {
    return this.fg & 268435456 ? this.bg & 268435456 ? this.extended.underlineStyle : 1 : 0;
  }
  getUnderlineVariantOffset() {
    return this.extended.underlineVariantOffset;
  }
};
var rt = class s2 {
  constructor(t = 0, e = 0) {
    this._ext = 0;
    this._urlId = 0;
    this._ext = t, this._urlId = e;
  }
  get ext() {
    return this._urlId ? this._ext & -469762049 | this.underlineStyle << 26 : this._ext;
  }
  set ext(t) {
    this._ext = t;
  }
  get underlineStyle() {
    return this._urlId ? 5 : (this._ext & 469762048) >> 26;
  }
  set underlineStyle(t) {
    this._ext &= -469762049, this._ext |= t << 26 & 469762048;
  }
  get underlineColor() {
    return this._ext & 67108863;
  }
  set underlineColor(t) {
    this._ext &= -67108864, this._ext |= t & 67108863;
  }
  get urlId() {
    return this._urlId;
  }
  set urlId(t) {
    this._urlId = t;
  }
  get underlineVariantOffset() {
    let t = (this._ext & 3758096384) >> 29;
    return t < 0 ? t ^ 4294967288 : t;
  }
  set underlineVariantOffset(t) {
    this._ext &= 536870911, this._ext |= t << 29 & 3758096384;
  }
  clone() {
    return new s2(this._ext, this._urlId);
  }
  isEmpty() {
    return this.underlineStyle === 0 && this._urlId === 0;
  }
};
var q = class s3 extends De {
  constructor() {
    super(...arguments);
    this.content = 0;
    this.fg = 0;
    this.bg = 0;
    this.extended = new rt();
    this.combinedData = "";
  }
  static fromCharData(e) {
    let i = new s3();
    return i.setFromCharData(e), i;
  }
  isCombined() {
    return this.content & 2097152;
  }
  getWidth() {
    return this.content >> 22;
  }
  getChars() {
    return this.content & 2097152 ? this.combinedData : this.content & 2097151 ? Ce(this.content & 2097151) : "";
  }
  getCode() {
    return this.isCombined() ? this.combinedData.charCodeAt(this.combinedData.length - 1) : this.content & 2097151;
  }
  setFromCharData(e) {
    this.fg = e[0], this.bg = 0;
    let i = false;
    if (e[1].length > 2) i = true;
    else if (e[1].length === 2) {
      let r = e[1].charCodeAt(0);
      if (55296 <= r && r <= 56319) {
        let n = e[1].charCodeAt(1);
        56320 <= n && n <= 57343 ? this.content = (r - 55296) * 1024 + n - 56320 + 65536 | e[2] << 22 : i = true;
      } else i = true;
    } else this.content = e[1].charCodeAt(0) | e[2] << 22;
    i && (this.combinedData = e[1], this.content = 2097152 | e[2] << 22);
  }
  getAsCharData() {
    return [this.fg, this.getChars(), this.getWidth(), this.getCode()];
  }
};
var js = "di$target";
var Hn = "di$dependencies";
var Fn = /* @__PURE__ */ new Map();
function Xs(s15) {
  return s15[Hn] || [];
}
function ie(s15) {
  if (Fn.has(s15)) return Fn.get(s15);
  let t = function(e, i, r) {
    if (arguments.length !== 3) throw new Error("@IServiceName-decorator can only be used to decorate a parameter");
    Pl(t, e, r);
  };
  return t._id = s15, Fn.set(s15, t), t;
}
function Pl(s15, t, e) {
  t[js] === t ? t[Hn].push({ id: s15, index: e }) : (t[Hn] = [{ id: s15, index: e }], t[js] = t);
}
var F = ie("BufferService");
var rr = ie("CoreMouseService");
var ge = ie("CoreService");
var Zs = ie("CharsetService");
var xt = ie("InstantiationService");
var nr = ie("LogService");
var H = ie("OptionsService");
var sr = ie("OscLinkService");
var Js = ie("UnicodeService");
var Be = ie("DecorationService");
var wt = class {
  constructor(t, e, i) {
    this._bufferService = t;
    this._optionsService = e;
    this._oscLinkService = i;
  }
  provideLinks(t, e) {
    let i = this._bufferService.buffer.lines.get(t - 1);
    if (!i) {
      e(void 0);
      return;
    }
    let r = [], n = this._optionsService.rawOptions.linkHandler, o2 = new q(), l = i.getTrimmedLength(), a = -1, u = -1, h3 = false;
    for (let c = 0; c < l; c++) if (!(u === -1 && !i.hasContent(c))) {
      if (i.loadCell(c, o2), o2.hasExtendedAttrs() && o2.extended.urlId) if (u === -1) {
        u = c, a = o2.extended.urlId;
        continue;
      } else h3 = o2.extended.urlId !== a;
      else u !== -1 && (h3 = true);
      if (h3 || u !== -1 && c === l - 1) {
        let d = this._oscLinkService.getLinkData(a)?.uri;
        if (d) {
          let _2 = { start: { x: u + 1, y: t }, end: { x: c + (!h3 && c === l - 1 ? 1 : 0), y: t } }, p = false;
          if (!n?.allowNonHttpProtocols) try {
            let m = new URL(d);
            ["http:", "https:"].includes(m.protocol) || (p = true);
          } catch {
            p = true;
          }
          p || r.push({ text: d, range: _2, activate: (m, f) => n ? n.activate(m, f, _2) : Ol(m, f), hover: (m, f) => n?.hover?.(m, f, _2), leave: (m, f) => n?.leave?.(m, f, _2) });
        }
        h3 = false, o2.hasExtendedAttrs() && o2.extended.urlId ? (u = c, a = o2.extended.urlId) : (u = -1, a = -1);
      }
    }
    e(r);
  }
};
wt = M([S(0, F), S(1, H), S(2, sr)], wt);
function Ol(s15, t) {
  if (confirm(`Do you want to navigate to ${t}?

WARNING: This link could potentially be dangerous`)) {
    let i = window.open();
    if (i) {
      try {
        i.opener = null;
      } catch {
      }
      i.location.href = t;
    } else console.warn("Opening link blocked as opener could not be cleared");
  }
}
var nt = ie("CharSizeService");
var ae = ie("CoreBrowserService");
var Dt = ie("MouseService");
var ce = ie("RenderService");
var Qs = ie("SelectionService");
var or = ie("CharacterJoinerService");
var Re = ie("ThemeService");
var lr = ie("LinkProviderService");
var Wn = class {
  constructor() {
    this.listeners = [], this.unexpectedErrorHandler = function(t) {
      setTimeout(() => {
        throw t.stack ? ar.isErrorNoTelemetry(t) ? new ar(t.message + `

` + t.stack) : new Error(t.message + `

` + t.stack) : t;
      }, 0);
    };
  }
  addListener(t) {
    return this.listeners.push(t), () => {
      this._removeListener(t);
    };
  }
  emit(t) {
    this.listeners.forEach((e) => {
      e(t);
    });
  }
  _removeListener(t) {
    this.listeners.splice(this.listeners.indexOf(t), 1);
  }
  setUnexpectedErrorHandler(t) {
    this.unexpectedErrorHandler = t;
  }
  getUnexpectedErrorHandler() {
    return this.unexpectedErrorHandler;
  }
  onUnexpectedError(t) {
    this.unexpectedErrorHandler(t), this.emit(t);
  }
  onUnexpectedExternalError(t) {
    this.unexpectedErrorHandler(t);
  }
};
var Bl = new Wn();
function Lt(s15) {
  Nl(s15) || Bl.onUnexpectedError(s15);
}
var Un = "Canceled";
function Nl(s15) {
  return s15 instanceof bi ? true : s15 instanceof Error && s15.name === Un && s15.message === Un;
}
var bi = class extends Error {
  constructor() {
    super(Un), this.name = this.message;
  }
};
function eo(s15) {
  return s15 ? new Error(`Illegal argument: ${s15}`) : new Error("Illegal argument");
}
var ar = class s4 extends Error {
  constructor(t) {
    super(t), this.name = "CodeExpectedError";
  }
  static fromError(t) {
    if (t instanceof s4) return t;
    let e = new s4();
    return e.message = t.message, e.stack = t.stack, e;
  }
  static isErrorNoTelemetry(t) {
    return t.name === "CodeExpectedError";
  }
};
var Rt = class s5 extends Error {
  constructor(t) {
    super(t || "An unexpected bug occurred."), Object.setPrototypeOf(this, s5.prototype);
  }
};
function Fl(s15, t, e = 0, i = s15.length) {
  let r = e, n = i;
  for (; r < n; ) {
    let o2 = Math.floor((r + n) / 2);
    t(s15[o2]) ? r = o2 + 1 : n = o2;
  }
  return r - 1;
}
var cr = class cr2 {
  constructor(t) {
    this._array = t;
    this._findLastMonotonousLastIdx = 0;
  }
  findLastMonotonous(t) {
    if (cr2.assertInvariants) {
      if (this._prevFindLastPredicate) {
        for (let i of this._array) if (this._prevFindLastPredicate(i) && !t(i)) throw new Error("MonotonousArray: current predicate must be weaker than (or equal to) the previous predicate.");
      }
      this._prevFindLastPredicate = t;
    }
    let e = Fl(this._array, t, this._findLastMonotonousLastIdx);
    return this._findLastMonotonousLastIdx = e + 1, e === -1 ? void 0 : this._array[e];
  }
};
cr.assertInvariants = false;
function Se(s15, t = 0) {
  return s15[s15.length - (1 + t)];
}
var ro;
((l) => {
  function s15(a) {
    return a < 0;
  }
  l.isLessThan = s15;
  function t(a) {
    return a <= 0;
  }
  l.isLessThanOrEqual = t;
  function e(a) {
    return a > 0;
  }
  l.isGreaterThan = e;
  function i(a) {
    return a === 0;
  }
  l.isNeitherLessOrGreaterThan = i, l.greaterThan = 1, l.lessThan = -1, l.neitherLessOrGreaterThan = 0;
})(ro || (ro = {}));
function no(s15, t) {
  return (e, i) => t(s15(e), s15(i));
}
var so = (s15, t) => s15 - t;
var At = class At2 {
  constructor(t) {
    this.iterate = t;
  }
  forEach(t) {
    this.iterate((e) => (t(e), true));
  }
  toArray() {
    let t = [];
    return this.iterate((e) => (t.push(e), true)), t;
  }
  filter(t) {
    return new At2((e) => this.iterate((i) => t(i) ? e(i) : true));
  }
  map(t) {
    return new At2((e) => this.iterate((i) => e(t(i))));
  }
  some(t) {
    let e = false;
    return this.iterate((i) => (e = t(i), !e)), e;
  }
  findFirst(t) {
    let e;
    return this.iterate((i) => t(i) ? (e = i, false) : true), e;
  }
  findLast(t) {
    let e;
    return this.iterate((i) => (t(i) && (e = i), true)), e;
  }
  findLastMaxBy(t) {
    let e, i = true;
    return this.iterate((r) => ((i || ro.isGreaterThan(t(r, e))) && (i = false, e = r), true)), e;
  }
};
At.empty = new At((t) => {
});
function co(s15, t) {
  let e = /* @__PURE__ */ Object.create(null);
  for (let i of s15) {
    let r = t(i), n = e[r];
    n || (n = e[r] = []), n.push(i);
  }
  return e;
}
var lo;
var ao;
var oo = class {
  constructor(t, e) {
    this.toKey = e;
    this._map = /* @__PURE__ */ new Map();
    this[lo] = "SetWithKey";
    for (let i of t) this.add(i);
  }
  get size() {
    return this._map.size;
  }
  add(t) {
    let e = this.toKey(t);
    return this._map.set(e, t), this;
  }
  delete(t) {
    return this._map.delete(this.toKey(t));
  }
  has(t) {
    return this._map.has(this.toKey(t));
  }
  *entries() {
    for (let t of this._map.values()) yield [t, t];
  }
  keys() {
    return this.values();
  }
  *values() {
    for (let t of this._map.values()) yield t;
  }
  clear() {
    this._map.clear();
  }
  forEach(t, e) {
    this._map.forEach((i) => t.call(e, i, i, this));
  }
  [(ao = Symbol.iterator, lo = Symbol.toStringTag, ao)]() {
    return this.values();
  }
};
var ur = class {
  constructor() {
    this.map = /* @__PURE__ */ new Map();
  }
  add(t, e) {
    let i = this.map.get(t);
    i || (i = /* @__PURE__ */ new Set(), this.map.set(t, i)), i.add(e);
  }
  delete(t, e) {
    let i = this.map.get(t);
    i && (i.delete(e), i.size === 0 && this.map.delete(t));
  }
  forEach(t, e) {
    let i = this.map.get(t);
    i && i.forEach(e);
  }
  get(t) {
    let e = this.map.get(t);
    return e || /* @__PURE__ */ new Set();
  }
};
function Kn(s15, t) {
  let e = this, i = false, r;
  return function() {
    if (i) return r;
    if (i = true, t) try {
      r = s15.apply(e, arguments);
    } finally {
      t();
    }
    else r = s15.apply(e, arguments);
    return r;
  };
}
var zn;
((O) => {
  function s15(I) {
    return I && typeof I == "object" && typeof I[Symbol.iterator] == "function";
  }
  O.is = s15;
  let t = Object.freeze([]);
  function e() {
    return t;
  }
  O.empty = e;
  function* i(I) {
    yield I;
  }
  O.single = i;
  function r(I) {
    return s15(I) ? I : i(I);
  }
  O.wrap = r;
  function n(I) {
    return I || t;
  }
  O.from = n;
  function* o2(I) {
    for (let k = I.length - 1; k >= 0; k--) yield I[k];
  }
  O.reverse = o2;
  function l(I) {
    return !I || I[Symbol.iterator]().next().done === true;
  }
  O.isEmpty = l;
  function a(I) {
    return I[Symbol.iterator]().next().value;
  }
  O.first = a;
  function u(I, k) {
    let P = 0;
    for (let oe of I) if (k(oe, P++)) return true;
    return false;
  }
  O.some = u;
  function h3(I, k) {
    for (let P of I) if (k(P)) return P;
  }
  O.find = h3;
  function* c(I, k) {
    for (let P of I) k(P) && (yield P);
  }
  O.filter = c;
  function* d(I, k) {
    let P = 0;
    for (let oe of I) yield k(oe, P++);
  }
  O.map = d;
  function* _2(I, k) {
    let P = 0;
    for (let oe of I) yield* k(oe, P++);
  }
  O.flatMap = _2;
  function* p(...I) {
    for (let k of I) yield* k;
  }
  O.concat = p;
  function m(I, k, P) {
    let oe = P;
    for (let Me of I) oe = k(oe, Me);
    return oe;
  }
  O.reduce = m;
  function* f(I, k, P = I.length) {
    for (k < 0 && (k += I.length), P < 0 ? P += I.length : P > I.length && (P = I.length); k < P; k++) yield I[k];
  }
  O.slice = f;
  function A(I, k = Number.POSITIVE_INFINITY) {
    let P = [];
    if (k === 0) return [P, I];
    let oe = I[Symbol.iterator]();
    for (let Me = 0; Me < k; Me++) {
      let Pe = oe.next();
      if (Pe.done) return [P, O.empty()];
      P.push(Pe.value);
    }
    return [P, { [Symbol.iterator]() {
      return oe;
    } }];
  }
  O.consume = A;
  async function R(I) {
    let k = [];
    for await (let P of I) k.push(P);
    return Promise.resolve(k);
  }
  O.asyncToArray = R;
})(zn || (zn = {}));
var Wl = false;
var dt = null;
var hr = class hr2 {
  constructor() {
    this.livingDisposables = /* @__PURE__ */ new Map();
  }
  getDisposableData(t) {
    let e = this.livingDisposables.get(t);
    return e || (e = { parent: null, source: null, isSingleton: false, value: t, idx: hr2.idx++ }, this.livingDisposables.set(t, e)), e;
  }
  trackDisposable(t) {
    let e = this.getDisposableData(t);
    e.source || (e.source = new Error().stack);
  }
  setParent(t, e) {
    let i = this.getDisposableData(t);
    i.parent = e;
  }
  markAsDisposed(t) {
    this.livingDisposables.delete(t);
  }
  markAsSingleton(t) {
    this.getDisposableData(t).isSingleton = true;
  }
  getRootParent(t, e) {
    let i = e.get(t);
    if (i) return i;
    let r = t.parent ? this.getRootParent(this.getDisposableData(t.parent), e) : t;
    return e.set(t, r), r;
  }
  getTrackedDisposables() {
    let t = /* @__PURE__ */ new Map();
    return [...this.livingDisposables.entries()].filter(([, i]) => i.source !== null && !this.getRootParent(i, t).isSingleton).flatMap(([i]) => i);
  }
  computeLeakingDisposables(t = 10, e) {
    let i;
    if (e) i = e;
    else {
      let a = /* @__PURE__ */ new Map(), u = [...this.livingDisposables.values()].filter((c) => c.source !== null && !this.getRootParent(c, a).isSingleton);
      if (u.length === 0) return;
      let h3 = new Set(u.map((c) => c.value));
      if (i = u.filter((c) => !(c.parent && h3.has(c.parent))), i.length === 0) throw new Error("There are cyclic diposable chains!");
    }
    if (!i) return;
    function r(a) {
      function u(c, d) {
        for (; c.length > 0 && d.some((_2) => typeof _2 == "string" ? _2 === c[0] : c[0].match(_2)); ) c.shift();
      }
      let h3 = a.source.split(`
`).map((c) => c.trim().replace("at ", "")).filter((c) => c !== "");
      return u(h3, ["Error", /^trackDisposable \(.*\)$/, /^DisposableTracker.trackDisposable \(.*\)$/]), h3.reverse();
    }
    let n = new ur();
    for (let a of i) {
      let u = r(a);
      for (let h3 = 0; h3 <= u.length; h3++) n.add(u.slice(0, h3).join(`
`), a);
    }
    i.sort(no((a) => a.idx, so));
    let o2 = "", l = 0;
    for (let a of i.slice(0, t)) {
      l++;
      let u = r(a), h3 = [];
      for (let c = 0; c < u.length; c++) {
        let d = u[c];
        d = `(shared with ${n.get(u.slice(0, c + 1).join(`
`)).size}/${i.length} leaks) at ${d}`;
        let p = n.get(u.slice(0, c).join(`
`)), m = co([...p].map((f) => r(f)[c]), (f) => f);
        delete m[u[c]];
        for (let [f, A] of Object.entries(m)) h3.unshift(`    - stacktraces of ${A.length} other leaks continue with ${f}`);
        h3.unshift(d);
      }
      o2 += `


==================== Leaking disposable ${l}/${i.length}: ${a.value.constructor.name} ====================
${h3.join(`
`)}
============================================================

`;
    }
    return i.length > t && (o2 += `


... and ${i.length - t} more leaking disposables

`), { leaks: i, details: o2 };
  }
};
hr.idx = 0;
function Ul(s15) {
  dt = s15;
}
if (Wl) {
  let s15 = "__is_disposable_tracked__";
  Ul(new class {
    trackDisposable(t) {
      let e = new Error("Potentially leaked disposable").stack;
      setTimeout(() => {
        t[s15] || console.log(e);
      }, 3e3);
    }
    setParent(t, e) {
      if (t && t !== D.None) try {
        t[s15] = true;
      } catch {
      }
    }
    markAsDisposed(t) {
      if (t && t !== D.None) try {
        t[s15] = true;
      } catch {
      }
    }
    markAsSingleton(t) {
    }
  }());
}
function fr(s15) {
  return dt?.trackDisposable(s15), s15;
}
function pr(s15) {
  dt?.markAsDisposed(s15);
}
function vi(s15, t) {
  dt?.setParent(s15, t);
}
function Kl(s15, t) {
  if (dt) for (let e of s15) dt.setParent(e, t);
}
function Gn(s15) {
  return dt?.markAsSingleton(s15), s15;
}
function Ne(s15) {
  if (zn.is(s15)) {
    let t = [];
    for (let e of s15) if (e) try {
      e.dispose();
    } catch (i) {
      t.push(i);
    }
    if (t.length === 1) throw t[0];
    if (t.length > 1) throw new AggregateError(t, "Encountered errors while disposing of store");
    return Array.isArray(s15) ? [] : s15;
  } else if (s15) return s15.dispose(), s15;
}
function ho(...s15) {
  let t = C(() => Ne(s15));
  return Kl(s15, t), t;
}
function C(s15) {
  let t = fr({ dispose: Kn(() => {
    pr(t), s15();
  }) });
  return t;
}
var dr = class dr2 {
  constructor() {
    this._toDispose = /* @__PURE__ */ new Set();
    this._isDisposed = false;
    fr(this);
  }
  dispose() {
    this._isDisposed || (pr(this), this._isDisposed = true, this.clear());
  }
  get isDisposed() {
    return this._isDisposed;
  }
  clear() {
    if (this._toDispose.size !== 0) try {
      Ne(this._toDispose);
    } finally {
      this._toDispose.clear();
    }
  }
  add(t) {
    if (!t) return t;
    if (t === this) throw new Error("Cannot register a disposable on itself!");
    return vi(t, this), this._isDisposed ? dr2.DISABLE_DISPOSED_WARNING || console.warn(new Error("Trying to add a disposable to a DisposableStore that has already been disposed of. The added object will be leaked!").stack) : this._toDispose.add(t), t;
  }
  delete(t) {
    if (t) {
      if (t === this) throw new Error("Cannot dispose a disposable on itself!");
      this._toDispose.delete(t), t.dispose();
    }
  }
  deleteAndLeak(t) {
    t && this._toDispose.has(t) && (this._toDispose.delete(t), vi(t, null));
  }
};
dr.DISABLE_DISPOSED_WARNING = false;
var Ee = dr;
var D = class {
  constructor() {
    this._store = new Ee();
    fr(this), vi(this._store, this);
  }
  dispose() {
    pr(this), this._store.dispose();
  }
  _register(t) {
    if (t === this) throw new Error("Cannot register a disposable on itself!");
    return this._store.add(t);
  }
};
D.None = Object.freeze({ dispose() {
} });
var ye = class {
  constructor() {
    this._isDisposed = false;
    fr(this);
  }
  get value() {
    return this._isDisposed ? void 0 : this._value;
  }
  set value(t) {
    this._isDisposed || t === this._value || (this._value?.dispose(), t && vi(t, this), this._value = t);
  }
  clear() {
    this.value = void 0;
  }
  dispose() {
    this._isDisposed = true, pr(this), this._value?.dispose(), this._value = void 0;
  }
  clearAndLeak() {
    let t = this._value;
    return this._value = void 0, t && vi(t, null), t;
  }
};
var fe = typeof window == "object" ? window : globalThis;
var kt = class kt2 {
  constructor(t) {
    this.element = t, this.next = kt2.Undefined, this.prev = kt2.Undefined;
  }
};
kt.Undefined = new kt(void 0);
var G = kt;
var Ct = class {
  constructor() {
    this._first = G.Undefined;
    this._last = G.Undefined;
    this._size = 0;
  }
  get size() {
    return this._size;
  }
  isEmpty() {
    return this._first === G.Undefined;
  }
  clear() {
    let t = this._first;
    for (; t !== G.Undefined; ) {
      let e = t.next;
      t.prev = G.Undefined, t.next = G.Undefined, t = e;
    }
    this._first = G.Undefined, this._last = G.Undefined, this._size = 0;
  }
  unshift(t) {
    return this._insert(t, false);
  }
  push(t) {
    return this._insert(t, true);
  }
  _insert(t, e) {
    let i = new G(t);
    if (this._first === G.Undefined) this._first = i, this._last = i;
    else if (e) {
      let n = this._last;
      this._last = i, i.prev = n, n.next = i;
    } else {
      let n = this._first;
      this._first = i, i.next = n, n.prev = i;
    }
    this._size += 1;
    let r = false;
    return () => {
      r || (r = true, this._remove(i));
    };
  }
  shift() {
    if (this._first !== G.Undefined) {
      let t = this._first.element;
      return this._remove(this._first), t;
    }
  }
  pop() {
    if (this._last !== G.Undefined) {
      let t = this._last.element;
      return this._remove(this._last), t;
    }
  }
  _remove(t) {
    if (t.prev !== G.Undefined && t.next !== G.Undefined) {
      let e = t.prev;
      e.next = t.next, t.next.prev = e;
    } else t.prev === G.Undefined && t.next === G.Undefined ? (this._first = G.Undefined, this._last = G.Undefined) : t.next === G.Undefined ? (this._last = this._last.prev, this._last.next = G.Undefined) : t.prev === G.Undefined && (this._first = this._first.next, this._first.prev = G.Undefined);
    this._size -= 1;
  }
  *[Symbol.iterator]() {
    let t = this._first;
    for (; t !== G.Undefined; ) yield t.element, t = t.next;
  }
};
var zl = globalThis.performance && typeof globalThis.performance.now == "function";
var mr = class s6 {
  static create(t) {
    return new s6(t);
  }
  constructor(t) {
    this._now = zl && t === false ? Date.now : globalThis.performance.now.bind(globalThis.performance), this._startTime = this._now(), this._stopTime = -1;
  }
  stop() {
    this._stopTime = this._now();
  }
  reset() {
    this._startTime = this._now(), this._stopTime = -1;
  }
  elapsed() {
    return this._stopTime !== -1 ? this._stopTime - this._startTime : this._now() - this._startTime;
  }
};
var Gl = false;
var fo = false;
var $l = false;
var $;
((Qe) => {
  Qe.None = () => D.None;
  function t(y) {
    if ($l) {
      let { onDidAddListener: T } = y, g = gi.create(), w = 0;
      y.onDidAddListener = () => {
        ++w === 2 && (console.warn("snapshotted emitter LIKELY used public and SHOULD HAVE BEEN created with DisposableStore. snapshotted here"), g.print()), T?.();
      };
    }
  }
  function e(y, T) {
    return d(y, () => {
    }, 0, void 0, true, void 0, T);
  }
  Qe.defer = e;
  function i(y) {
    return (T, g = null, w) => {
      let E = false, x;
      return x = y((N) => {
        if (!E) return x ? x.dispose() : E = true, T.call(g, N);
      }, null, w), E && x.dispose(), x;
    };
  }
  Qe.once = i;
  function r(y, T, g) {
    return h3((w, E = null, x) => y((N) => w.call(E, T(N)), null, x), g);
  }
  Qe.map = r;
  function n(y, T, g) {
    return h3((w, E = null, x) => y((N) => {
      T(N), w.call(E, N);
    }, null, x), g);
  }
  Qe.forEach = n;
  function o2(y, T, g) {
    return h3((w, E = null, x) => y((N) => T(N) && w.call(E, N), null, x), g);
  }
  Qe.filter = o2;
  function l(y) {
    return y;
  }
  Qe.signal = l;
  function a(...y) {
    return (T, g = null, w) => {
      let E = ho(...y.map((x) => x((N) => T.call(g, N))));
      return c(E, w);
    };
  }
  Qe.any = a;
  function u(y, T, g, w) {
    let E = g;
    return r(y, (x) => (E = T(E, x), E), w);
  }
  Qe.reduce = u;
  function h3(y, T) {
    let g, w = { onWillAddFirstListener() {
      g = y(E.fire, E);
    }, onDidRemoveLastListener() {
      g?.dispose();
    } };
    T || t(w);
    let E = new v(w);
    return T?.add(E), E.event;
  }
  function c(y, T) {
    return T instanceof Array ? T.push(y) : T && T.add(y), y;
  }
  function d(y, T, g = 100, w = false, E = false, x, N) {
    let Z, te, Oe, ze = 0, le, et = { leakWarningThreshold: x, onWillAddFirstListener() {
      Z = y((ht) => {
        ze++, te = T(te, ht), w && !Oe && (me.fire(te), te = void 0), le = () => {
          let fi = te;
          te = void 0, Oe = void 0, (!w || ze > 1) && me.fire(fi), ze = 0;
        }, typeof g == "number" ? (clearTimeout(Oe), Oe = setTimeout(le, g)) : Oe === void 0 && (Oe = 0, queueMicrotask(le));
      });
    }, onWillRemoveListener() {
      E && ze > 0 && le?.();
    }, onDidRemoveLastListener() {
      le = void 0, Z.dispose();
    } };
    N || t(et);
    let me = new v(et);
    return N?.add(me), me.event;
  }
  Qe.debounce = d;
  function _2(y, T = 0, g) {
    return Qe.debounce(y, (w, E) => w ? (w.push(E), w) : [E], T, void 0, true, void 0, g);
  }
  Qe.accumulate = _2;
  function p(y, T = (w, E) => w === E, g) {
    let w = true, E;
    return o2(y, (x) => {
      let N = w || !T(x, E);
      return w = false, E = x, N;
    }, g);
  }
  Qe.latch = p;
  function m(y, T, g) {
    return [Qe.filter(y, T, g), Qe.filter(y, (w) => !T(w), g)];
  }
  Qe.split = m;
  function f(y, T = false, g = [], w) {
    let E = g.slice(), x = y((te) => {
      E ? E.push(te) : Z.fire(te);
    });
    w && w.add(x);
    let N = () => {
      E?.forEach((te) => Z.fire(te)), E = null;
    }, Z = new v({ onWillAddFirstListener() {
      x || (x = y((te) => Z.fire(te)), w && w.add(x));
    }, onDidAddFirstListener() {
      E && (T ? setTimeout(N) : N());
    }, onDidRemoveLastListener() {
      x && x.dispose(), x = null;
    } });
    return w && w.add(Z), Z.event;
  }
  Qe.buffer = f;
  function A(y, T) {
    return (w, E, x) => {
      let N = T(new O());
      return y(function(Z) {
        let te = N.evaluate(Z);
        te !== R && w.call(E, te);
      }, void 0, x);
    };
  }
  Qe.chain = A;
  let R = /* @__PURE__ */ Symbol("HaltChainable");
  class O {
    constructor() {
      this.steps = [];
    }
    map(T) {
      return this.steps.push(T), this;
    }
    forEach(T) {
      return this.steps.push((g) => (T(g), g)), this;
    }
    filter(T) {
      return this.steps.push((g) => T(g) ? g : R), this;
    }
    reduce(T, g) {
      let w = g;
      return this.steps.push((E) => (w = T(w, E), w)), this;
    }
    latch(T = (g, w) => g === w) {
      let g = true, w;
      return this.steps.push((E) => {
        let x = g || !T(E, w);
        return g = false, w = E, x ? E : R;
      }), this;
    }
    evaluate(T) {
      for (let g of this.steps) if (T = g(T), T === R) break;
      return T;
    }
  }
  function I(y, T, g = (w) => w) {
    let w = (...Z) => N.fire(g(...Z)), E = () => y.on(T, w), x = () => y.removeListener(T, w), N = new v({ onWillAddFirstListener: E, onDidRemoveLastListener: x });
    return N.event;
  }
  Qe.fromNodeEventEmitter = I;
  function k(y, T, g = (w) => w) {
    let w = (...Z) => N.fire(g(...Z)), E = () => y.addEventListener(T, w), x = () => y.removeEventListener(T, w), N = new v({ onWillAddFirstListener: E, onDidRemoveLastListener: x });
    return N.event;
  }
  Qe.fromDOMEventEmitter = k;
  function P(y) {
    return new Promise((T) => i(y)(T));
  }
  Qe.toPromise = P;
  function oe(y) {
    let T = new v();
    return y.then((g) => {
      T.fire(g);
    }, () => {
      T.fire(void 0);
    }).finally(() => {
      T.dispose();
    }), T.event;
  }
  Qe.fromPromise = oe;
  function Me(y, T) {
    return y((g) => T.fire(g));
  }
  Qe.forward = Me;
  function Pe(y, T, g) {
    return T(g), y((w) => T(w));
  }
  Qe.runAndSubscribe = Pe;
  class Ke {
    constructor(T, g) {
      this._observable = T;
      this._counter = 0;
      this._hasChanged = false;
      let w = { onWillAddFirstListener: () => {
        T.addObserver(this);
      }, onDidRemoveLastListener: () => {
        T.removeObserver(this);
      } };
      g || t(w), this.emitter = new v(w), g && g.add(this.emitter);
    }
    beginUpdate(T) {
      this._counter++;
    }
    handlePossibleChange(T) {
    }
    handleChange(T, g) {
      this._hasChanged = true;
    }
    endUpdate(T) {
      this._counter--, this._counter === 0 && (this._observable.reportChanges(), this._hasChanged && (this._hasChanged = false, this.emitter.fire(this._observable.get())));
    }
  }
  function di(y, T) {
    return new Ke(y, T).emitter.event;
  }
  Qe.fromObservable = di;
  function V(y) {
    return (T, g, w) => {
      let E = 0, x = false, N = { beginUpdate() {
        E++;
      }, endUpdate() {
        E--, E === 0 && (y.reportChanges(), x && (x = false, T.call(g)));
      }, handlePossibleChange() {
      }, handleChange() {
        x = true;
      } };
      y.addObserver(N), y.reportChanges();
      let Z = { dispose() {
        y.removeObserver(N);
      } };
      return w instanceof Ee ? w.add(Z) : Array.isArray(w) && w.push(Z), Z;
    };
  }
  Qe.fromObservableLight = V;
})($ || ($ = {}));
var Mt = class Mt2 {
  constructor(t) {
    this.listenerCount = 0;
    this.invocationCount = 0;
    this.elapsedOverall = 0;
    this.durations = [];
    this.name = `${t}_${Mt2._idPool++}`, Mt2.all.add(this);
  }
  start(t) {
    this._stopWatch = new mr(), this.listenerCount = t;
  }
  stop() {
    if (this._stopWatch) {
      let t = this._stopWatch.elapsed();
      this.durations.push(t), this.elapsedOverall += t, this.invocationCount += 1, this._stopWatch = void 0;
    }
  }
};
Mt.all = /* @__PURE__ */ new Set(), Mt._idPool = 0;
var $n = Mt;
var po = -1;
var br = class br2 {
  constructor(t, e, i = (br2._idPool++).toString(16).padStart(3, "0")) {
    this._errorHandler = t;
    this.threshold = e;
    this.name = i;
    this._warnCountdown = 0;
  }
  dispose() {
    this._stacks?.clear();
  }
  check(t, e) {
    let i = this.threshold;
    if (i <= 0 || e < i) return;
    this._stacks || (this._stacks = /* @__PURE__ */ new Map());
    let r = this._stacks.get(t.value) || 0;
    if (this._stacks.set(t.value, r + 1), this._warnCountdown -= 1, this._warnCountdown <= 0) {
      this._warnCountdown = i * 0.5;
      let [n, o2] = this.getMostFrequentStack(), l = `[${this.name}] potential listener LEAK detected, having ${e} listeners already. MOST frequent listener (${o2}):`;
      console.warn(l), console.warn(n);
      let a = new qn(l, n);
      this._errorHandler(a);
    }
    return () => {
      let n = this._stacks.get(t.value) || 0;
      this._stacks.set(t.value, n - 1);
    };
  }
  getMostFrequentStack() {
    if (!this._stacks) return;
    let t, e = 0;
    for (let [i, r] of this._stacks) (!t || e < r) && (t = [i, r], e = r);
    return t;
  }
};
br._idPool = 1;
var Vn = br;
var gi = class s7 {
  constructor(t) {
    this.value = t;
  }
  static create() {
    let t = new Error();
    return new s7(t.stack ?? "");
  }
  print() {
    console.warn(this.value.split(`
`).slice(2).join(`
`));
  }
};
var qn = class extends Error {
  constructor(t, e) {
    super(t), this.name = "ListenerLeakError", this.stack = e;
  }
};
var Yn = class extends Error {
  constructor(t, e) {
    super(t), this.name = "ListenerRefusalError", this.stack = e;
  }
};
var Vl = 0;
var Pt = class {
  constructor(t) {
    this.value = t;
    this.id = Vl++;
  }
};
var ql = 2;
var Yl = (s15, t) => {
  if (s15 instanceof Pt) t(s15);
  else for (let e = 0; e < s15.length; e++) {
    let i = s15[e];
    i && t(i);
  }
};
var _r;
if (Gl) {
  let s15 = [];
  setInterval(() => {
    s15.length !== 0 && (console.warn("[LEAKING LISTENERS] GC'ed these listeners that were NOT yet disposed:"), console.warn(s15.join(`
`)), s15.length = 0);
  }, 3e3), _r = new FinalizationRegistry((t) => {
    typeof t == "string" && s15.push(t);
  });
}
var v = class {
  constructor(t) {
    this._size = 0;
    this._options = t, this._leakageMon = po > 0 || this._options?.leakWarningThreshold ? new Vn(t?.onListenerError ?? Lt, this._options?.leakWarningThreshold ?? po) : void 0, this._perfMon = this._options?._profName ? new $n(this._options._profName) : void 0, this._deliveryQueue = this._options?.deliveryQueue;
  }
  dispose() {
    if (!this._disposed) {
      if (this._disposed = true, this._deliveryQueue?.current === this && this._deliveryQueue.reset(), this._listeners) {
        if (fo) {
          let t = this._listeners;
          queueMicrotask(() => {
            Yl(t, (e) => e.stack?.print());
          });
        }
        this._listeners = void 0, this._size = 0;
      }
      this._options?.onDidRemoveLastListener?.(), this._leakageMon?.dispose();
    }
  }
  get event() {
    return this._event ?? (this._event = (t, e, i) => {
      if (this._leakageMon && this._size > this._leakageMon.threshold ** 2) {
        let a = `[${this._leakageMon.name}] REFUSES to accept new listeners because it exceeded its threshold by far (${this._size} vs ${this._leakageMon.threshold})`;
        console.warn(a);
        let u = this._leakageMon.getMostFrequentStack() ?? ["UNKNOWN stack", -1], h3 = new Yn(`${a}. HINT: Stack shows most frequent listener (${u[1]}-times)`, u[0]);
        return (this._options?.onListenerError || Lt)(h3), D.None;
      }
      if (this._disposed) return D.None;
      e && (t = t.bind(e));
      let r = new Pt(t), n, o2;
      this._leakageMon && this._size >= Math.ceil(this._leakageMon.threshold * 0.2) && (r.stack = gi.create(), n = this._leakageMon.check(r.stack, this._size + 1)), fo && (r.stack = o2 ?? gi.create()), this._listeners ? this._listeners instanceof Pt ? (this._deliveryQueue ?? (this._deliveryQueue = new jn()), this._listeners = [this._listeners, r]) : this._listeners.push(r) : (this._options?.onWillAddFirstListener?.(this), this._listeners = r, this._options?.onDidAddFirstListener?.(this)), this._size++;
      let l = C(() => {
        _r?.unregister(l), n?.(), this._removeListener(r);
      });
      if (i instanceof Ee ? i.add(l) : Array.isArray(i) && i.push(l), _r) {
        let a = new Error().stack.split(`
`).slice(2, 3).join(`
`).trim(), u = /(file:|vscode-file:\/\/vscode-app)?(\/[^:]*:\d+:\d+)/.exec(a);
        _r.register(l, u?.[2] ?? a, l);
      }
      return l;
    }), this._event;
  }
  _removeListener(t) {
    if (this._options?.onWillRemoveListener?.(this), !this._listeners) return;
    if (this._size === 1) {
      this._listeners = void 0, this._options?.onDidRemoveLastListener?.(this), this._size = 0;
      return;
    }
    let e = this._listeners, i = e.indexOf(t);
    if (i === -1) throw console.log("disposed?", this._disposed), console.log("size?", this._size), console.log("arr?", JSON.stringify(this._listeners)), new Error("Attempted to dispose unknown listener");
    this._size--, e[i] = void 0;
    let r = this._deliveryQueue.current === this;
    if (this._size * ql <= e.length) {
      let n = 0;
      for (let o2 = 0; o2 < e.length; o2++) e[o2] ? e[n++] = e[o2] : r && (this._deliveryQueue.end--, n < this._deliveryQueue.i && this._deliveryQueue.i--);
      e.length = n;
    }
  }
  _deliver(t, e) {
    if (!t) return;
    let i = this._options?.onListenerError || Lt;
    if (!i) {
      t.value(e);
      return;
    }
    try {
      t.value(e);
    } catch (r) {
      i(r);
    }
  }
  _deliverQueue(t) {
    let e = t.current._listeners;
    for (; t.i < t.end; ) this._deliver(e[t.i++], t.value);
    t.reset();
  }
  fire(t) {
    if (this._deliveryQueue?.current && (this._deliverQueue(this._deliveryQueue), this._perfMon?.stop()), this._perfMon?.start(this._size), this._listeners) if (this._listeners instanceof Pt) this._deliver(this._listeners, t);
    else {
      let e = this._deliveryQueue;
      e.enqueue(this, t, this._listeners.length), this._deliverQueue(e);
    }
    this._perfMon?.stop();
  }
  hasListeners() {
    return this._size > 0;
  }
};
var jn = class {
  constructor() {
    this.i = -1;
    this.end = 0;
  }
  enqueue(t, e, i) {
    this.i = 0, this.end = i, this.current = t, this.value = e;
  }
  reset() {
    this.i = this.end, this.current = void 0, this.value = void 0;
  }
};
var gr = class gr2 {
  constructor() {
    this.mapWindowIdToZoomLevel = /* @__PURE__ */ new Map();
    this._onDidChangeZoomLevel = new v();
    this.onDidChangeZoomLevel = this._onDidChangeZoomLevel.event;
    this.mapWindowIdToZoomFactor = /* @__PURE__ */ new Map();
    this._onDidChangeFullscreen = new v();
    this.onDidChangeFullscreen = this._onDidChangeFullscreen.event;
    this.mapWindowIdToFullScreen = /* @__PURE__ */ new Map();
  }
  getZoomLevel(t) {
    return this.mapWindowIdToZoomLevel.get(this.getWindowId(t)) ?? 0;
  }
  setZoomLevel(t, e) {
    if (this.getZoomLevel(e) === t) return;
    let i = this.getWindowId(e);
    this.mapWindowIdToZoomLevel.set(i, t), this._onDidChangeZoomLevel.fire(i);
  }
  getZoomFactor(t) {
    return this.mapWindowIdToZoomFactor.get(this.getWindowId(t)) ?? 1;
  }
  setZoomFactor(t, e) {
    this.mapWindowIdToZoomFactor.set(this.getWindowId(e), t);
  }
  setFullscreen(t, e) {
    if (this.isFullscreen(e) === t) return;
    let i = this.getWindowId(e);
    this.mapWindowIdToFullScreen.set(i, t), this._onDidChangeFullscreen.fire(i);
  }
  isFullscreen(t) {
    return !!this.mapWindowIdToFullScreen.get(this.getWindowId(t));
  }
  getWindowId(t) {
    return t.vscodeWindowId;
  }
};
gr.INSTANCE = new gr();
var Si = gr;
function Xl(s15, t, e) {
  typeof t == "string" && (t = s15.matchMedia(t)), t.addEventListener("change", e);
}
var Eu = Si.INSTANCE.onDidChangeZoomLevel;
function mo(s15) {
  return Si.INSTANCE.getZoomFactor(s15);
}
var Tu = Si.INSTANCE.onDidChangeFullscreen;
var Ot = typeof navigator == "object" ? navigator.userAgent : "";
var Ei = Ot.indexOf("Firefox") >= 0;
var Bt = Ot.indexOf("AppleWebKit") >= 0;
var Ti = Ot.indexOf("Chrome") >= 0;
var Sr = !Ti && Ot.indexOf("Safari") >= 0;
var Iu = Ot.indexOf("Electron/") >= 0;
var yu = Ot.indexOf("Android") >= 0;
var vr = false;
if (typeof fe.matchMedia == "function") {
  let s15 = fe.matchMedia("(display-mode: standalone) or (display-mode: window-controls-overlay)"), t = fe.matchMedia("(display-mode: fullscreen)");
  vr = s15.matches, Xl(fe, s15, ({ matches: e }) => {
    vr && t.matches || (vr = e);
  });
}
function _o() {
  return vr;
}
var Nt = "en";
var yr = false;
var xr = false;
var Ii = false;
var Zl = false;
var vo = false;
var go = false;
var Jl = false;
var Ql = false;
var ea = false;
var ta = false;
var Tr;
var Ir = Nt;
var bo = Nt;
var ia;
var $e;
var Ve = globalThis;
var xe;
typeof Ve.vscode < "u" && typeof Ve.vscode.process < "u" ? xe = Ve.vscode.process : typeof process < "u" && typeof process?.versions?.node == "string" && (xe = process);
var So = typeof xe?.versions?.electron == "string";
var ra = So && xe?.type === "renderer";
if (typeof xe == "object") {
  yr = xe.platform === "win32", xr = xe.platform === "darwin", Ii = xe.platform === "linux", Zl = Ii && !!xe.env.SNAP && !!xe.env.SNAP_REVISION, Jl = So, ea = !!xe.env.CI || !!xe.env.BUILD_ARTIFACTSTAGINGDIRECTORY, Tr = Nt, Ir = Nt;
  let s15 = xe.env.VSCODE_NLS_CONFIG;
  if (s15) try {
    let t = JSON.parse(s15);
    Tr = t.userLocale, bo = t.osLocale, Ir = t.resolvedLanguage || Nt, ia = t.languagePack?.translationsConfigFile;
  } catch {
  }
  vo = true;
} else typeof navigator == "object" && !ra ? ($e = navigator.userAgent, yr = $e.indexOf("Windows") >= 0, xr = $e.indexOf("Macintosh") >= 0, Ql = ($e.indexOf("Macintosh") >= 0 || $e.indexOf("iPad") >= 0 || $e.indexOf("iPhone") >= 0) && !!navigator.maxTouchPoints && navigator.maxTouchPoints > 0, Ii = $e.indexOf("Linux") >= 0, ta = $e?.indexOf("Mobi") >= 0, go = true, Ir = globalThis._VSCODE_NLS_LANGUAGE || Nt, Tr = navigator.language.toLowerCase(), bo = Tr) : console.error("Unable to resolve platform.");
var Xn = 0;
xr ? Xn = 1 : yr ? Xn = 3 : Ii && (Xn = 2);
var wr = yr;
var Te = xr;
var Zn = Ii;
var Dr = vo;
var na = go && typeof Ve.importScripts == "function";
var xu = na ? Ve.origin : void 0;
var Fe = $e;
var st = Ir;
var sa;
((i) => {
  function s15() {
    return st;
  }
  i.value = s15;
  function t() {
    return st.length === 2 ? st === "en" : st.length >= 3 ? st[0] === "e" && st[1] === "n" && st[2] === "-" : false;
  }
  i.isDefaultVariant = t;
  function e() {
    return st === "en";
  }
  i.isDefault = e;
})(sa || (sa = {}));
var oa = typeof Ve.postMessage == "function" && !Ve.importScripts;
var Eo = (() => {
  if (oa) {
    let s15 = [];
    Ve.addEventListener("message", (e) => {
      if (e.data && e.data.vscodeScheduleAsyncWork) for (let i = 0, r = s15.length; i < r; i++) {
        let n = s15[i];
        if (n.id === e.data.vscodeScheduleAsyncWork) {
          s15.splice(i, 1), n.callback();
          return;
        }
      }
    });
    let t = 0;
    return (e) => {
      let i = ++t;
      s15.push({ id: i, callback: e }), Ve.postMessage({ vscodeScheduleAsyncWork: i }, "*");
    };
  }
  return (s15) => setTimeout(s15);
})();
var la = !!(Fe && Fe.indexOf("Chrome") >= 0);
var wu = !!(Fe && Fe.indexOf("Firefox") >= 0);
var Du = !!(!la && Fe && Fe.indexOf("Safari") >= 0);
var Ru = !!(Fe && Fe.indexOf("Edg/") >= 0);
var Lu = !!(Fe && Fe.indexOf("Android") >= 0);
var ot = typeof navigator == "object" ? navigator : {};
var aa = { clipboard: { writeText: Dr || document.queryCommandSupported && document.queryCommandSupported("copy") || !!(ot && ot.clipboard && ot.clipboard.writeText), readText: Dr || !!(ot && ot.clipboard && ot.clipboard.readText) }, keyboard: Dr || _o() ? 0 : ot.keyboard || Sr ? 1 : 2, touch: "ontouchstart" in fe || ot.maxTouchPoints > 0, pointerEvents: fe.PointerEvent && ("ontouchstart" in fe || navigator.maxTouchPoints > 0) };
var yi = class {
  constructor() {
    this._keyCodeToStr = [], this._strToKeyCode = /* @__PURE__ */ Object.create(null);
  }
  define(t, e) {
    this._keyCodeToStr[t] = e, this._strToKeyCode[e.toLowerCase()] = t;
  }
  keyCodeToStr(t) {
    return this._keyCodeToStr[t];
  }
  strToKeyCode(t) {
    return this._strToKeyCode[t.toLowerCase()] || 0;
  }
};
var Jn = new yi();
var To = new yi();
var Io = new yi();
var yo = new Array(230);
var Qn;
((o2) => {
  function s15(l) {
    return Jn.keyCodeToStr(l);
  }
  o2.toString = s15;
  function t(l) {
    return Jn.strToKeyCode(l);
  }
  o2.fromString = t;
  function e(l) {
    return To.keyCodeToStr(l);
  }
  o2.toUserSettingsUS = e;
  function i(l) {
    return Io.keyCodeToStr(l);
  }
  o2.toUserSettingsGeneral = i;
  function r(l) {
    return To.strToKeyCode(l) || Io.strToKeyCode(l);
  }
  o2.fromUserSettings = r;
  function n(l) {
    if (l >= 98 && l <= 113) return null;
    switch (l) {
      case 16:
        return "Up";
      case 18:
        return "Down";
      case 15:
        return "Left";
      case 17:
        return "Right";
    }
    return Jn.keyCodeToStr(l);
  }
  o2.toElectronAccelerator = n;
})(Qn || (Qn = {}));
var Rr = class s8 {
  constructor(t, e, i, r, n) {
    this.ctrlKey = t;
    this.shiftKey = e;
    this.altKey = i;
    this.metaKey = r;
    this.keyCode = n;
  }
  equals(t) {
    return t instanceof s8 && this.ctrlKey === t.ctrlKey && this.shiftKey === t.shiftKey && this.altKey === t.altKey && this.metaKey === t.metaKey && this.keyCode === t.keyCode;
  }
  getHashCode() {
    let t = this.ctrlKey ? "1" : "0", e = this.shiftKey ? "1" : "0", i = this.altKey ? "1" : "0", r = this.metaKey ? "1" : "0";
    return `K${t}${e}${i}${r}${this.keyCode}`;
  }
  isModifierKey() {
    return this.keyCode === 0 || this.keyCode === 5 || this.keyCode === 57 || this.keyCode === 6 || this.keyCode === 4;
  }
  toKeybinding() {
    return new es([this]);
  }
  isDuplicateModifierCase() {
    return this.ctrlKey && this.keyCode === 5 || this.shiftKey && this.keyCode === 4 || this.altKey && this.keyCode === 6 || this.metaKey && this.keyCode === 57;
  }
};
var es = class {
  constructor(t) {
    if (t.length === 0) throw eo("chords");
    this.chords = t;
  }
  getHashCode() {
    let t = "";
    for (let e = 0, i = this.chords.length; e < i; e++) e !== 0 && (t += ";"), t += this.chords[e].getHashCode();
    return t;
  }
  equals(t) {
    if (t === null || this.chords.length !== t.chords.length) return false;
    for (let e = 0; e < this.chords.length; e++) if (!this.chords[e].equals(t.chords[e])) return false;
    return true;
  }
};
function ca(s15) {
  if (s15.charCode) {
    let e = String.fromCharCode(s15.charCode).toUpperCase();
    return Qn.fromString(e);
  }
  let t = s15.keyCode;
  if (t === 3) return 7;
  if (Ei) switch (t) {
    case 59:
      return 85;
    case 60:
      if (Zn) return 97;
      break;
    case 61:
      return 86;
    case 107:
      return 109;
    case 109:
      return 111;
    case 173:
      return 88;
    case 224:
      if (Te) return 57;
      break;
  }
  else if (Bt) {
    if (Te && t === 93) return 57;
    if (!Te && t === 92) return 57;
  }
  return yo[t] || 0;
}
var ua = Te ? 256 : 2048;
var ha = 512;
var da = 1024;
var fa = Te ? 2048 : 256;
var ft = class {
  constructor(t) {
    this._standardKeyboardEventBrand = true;
    let e = t;
    this.browserEvent = e, this.target = e.target, this.ctrlKey = e.ctrlKey, this.shiftKey = e.shiftKey, this.altKey = e.altKey, this.metaKey = e.metaKey, this.altGraphKey = e.getModifierState?.("AltGraph"), this.keyCode = ca(e), this.code = e.code, this.ctrlKey = this.ctrlKey || this.keyCode === 5, this.altKey = this.altKey || this.keyCode === 6, this.shiftKey = this.shiftKey || this.keyCode === 4, this.metaKey = this.metaKey || this.keyCode === 57, this._asKeybinding = this._computeKeybinding(), this._asKeyCodeChord = this._computeKeyCodeChord();
  }
  preventDefault() {
    this.browserEvent && this.browserEvent.preventDefault && this.browserEvent.preventDefault();
  }
  stopPropagation() {
    this.browserEvent && this.browserEvent.stopPropagation && this.browserEvent.stopPropagation();
  }
  toKeyCodeChord() {
    return this._asKeyCodeChord;
  }
  equals(t) {
    return this._asKeybinding === t;
  }
  _computeKeybinding() {
    let t = 0;
    this.keyCode !== 5 && this.keyCode !== 4 && this.keyCode !== 6 && this.keyCode !== 57 && (t = this.keyCode);
    let e = 0;
    return this.ctrlKey && (e |= ua), this.altKey && (e |= ha), this.shiftKey && (e |= da), this.metaKey && (e |= fa), e |= t, e;
  }
  _computeKeyCodeChord() {
    let t = 0;
    return this.keyCode !== 5 && this.keyCode !== 4 && this.keyCode !== 6 && this.keyCode !== 57 && (t = this.keyCode), new Rr(this.ctrlKey, this.shiftKey, this.altKey, this.metaKey, t);
  }
};
var wo = /* @__PURE__ */ new WeakMap();
function pa(s15) {
  if (!s15.parent || s15.parent === s15) return null;
  try {
    let t = s15.location, e = s15.parent.location;
    if (t.origin !== "null" && e.origin !== "null" && t.origin !== e.origin) return null;
  } catch {
    return null;
  }
  return s15.parent;
}
var Lr = class {
  static getSameOriginWindowChain(t) {
    let e = wo.get(t);
    if (!e) {
      e = [], wo.set(t, e);
      let i = t, r;
      do
        r = pa(i), r ? e.push({ window: new WeakRef(i), iframeElement: i.frameElement || null }) : e.push({ window: new WeakRef(i), iframeElement: null }), i = r;
      while (i);
    }
    return e.slice(0);
  }
  static getPositionOfChildWindowRelativeToAncestorWindow(t, e) {
    if (!e || t === e) return { top: 0, left: 0 };
    let i = 0, r = 0, n = this.getSameOriginWindowChain(t);
    for (let o2 of n) {
      let l = o2.window.deref();
      if (i += l?.scrollY ?? 0, r += l?.scrollX ?? 0, l === e || !o2.iframeElement) break;
      let a = o2.iframeElement.getBoundingClientRect();
      i += a.top, r += a.left;
    }
    return { top: i, left: r };
  }
};
var qe = class {
  constructor(t, e) {
    this.timestamp = Date.now(), this.browserEvent = e, this.leftButton = e.button === 0, this.middleButton = e.button === 1, this.rightButton = e.button === 2, this.buttons = e.buttons, this.target = e.target, this.detail = e.detail || 1, e.type === "dblclick" && (this.detail = 2), this.ctrlKey = e.ctrlKey, this.shiftKey = e.shiftKey, this.altKey = e.altKey, this.metaKey = e.metaKey, typeof e.pageX == "number" ? (this.posx = e.pageX, this.posy = e.pageY) : (this.posx = e.clientX + this.target.ownerDocument.body.scrollLeft + this.target.ownerDocument.documentElement.scrollLeft, this.posy = e.clientY + this.target.ownerDocument.body.scrollTop + this.target.ownerDocument.documentElement.scrollTop);
    let i = Lr.getPositionOfChildWindowRelativeToAncestorWindow(t, e.view);
    this.posx -= i.left, this.posy -= i.top;
  }
  preventDefault() {
    this.browserEvent.preventDefault();
  }
  stopPropagation() {
    this.browserEvent.stopPropagation();
  }
};
var xi = class {
  constructor(t, e = 0, i = 0) {
    this.browserEvent = t || null, this.target = t ? t.target || t.targetNode || t.srcElement : null, this.deltaY = i, this.deltaX = e;
    let r = false;
    if (Ti) {
      let n = navigator.userAgent.match(/Chrome\/(\d+)/);
      r = (n ? parseInt(n[1]) : 123) <= 122;
    }
    if (t) {
      let n = t, o2 = t, l = t.view?.devicePixelRatio || 1;
      if (typeof n.wheelDeltaY < "u") r ? this.deltaY = n.wheelDeltaY / (120 * l) : this.deltaY = n.wheelDeltaY / 120;
      else if (typeof o2.VERTICAL_AXIS < "u" && o2.axis === o2.VERTICAL_AXIS) this.deltaY = -o2.detail / 3;
      else if (t.type === "wheel") {
        let a = t;
        a.deltaMode === a.DOM_DELTA_LINE ? Ei && !Te ? this.deltaY = -t.deltaY / 3 : this.deltaY = -t.deltaY : this.deltaY = -t.deltaY / 40;
      }
      if (typeof n.wheelDeltaX < "u") Sr && wr ? this.deltaX = -(n.wheelDeltaX / 120) : r ? this.deltaX = n.wheelDeltaX / (120 * l) : this.deltaX = n.wheelDeltaX / 120;
      else if (typeof o2.HORIZONTAL_AXIS < "u" && o2.axis === o2.HORIZONTAL_AXIS) this.deltaX = -t.detail / 3;
      else if (t.type === "wheel") {
        let a = t;
        a.deltaMode === a.DOM_DELTA_LINE ? Ei && !Te ? this.deltaX = -t.deltaX / 3 : this.deltaX = -t.deltaX : this.deltaX = -t.deltaX / 40;
      }
      this.deltaY === 0 && this.deltaX === 0 && t.wheelDelta && (r ? this.deltaY = t.wheelDelta / (120 * l) : this.deltaY = t.wheelDelta / 120);
    }
  }
  preventDefault() {
    this.browserEvent?.preventDefault();
  }
  stopPropagation() {
    this.browserEvent?.stopPropagation();
  }
};
var Do = Object.freeze(function(s15, t) {
  let e = setTimeout(s15.bind(t), 0);
  return { dispose() {
    clearTimeout(e);
  } };
});
var ma;
((i) => {
  function s15(r) {
    return r === i.None || r === i.Cancelled || r instanceof ts ? true : !r || typeof r != "object" ? false : typeof r.isCancellationRequested == "boolean" && typeof r.onCancellationRequested == "function";
  }
  i.isCancellationToken = s15, i.None = Object.freeze({ isCancellationRequested: false, onCancellationRequested: $.None }), i.Cancelled = Object.freeze({ isCancellationRequested: true, onCancellationRequested: Do });
})(ma || (ma = {}));
var ts = class {
  constructor() {
    this._isCancelled = false;
    this._emitter = null;
  }
  cancel() {
    this._isCancelled || (this._isCancelled = true, this._emitter && (this._emitter.fire(void 0), this.dispose()));
  }
  get isCancellationRequested() {
    return this._isCancelled;
  }
  get onCancellationRequested() {
    return this._isCancelled ? Do : (this._emitter || (this._emitter = new v()), this._emitter.event);
  }
  dispose() {
    this._emitter && (this._emitter.dispose(), this._emitter = null);
  }
};
var Ye = class {
  constructor(t, e) {
    this._isDisposed = false;
    this._token = -1, typeof t == "function" && typeof e == "number" && this.setIfNotSet(t, e);
  }
  dispose() {
    this.cancel(), this._isDisposed = true;
  }
  cancel() {
    this._token !== -1 && (clearTimeout(this._token), this._token = -1);
  }
  cancelAndSet(t, e) {
    if (this._isDisposed) throw new Rt("Calling 'cancelAndSet' on a disposed TimeoutTimer");
    this.cancel(), this._token = setTimeout(() => {
      this._token = -1, t();
    }, e);
  }
  setIfNotSet(t, e) {
    if (this._isDisposed) throw new Rt("Calling 'setIfNotSet' on a disposed TimeoutTimer");
    this._token === -1 && (this._token = setTimeout(() => {
      this._token = -1, t();
    }, e));
  }
};
var kr = class {
  constructor() {
    this.disposable = void 0;
    this.isDisposed = false;
  }
  cancel() {
    this.disposable?.dispose(), this.disposable = void 0;
  }
  cancelAndSet(t, e, i = globalThis) {
    if (this.isDisposed) throw new Rt("Calling 'cancelAndSet' on a disposed IntervalTimer");
    this.cancel();
    let r = i.setInterval(() => {
      t();
    }, e);
    this.disposable = C(() => {
      i.clearInterval(r), this.disposable = void 0;
    });
  }
  dispose() {
    this.cancel(), this.isDisposed = true;
  }
};
var ba;
var Ar;
(function() {
  typeof globalThis.requestIdleCallback != "function" || typeof globalThis.cancelIdleCallback != "function" ? Ar = (s15, t) => {
    Eo(() => {
      if (e) return;
      let i = Date.now() + 15;
      t(Object.freeze({ didTimeout: true, timeRemaining() {
        return Math.max(0, i - Date.now());
      } }));
    });
    let e = false;
    return { dispose() {
      e || (e = true);
    } };
  } : Ar = (s15, t, e) => {
    let i = s15.requestIdleCallback(t, typeof e == "number" ? { timeout: e } : void 0), r = false;
    return { dispose() {
      r || (r = true, s15.cancelIdleCallback(i));
    } };
  }, ba = (s15) => Ar(globalThis, s15);
})();
var va;
((e) => {
  async function s15(i) {
    let r, n = await Promise.all(i.map((o2) => o2.then((l) => l, (l) => {
      r || (r = l);
    })));
    if (typeof r < "u") throw r;
    return n;
  }
  e.settled = s15;
  function t(i) {
    return new Promise(async (r, n) => {
      try {
        await i(r, n);
      } catch (o2) {
        n(o2);
      }
    });
  }
  e.withAsyncBody = t;
})(va || (va = {}));
var _e = class _e2 {
  static fromArray(t) {
    return new _e2((e) => {
      e.emitMany(t);
    });
  }
  static fromPromise(t) {
    return new _e2(async (e) => {
      e.emitMany(await t);
    });
  }
  static fromPromises(t) {
    return new _e2(async (e) => {
      await Promise.all(t.map(async (i) => e.emitOne(await i)));
    });
  }
  static merge(t) {
    return new _e2(async (e) => {
      await Promise.all(t.map(async (i) => {
        for await (let r of i) e.emitOne(r);
      }));
    });
  }
  constructor(t, e) {
    this._state = 0, this._results = [], this._error = null, this._onReturn = e, this._onStateChanged = new v(), queueMicrotask(async () => {
      let i = { emitOne: (r) => this.emitOne(r), emitMany: (r) => this.emitMany(r), reject: (r) => this.reject(r) };
      try {
        await Promise.resolve(t(i)), this.resolve();
      } catch (r) {
        this.reject(r);
      } finally {
        i.emitOne = void 0, i.emitMany = void 0, i.reject = void 0;
      }
    });
  }
  [Symbol.asyncIterator]() {
    let t = 0;
    return { next: async () => {
      do {
        if (this._state === 2) throw this._error;
        if (t < this._results.length) return { done: false, value: this._results[t++] };
        if (this._state === 1) return { done: true, value: void 0 };
        await $.toPromise(this._onStateChanged.event);
      } while (true);
    }, return: async () => (this._onReturn?.(), { done: true, value: void 0 }) };
  }
  static map(t, e) {
    return new _e2(async (i) => {
      for await (let r of t) i.emitOne(e(r));
    });
  }
  map(t) {
    return _e2.map(this, t);
  }
  static filter(t, e) {
    return new _e2(async (i) => {
      for await (let r of t) e(r) && i.emitOne(r);
    });
  }
  filter(t) {
    return _e2.filter(this, t);
  }
  static coalesce(t) {
    return _e2.filter(t, (e) => !!e);
  }
  coalesce() {
    return _e2.coalesce(this);
  }
  static async toPromise(t) {
    let e = [];
    for await (let i of t) e.push(i);
    return e;
  }
  toPromise() {
    return _e2.toPromise(this);
  }
  emitOne(t) {
    this._state === 0 && (this._results.push(t), this._onStateChanged.fire());
  }
  emitMany(t) {
    this._state === 0 && (this._results = this._results.concat(t), this._onStateChanged.fire());
  }
  resolve() {
    this._state === 0 && (this._state = 1, this._onStateChanged.fire());
  }
  reject(t) {
    this._state === 0 && (this._state = 2, this._error = t, this._onStateChanged.fire());
  }
};
_e.EMPTY = _e.fromArray([]);
function Lo(s15) {
  return 55296 <= s15 && s15 <= 56319;
}
function is(s15) {
  return 56320 <= s15 && s15 <= 57343;
}
function Ao(s15, t) {
  return (s15 - 55296 << 10) + (t - 56320) + 65536;
}
function Mo(s15) {
  return ns(s15, 0);
}
function ns(s15, t) {
  switch (typeof s15) {
    case "object":
      return s15 === null ? je(349, t) : Array.isArray(s15) ? Ea(s15, t) : Ta(s15, t);
    case "string":
      return Po(s15, t);
    case "boolean":
      return Sa(s15, t);
    case "number":
      return je(s15, t);
    case "undefined":
      return je(937, t);
    default:
      return je(617, t);
  }
}
function je(s15, t) {
  return (t << 5) - t + s15 | 0;
}
function Sa(s15, t) {
  return je(s15 ? 433 : 863, t);
}
function Po(s15, t) {
  t = je(149417, t);
  for (let e = 0, i = s15.length; e < i; e++) t = je(s15.charCodeAt(e), t);
  return t;
}
function Ea(s15, t) {
  return t = je(104579, t), s15.reduce((e, i) => ns(i, e), t);
}
function Ta(s15, t) {
  return t = je(181387, t), Object.keys(s15).sort().reduce((e, i) => (e = Po(i, e), ns(s15[i], e)), t);
}
function rs(s15, t, e = 32) {
  let i = e - t, r = ~((1 << i) - 1);
  return (s15 << t | (r & s15) >>> i) >>> 0;
}
function ko(s15, t = 0, e = s15.byteLength, i = 0) {
  for (let r = 0; r < e; r++) s15[t + r] = i;
}
function Ia(s15, t, e = "0") {
  for (; s15.length < t; ) s15 = e + s15;
  return s15;
}
function wi(s15, t = 32) {
  return s15 instanceof ArrayBuffer ? Array.from(new Uint8Array(s15)).map((e) => e.toString(16).padStart(2, "0")).join("") : Ia((s15 >>> 0).toString(16), t / 4);
}
var Cr = class Cr2 {
  constructor() {
    this._h0 = 1732584193;
    this._h1 = 4023233417;
    this._h2 = 2562383102;
    this._h3 = 271733878;
    this._h4 = 3285377520;
    this._buff = new Uint8Array(67), this._buffDV = new DataView(this._buff.buffer), this._buffLen = 0, this._totalLen = 0, this._leftoverHighSurrogate = 0, this._finished = false;
  }
  update(t) {
    let e = t.length;
    if (e === 0) return;
    let i = this._buff, r = this._buffLen, n = this._leftoverHighSurrogate, o2, l;
    for (n !== 0 ? (o2 = n, l = -1, n = 0) : (o2 = t.charCodeAt(0), l = 0); ; ) {
      let a = o2;
      if (Lo(o2)) if (l + 1 < e) {
        let u = t.charCodeAt(l + 1);
        is(u) ? (l++, a = Ao(o2, u)) : a = 65533;
      } else {
        n = o2;
        break;
      }
      else is(o2) && (a = 65533);
      if (r = this._push(i, r, a), l++, l < e) o2 = t.charCodeAt(l);
      else break;
    }
    this._buffLen = r, this._leftoverHighSurrogate = n;
  }
  _push(t, e, i) {
    return i < 128 ? t[e++] = i : i < 2048 ? (t[e++] = 192 | (i & 1984) >>> 6, t[e++] = 128 | (i & 63) >>> 0) : i < 65536 ? (t[e++] = 224 | (i & 61440) >>> 12, t[e++] = 128 | (i & 4032) >>> 6, t[e++] = 128 | (i & 63) >>> 0) : (t[e++] = 240 | (i & 1835008) >>> 18, t[e++] = 128 | (i & 258048) >>> 12, t[e++] = 128 | (i & 4032) >>> 6, t[e++] = 128 | (i & 63) >>> 0), e >= 64 && (this._step(), e -= 64, this._totalLen += 64, t[0] = t[64], t[1] = t[65], t[2] = t[66]), e;
  }
  digest() {
    return this._finished || (this._finished = true, this._leftoverHighSurrogate && (this._leftoverHighSurrogate = 0, this._buffLen = this._push(this._buff, this._buffLen, 65533)), this._totalLen += this._buffLen, this._wrapUp()), wi(this._h0) + wi(this._h1) + wi(this._h2) + wi(this._h3) + wi(this._h4);
  }
  _wrapUp() {
    this._buff[this._buffLen++] = 128, ko(this._buff, this._buffLen), this._buffLen > 56 && (this._step(), ko(this._buff));
    let t = 8 * this._totalLen;
    this._buffDV.setUint32(56, Math.floor(t / 4294967296), false), this._buffDV.setUint32(60, t % 4294967296, false), this._step();
  }
  _step() {
    let t = Cr2._bigBlock32, e = this._buffDV;
    for (let c = 0; c < 64; c += 4) t.setUint32(c, e.getUint32(c, false), false);
    for (let c = 64; c < 320; c += 4) t.setUint32(c, rs(t.getUint32(c - 12, false) ^ t.getUint32(c - 32, false) ^ t.getUint32(c - 56, false) ^ t.getUint32(c - 64, false), 1), false);
    let i = this._h0, r = this._h1, n = this._h2, o2 = this._h3, l = this._h4, a, u, h3;
    for (let c = 0; c < 80; c++) c < 20 ? (a = r & n | ~r & o2, u = 1518500249) : c < 40 ? (a = r ^ n ^ o2, u = 1859775393) : c < 60 ? (a = r & n | r & o2 | n & o2, u = 2400959708) : (a = r ^ n ^ o2, u = 3395469782), h3 = rs(i, 5) + a + l + u + t.getUint32(c * 4, false) & 4294967295, l = o2, o2 = n, n = rs(r, 30), r = i, i = h3;
    this._h0 = this._h0 + i & 4294967295, this._h1 = this._h1 + r & 4294967295, this._h2 = this._h2 + n & 4294967295, this._h3 = this._h3 + o2 & 4294967295, this._h4 = this._h4 + l & 4294967295;
  }
};
Cr._bigBlock32 = new DataView(new ArrayBuffer(320));
var { registerWindow: Bh, getWindow: be, getDocument: Nh, getWindows: Fh, getWindowsCount: Hh, getWindowId: Oo, getWindowById: Wh, hasWindow: Uh, onDidRegisterWindow: No, onWillUnregisterWindow: Kh, onDidUnregisterWindow: zh } = (function() {
  let s15 = /* @__PURE__ */ new Map();
  fe;
  let t = { window: fe, disposables: new Ee() };
  s15.set(fe.vscodeWindowId, t);
  let e = new v(), i = new v(), r = new v();
  function n(o2, l) {
    return (typeof o2 == "number" ? s15.get(o2) : void 0) ?? (l ? t : void 0);
  }
  return { onDidRegisterWindow: e.event, onWillUnregisterWindow: r.event, onDidUnregisterWindow: i.event, registerWindow(o2) {
    if (s15.has(o2.vscodeWindowId)) return D.None;
    let l = new Ee(), a = { window: o2, disposables: l.add(new Ee()) };
    return s15.set(o2.vscodeWindowId, a), l.add(C(() => {
      s15.delete(o2.vscodeWindowId), i.fire(o2);
    })), l.add(L(o2, Y.BEFORE_UNLOAD, () => {
      r.fire(o2);
    })), e.fire(a), l;
  }, getWindows() {
    return s15.values();
  }, getWindowsCount() {
    return s15.size;
  }, getWindowId(o2) {
    return o2.vscodeWindowId;
  }, hasWindow(o2) {
    return s15.has(o2);
  }, getWindowById: n, getWindow(o2) {
    let l = o2;
    if (l?.ownerDocument?.defaultView) return l.ownerDocument.defaultView.window;
    let a = o2;
    return a?.view ? a.view.window : fe;
  }, getDocument(o2) {
    return be(o2).document;
  } };
})();
var ss = class {
  constructor(t, e, i, r) {
    this._node = t, this._type = e, this._handler = i, this._options = r || false, this._node.addEventListener(this._type, this._handler, this._options);
  }
  dispose() {
    this._handler && (this._node.removeEventListener(this._type, this._handler, this._options), this._node = null, this._handler = null);
  }
};
function L(s15, t, e, i) {
  return new ss(s15, t, e, i);
}
function ya(s15, t) {
  return function(e) {
    return t(new qe(s15, e));
  };
}
function xa(s15) {
  return function(t) {
    return s15(new ft(t));
  };
}
var os = function(t, e, i, r) {
  let n = i;
  return e === "click" || e === "mousedown" || e === "contextmenu" ? n = ya(be(t), i) : (e === "keydown" || e === "keypress" || e === "keyup") && (n = xa(i)), L(t, e, n, r);
};
var wa;
var mt;
var Mr = class extends kr {
  constructor(t) {
    super(), this.defaultTarget = t && be(t);
  }
  cancelAndSet(t, e, i) {
    return super.cancelAndSet(t, e, i ?? this.defaultTarget);
  }
};
var Di = class {
  constructor(t, e = 0) {
    this._runner = t, this.priority = e, this._canceled = false;
  }
  dispose() {
    this._canceled = true;
  }
  execute() {
    if (!this._canceled) try {
      this._runner();
    } catch (t) {
      Lt(t);
    }
  }
  static sort(t, e) {
    return e.priority - t.priority;
  }
};
(function() {
  let s15 = /* @__PURE__ */ new Map(), t = /* @__PURE__ */ new Map(), e = /* @__PURE__ */ new Map(), i = /* @__PURE__ */ new Map(), r = (n) => {
    e.set(n, false);
    let o2 = s15.get(n) ?? [];
    for (t.set(n, o2), s15.set(n, []), i.set(n, true); o2.length > 0; ) o2.sort(Di.sort), o2.shift().execute();
    i.set(n, false);
  };
  mt = (n, o2, l = 0) => {
    let a = Oo(n), u = new Di(o2, l), h3 = s15.get(a);
    return h3 || (h3 = [], s15.set(a, h3)), h3.push(u), e.get(a) || (e.set(a, true), n.requestAnimationFrame(() => r(a))), u;
  }, wa = (n, o2, l) => {
    let a = Oo(n);
    if (i.get(a)) {
      let u = new Di(o2, l), h3 = t.get(a);
      return h3 || (h3 = [], t.set(a, h3)), h3.push(u), u;
    } else return mt(n, o2, l);
  };
})();
var pt = class pt2 {
  constructor(t, e) {
    this.width = t;
    this.height = e;
  }
  with(t = this.width, e = this.height) {
    return t !== this.width || e !== this.height ? new pt2(t, e) : this;
  }
  static is(t) {
    return typeof t == "object" && typeof t.height == "number" && typeof t.width == "number";
  }
  static lift(t) {
    return t instanceof pt2 ? t : new pt2(t.width, t.height);
  }
  static equals(t, e) {
    return t === e ? true : !t || !e ? false : t.width === e.width && t.height === e.height;
  }
};
pt.None = new pt(0, 0);
function Fo(s15) {
  let t = s15.getBoundingClientRect(), e = be(s15);
  return { left: t.left + e.scrollX, top: t.top + e.scrollY, width: t.width, height: t.height };
}
var Gh = new class {
  constructor() {
    this.mutationObservers = /* @__PURE__ */ new Map();
  }
  observe(s15, t, e) {
    let i = this.mutationObservers.get(s15);
    i || (i = /* @__PURE__ */ new Map(), this.mutationObservers.set(s15, i));
    let r = Mo(e), n = i.get(r);
    if (n) n.users += 1;
    else {
      let o2 = new v(), l = new MutationObserver((u) => o2.fire(u));
      l.observe(s15, e);
      let a = n = { users: 1, observer: l, onDidMutate: o2.event };
      t.add(C(() => {
        a.users -= 1, a.users === 0 && (o2.dispose(), l.disconnect(), i?.delete(r), i?.size === 0 && this.mutationObservers.delete(s15));
      })), i.set(r, n);
    }
    return n.onDidMutate;
  }
}();
var Y = { CLICK: "click", AUXCLICK: "auxclick", DBLCLICK: "dblclick", MOUSE_UP: "mouseup", MOUSE_DOWN: "mousedown", MOUSE_OVER: "mouseover", MOUSE_MOVE: "mousemove", MOUSE_OUT: "mouseout", MOUSE_ENTER: "mouseenter", MOUSE_LEAVE: "mouseleave", MOUSE_WHEEL: "wheel", POINTER_UP: "pointerup", POINTER_DOWN: "pointerdown", POINTER_MOVE: "pointermove", POINTER_LEAVE: "pointerleave", CONTEXT_MENU: "contextmenu", WHEEL: "wheel", KEY_DOWN: "keydown", KEY_PRESS: "keypress", KEY_UP: "keyup", LOAD: "load", BEFORE_UNLOAD: "beforeunload", UNLOAD: "unload", PAGE_SHOW: "pageshow", PAGE_HIDE: "pagehide", PASTE: "paste", ABORT: "abort", ERROR: "error", RESIZE: "resize", SCROLL: "scroll", FULLSCREEN_CHANGE: "fullscreenchange", WK_FULLSCREEN_CHANGE: "webkitfullscreenchange", SELECT: "select", CHANGE: "change", SUBMIT: "submit", RESET: "reset", FOCUS: "focus", FOCUS_IN: "focusin", FOCUS_OUT: "focusout", BLUR: "blur", INPUT: "input", STORAGE: "storage", DRAG_START: "dragstart", DRAG: "drag", DRAG_ENTER: "dragenter", DRAG_LEAVE: "dragleave", DRAG_OVER: "dragover", DROP: "drop", DRAG_END: "dragend", ANIMATION_START: Bt ? "webkitAnimationStart" : "animationstart", ANIMATION_END: Bt ? "webkitAnimationEnd" : "animationend", ANIMATION_ITERATION: Bt ? "webkitAnimationIteration" : "animationiteration" };
var Da = /([\w\-]+)?(#([\w\-]+))?((\.([\w\-]+))*)/;
function Ho(s15, t, e, ...i) {
  let r = Da.exec(t);
  if (!r) throw new Error("Bad use of emmet");
  let n = r[1] || "div", o2;
  return s15 !== "http://www.w3.org/1999/xhtml" ? o2 = document.createElementNS(s15, n) : o2 = document.createElement(n), r[3] && (o2.id = r[3]), r[4] && (o2.className = r[4].replace(/\./g, " ").trim()), e && Object.entries(e).forEach(([l, a]) => {
    typeof a > "u" || (/^on\w+$/.test(l) ? o2[l] = a : l === "selected" ? a && o2.setAttribute(l, "true") : o2.setAttribute(l, a));
  }), o2.append(...i), o2;
}
function Ra(s15, t, ...e) {
  return Ho("http://www.w3.org/1999/xhtml", s15, t, ...e);
}
Ra.SVG = function(s15, t, ...e) {
  return Ho("http://www.w3.org/2000/svg", s15, t, ...e);
};
var ls = class {
  constructor(t) {
    this.domNode = t;
    this._maxWidth = "";
    this._width = "";
    this._height = "";
    this._top = "";
    this._left = "";
    this._bottom = "";
    this._right = "";
    this._paddingTop = "";
    this._paddingLeft = "";
    this._paddingBottom = "";
    this._paddingRight = "";
    this._fontFamily = "";
    this._fontWeight = "";
    this._fontSize = "";
    this._fontStyle = "";
    this._fontFeatureSettings = "";
    this._fontVariationSettings = "";
    this._textDecoration = "";
    this._lineHeight = "";
    this._letterSpacing = "";
    this._className = "";
    this._display = "";
    this._position = "";
    this._visibility = "";
    this._color = "";
    this._backgroundColor = "";
    this._layerHint = false;
    this._contain = "none";
    this._boxShadow = "";
  }
  setMaxWidth(t) {
    let e = Ie(t);
    this._maxWidth !== e && (this._maxWidth = e, this.domNode.style.maxWidth = this._maxWidth);
  }
  setWidth(t) {
    let e = Ie(t);
    this._width !== e && (this._width = e, this.domNode.style.width = this._width);
  }
  setHeight(t) {
    let e = Ie(t);
    this._height !== e && (this._height = e, this.domNode.style.height = this._height);
  }
  setTop(t) {
    let e = Ie(t);
    this._top !== e && (this._top = e, this.domNode.style.top = this._top);
  }
  setLeft(t) {
    let e = Ie(t);
    this._left !== e && (this._left = e, this.domNode.style.left = this._left);
  }
  setBottom(t) {
    let e = Ie(t);
    this._bottom !== e && (this._bottom = e, this.domNode.style.bottom = this._bottom);
  }
  setRight(t) {
    let e = Ie(t);
    this._right !== e && (this._right = e, this.domNode.style.right = this._right);
  }
  setPaddingTop(t) {
    let e = Ie(t);
    this._paddingTop !== e && (this._paddingTop = e, this.domNode.style.paddingTop = this._paddingTop);
  }
  setPaddingLeft(t) {
    let e = Ie(t);
    this._paddingLeft !== e && (this._paddingLeft = e, this.domNode.style.paddingLeft = this._paddingLeft);
  }
  setPaddingBottom(t) {
    let e = Ie(t);
    this._paddingBottom !== e && (this._paddingBottom = e, this.domNode.style.paddingBottom = this._paddingBottom);
  }
  setPaddingRight(t) {
    let e = Ie(t);
    this._paddingRight !== e && (this._paddingRight = e, this.domNode.style.paddingRight = this._paddingRight);
  }
  setFontFamily(t) {
    this._fontFamily !== t && (this._fontFamily = t, this.domNode.style.fontFamily = this._fontFamily);
  }
  setFontWeight(t) {
    this._fontWeight !== t && (this._fontWeight = t, this.domNode.style.fontWeight = this._fontWeight);
  }
  setFontSize(t) {
    let e = Ie(t);
    this._fontSize !== e && (this._fontSize = e, this.domNode.style.fontSize = this._fontSize);
  }
  setFontStyle(t) {
    this._fontStyle !== t && (this._fontStyle = t, this.domNode.style.fontStyle = this._fontStyle);
  }
  setFontFeatureSettings(t) {
    this._fontFeatureSettings !== t && (this._fontFeatureSettings = t, this.domNode.style.fontFeatureSettings = this._fontFeatureSettings);
  }
  setFontVariationSettings(t) {
    this._fontVariationSettings !== t && (this._fontVariationSettings = t, this.domNode.style.fontVariationSettings = this._fontVariationSettings);
  }
  setTextDecoration(t) {
    this._textDecoration !== t && (this._textDecoration = t, this.domNode.style.textDecoration = this._textDecoration);
  }
  setLineHeight(t) {
    let e = Ie(t);
    this._lineHeight !== e && (this._lineHeight = e, this.domNode.style.lineHeight = this._lineHeight);
  }
  setLetterSpacing(t) {
    let e = Ie(t);
    this._letterSpacing !== e && (this._letterSpacing = e, this.domNode.style.letterSpacing = this._letterSpacing);
  }
  setClassName(t) {
    this._className !== t && (this._className = t, this.domNode.className = this._className);
  }
  toggleClassName(t, e) {
    this.domNode.classList.toggle(t, e), this._className = this.domNode.className;
  }
  setDisplay(t) {
    this._display !== t && (this._display = t, this.domNode.style.display = this._display);
  }
  setPosition(t) {
    this._position !== t && (this._position = t, this.domNode.style.position = this._position);
  }
  setVisibility(t) {
    this._visibility !== t && (this._visibility = t, this.domNode.style.visibility = this._visibility);
  }
  setColor(t) {
    this._color !== t && (this._color = t, this.domNode.style.color = this._color);
  }
  setBackgroundColor(t) {
    this._backgroundColor !== t && (this._backgroundColor = t, this.domNode.style.backgroundColor = this._backgroundColor);
  }
  setLayerHinting(t) {
    this._layerHint !== t && (this._layerHint = t, this.domNode.style.transform = this._layerHint ? "translate3d(0px, 0px, 0px)" : "");
  }
  setBoxShadow(t) {
    this._boxShadow !== t && (this._boxShadow = t, this.domNode.style.boxShadow = t);
  }
  setContain(t) {
    this._contain !== t && (this._contain = t, this.domNode.style.contain = this._contain);
  }
  setAttribute(t, e) {
    this.domNode.setAttribute(t, e);
  }
  removeAttribute(t) {
    this.domNode.removeAttribute(t);
  }
  appendChild(t) {
    this.domNode.appendChild(t.domNode);
  }
  removeChild(t) {
    this.domNode.removeChild(t.domNode);
  }
};
function Ie(s15) {
  return typeof s15 == "number" ? `${s15}px` : s15;
}
function _t(s15) {
  return new ls(s15);
}
var Wt = class {
  constructor() {
    this._hooks = new Ee();
    this._pointerMoveCallback = null;
    this._onStopCallback = null;
  }
  dispose() {
    this.stopMonitoring(false), this._hooks.dispose();
  }
  stopMonitoring(t, e) {
    if (!this.isMonitoring()) return;
    this._hooks.clear(), this._pointerMoveCallback = null;
    let i = this._onStopCallback;
    this._onStopCallback = null, t && i && i(e);
  }
  isMonitoring() {
    return !!this._pointerMoveCallback;
  }
  startMonitoring(t, e, i, r, n) {
    this.isMonitoring() && this.stopMonitoring(false), this._pointerMoveCallback = r, this._onStopCallback = n;
    let o2 = t;
    try {
      t.setPointerCapture(e), this._hooks.add(C(() => {
        try {
          t.releasePointerCapture(e);
        } catch {
        }
      }));
    } catch {
      o2 = be(t);
    }
    this._hooks.add(L(o2, Y.POINTER_MOVE, (l) => {
      if (l.buttons !== i) {
        this.stopMonitoring(true);
        return;
      }
      l.preventDefault(), this._pointerMoveCallback(l);
    })), this._hooks.add(L(o2, Y.POINTER_UP, (l) => this.stopMonitoring(true)));
  }
};
function Wo(s15, t, e) {
  let i = null, r = null;
  if (typeof e.value == "function" ? (i = "value", r = e.value, r.length !== 0 && console.warn("Memoize should only be used in functions with zero parameters")) : typeof e.get == "function" && (i = "get", r = e.get), !r) throw new Error("not supported");
  let n = `$memoize$${t}`;
  e[i] = function(...o2) {
    return this.hasOwnProperty(n) || Object.defineProperty(this, n, { configurable: false, enumerable: false, writable: false, value: r.apply(this, o2) }), this[n];
  };
}
var He;
((n) => (n.Tap = "-xterm-gesturetap", n.Change = "-xterm-gesturechange", n.Start = "-xterm-gesturestart", n.End = "-xterm-gesturesend", n.Contextmenu = "-xterm-gesturecontextmenu"))(He || (He = {}));
var Q = class Q2 extends D {
  constructor() {
    super();
    this.dispatched = false;
    this.targets = new Ct();
    this.ignoreTargets = new Ct();
    this.activeTouches = {}, this.handle = null, this._lastSetTapCountTime = 0, this._register($.runAndSubscribe(No, ({ window: e, disposables: i }) => {
      i.add(L(e.document, "touchstart", (r) => this.onTouchStart(r), { passive: false })), i.add(L(e.document, "touchend", (r) => this.onTouchEnd(e, r))), i.add(L(e.document, "touchmove", (r) => this.onTouchMove(r), { passive: false }));
    }, { window: fe, disposables: this._store }));
  }
  static addTarget(e) {
    if (!Q2.isTouchDevice()) return D.None;
    Q2.INSTANCE || (Q2.INSTANCE = Gn(new Q2()));
    let i = Q2.INSTANCE.targets.push(e);
    return C(i);
  }
  static ignoreTarget(e) {
    if (!Q2.isTouchDevice()) return D.None;
    Q2.INSTANCE || (Q2.INSTANCE = Gn(new Q2()));
    let i = Q2.INSTANCE.ignoreTargets.push(e);
    return C(i);
  }
  static isTouchDevice() {
    return "ontouchstart" in fe || navigator.maxTouchPoints > 0;
  }
  dispose() {
    this.handle && (this.handle.dispose(), this.handle = null), super.dispose();
  }
  onTouchStart(e) {
    let i = Date.now();
    this.handle && (this.handle.dispose(), this.handle = null);
    for (let r = 0, n = e.targetTouches.length; r < n; r++) {
      let o2 = e.targetTouches.item(r);
      this.activeTouches[o2.identifier] = { id: o2.identifier, initialTarget: o2.target, initialTimeStamp: i, initialPageX: o2.pageX, initialPageY: o2.pageY, rollingTimestamps: [i], rollingPageX: [o2.pageX], rollingPageY: [o2.pageY] };
      let l = this.newGestureEvent(He.Start, o2.target);
      l.pageX = o2.pageX, l.pageY = o2.pageY, this.dispatchEvent(l);
    }
    this.dispatched && (e.preventDefault(), e.stopPropagation(), this.dispatched = false);
  }
  onTouchEnd(e, i) {
    let r = Date.now(), n = Object.keys(this.activeTouches).length;
    for (let o2 = 0, l = i.changedTouches.length; o2 < l; o2++) {
      let a = i.changedTouches.item(o2);
      if (!this.activeTouches.hasOwnProperty(String(a.identifier))) {
        console.warn("move of an UNKNOWN touch", a);
        continue;
      }
      let u = this.activeTouches[a.identifier], h3 = Date.now() - u.initialTimeStamp;
      if (h3 < Q2.HOLD_DELAY && Math.abs(u.initialPageX - Se(u.rollingPageX)) < 30 && Math.abs(u.initialPageY - Se(u.rollingPageY)) < 30) {
        let c = this.newGestureEvent(He.Tap, u.initialTarget);
        c.pageX = Se(u.rollingPageX), c.pageY = Se(u.rollingPageY), this.dispatchEvent(c);
      } else if (h3 >= Q2.HOLD_DELAY && Math.abs(u.initialPageX - Se(u.rollingPageX)) < 30 && Math.abs(u.initialPageY - Se(u.rollingPageY)) < 30) {
        let c = this.newGestureEvent(He.Contextmenu, u.initialTarget);
        c.pageX = Se(u.rollingPageX), c.pageY = Se(u.rollingPageY), this.dispatchEvent(c);
      } else if (n === 1) {
        let c = Se(u.rollingPageX), d = Se(u.rollingPageY), _2 = Se(u.rollingTimestamps) - u.rollingTimestamps[0], p = c - u.rollingPageX[0], m = d - u.rollingPageY[0], f = [...this.targets].filter((A) => u.initialTarget instanceof Node && A.contains(u.initialTarget));
        this.inertia(e, f, r, Math.abs(p) / _2, p > 0 ? 1 : -1, c, Math.abs(m) / _2, m > 0 ? 1 : -1, d);
      }
      this.dispatchEvent(this.newGestureEvent(He.End, u.initialTarget)), delete this.activeTouches[a.identifier];
    }
    this.dispatched && (i.preventDefault(), i.stopPropagation(), this.dispatched = false);
  }
  newGestureEvent(e, i) {
    let r = document.createEvent("CustomEvent");
    return r.initEvent(e, false, true), r.initialTarget = i, r.tapCount = 0, r;
  }
  dispatchEvent(e) {
    if (e.type === He.Tap) {
      let i = (/* @__PURE__ */ new Date()).getTime(), r = 0;
      i - this._lastSetTapCountTime > Q2.CLEAR_TAP_COUNT_TIME ? r = 1 : r = 2, this._lastSetTapCountTime = i, e.tapCount = r;
    } else (e.type === He.Change || e.type === He.Contextmenu) && (this._lastSetTapCountTime = 0);
    if (e.initialTarget instanceof Node) {
      for (let r of this.ignoreTargets) if (r.contains(e.initialTarget)) return;
      let i = [];
      for (let r of this.targets) if (r.contains(e.initialTarget)) {
        let n = 0, o2 = e.initialTarget;
        for (; o2 && o2 !== r; ) n++, o2 = o2.parentElement;
        i.push([n, r]);
      }
      i.sort((r, n) => r[0] - n[0]);
      for (let [r, n] of i) n.dispatchEvent(e), this.dispatched = true;
    }
  }
  inertia(e, i, r, n, o2, l, a, u, h3) {
    this.handle = mt(e, () => {
      let c = Date.now(), d = c - r, _2 = 0, p = 0, m = true;
      n += Q2.SCROLL_FRICTION * d, a += Q2.SCROLL_FRICTION * d, n > 0 && (m = false, _2 = o2 * n * d), a > 0 && (m = false, p = u * a * d);
      let f = this.newGestureEvent(He.Change);
      f.translationX = _2, f.translationY = p, i.forEach((A) => A.dispatchEvent(f)), m || this.inertia(e, i, c, n, o2, l + _2, a, u, h3 + p);
    });
  }
  onTouchMove(e) {
    let i = Date.now();
    for (let r = 0, n = e.changedTouches.length; r < n; r++) {
      let o2 = e.changedTouches.item(r);
      if (!this.activeTouches.hasOwnProperty(String(o2.identifier))) {
        console.warn("end of an UNKNOWN touch", o2);
        continue;
      }
      let l = this.activeTouches[o2.identifier], a = this.newGestureEvent(He.Change, l.initialTarget);
      a.translationX = o2.pageX - Se(l.rollingPageX), a.translationY = o2.pageY - Se(l.rollingPageY), a.pageX = o2.pageX, a.pageY = o2.pageY, this.dispatchEvent(a), l.rollingPageX.length > 3 && (l.rollingPageX.shift(), l.rollingPageY.shift(), l.rollingTimestamps.shift()), l.rollingPageX.push(o2.pageX), l.rollingPageY.push(o2.pageY), l.rollingTimestamps.push(i);
    }
    this.dispatched && (e.preventDefault(), e.stopPropagation(), this.dispatched = false);
  }
};
Q.SCROLL_FRICTION = -5e-3, Q.HOLD_DELAY = 700, Q.CLEAR_TAP_COUNT_TIME = 400, M([Wo], Q, "isTouchDevice", 1);
var Pr = Q;
var lt = class extends D {
  onclick(t, e) {
    this._register(L(t, Y.CLICK, (i) => e(new qe(be(t), i))));
  }
  onmousedown(t, e) {
    this._register(L(t, Y.MOUSE_DOWN, (i) => e(new qe(be(t), i))));
  }
  onmouseover(t, e) {
    this._register(L(t, Y.MOUSE_OVER, (i) => e(new qe(be(t), i))));
  }
  onmouseleave(t, e) {
    this._register(L(t, Y.MOUSE_LEAVE, (i) => e(new qe(be(t), i))));
  }
  onkeydown(t, e) {
    this._register(L(t, Y.KEY_DOWN, (i) => e(new ft(i))));
  }
  onkeyup(t, e) {
    this._register(L(t, Y.KEY_UP, (i) => e(new ft(i))));
  }
  oninput(t, e) {
    this._register(L(t, Y.INPUT, e));
  }
  onblur(t, e) {
    this._register(L(t, Y.BLUR, e));
  }
  onfocus(t, e) {
    this._register(L(t, Y.FOCUS, e));
  }
  onchange(t, e) {
    this._register(L(t, Y.CHANGE, e));
  }
  ignoreGesture(t) {
    return Pr.ignoreTarget(t);
  }
};
var Uo = 11;
var Or = class extends lt {
  constructor(t) {
    super(), this._onActivate = t.onActivate, this.bgDomNode = document.createElement("div"), this.bgDomNode.className = "arrow-background", this.bgDomNode.style.position = "absolute", this.bgDomNode.style.width = t.bgWidth + "px", this.bgDomNode.style.height = t.bgHeight + "px", typeof t.top < "u" && (this.bgDomNode.style.top = "0px"), typeof t.left < "u" && (this.bgDomNode.style.left = "0px"), typeof t.bottom < "u" && (this.bgDomNode.style.bottom = "0px"), typeof t.right < "u" && (this.bgDomNode.style.right = "0px"), this.domNode = document.createElement("div"), this.domNode.className = t.className, this.domNode.style.position = "absolute", this.domNode.style.width = Uo + "px", this.domNode.style.height = Uo + "px", typeof t.top < "u" && (this.domNode.style.top = t.top + "px"), typeof t.left < "u" && (this.domNode.style.left = t.left + "px"), typeof t.bottom < "u" && (this.domNode.style.bottom = t.bottom + "px"), typeof t.right < "u" && (this.domNode.style.right = t.right + "px"), this._pointerMoveMonitor = this._register(new Wt()), this._register(os(this.bgDomNode, Y.POINTER_DOWN, (e) => this._arrowPointerDown(e))), this._register(os(this.domNode, Y.POINTER_DOWN, (e) => this._arrowPointerDown(e))), this._pointerdownRepeatTimer = this._register(new Mr()), this._pointerdownScheduleRepeatTimer = this._register(new Ye());
  }
  _arrowPointerDown(t) {
    if (!t.target || !(t.target instanceof Element)) return;
    let e = () => {
      this._pointerdownRepeatTimer.cancelAndSet(() => this._onActivate(), 1e3 / 24, be(t));
    };
    this._onActivate(), this._pointerdownRepeatTimer.cancel(), this._pointerdownScheduleRepeatTimer.cancelAndSet(e, 200), this._pointerMoveMonitor.startMonitoring(t.target, t.pointerId, t.buttons, (i) => {
    }, () => {
      this._pointerdownRepeatTimer.cancel(), this._pointerdownScheduleRepeatTimer.cancel();
    }), t.preventDefault();
  }
};
var cs = class s9 {
  constructor(t, e, i, r, n, o2, l) {
    this._forceIntegerValues = t;
    this._scrollStateBrand = void 0;
    this._forceIntegerValues && (e = e | 0, i = i | 0, r = r | 0, n = n | 0, o2 = o2 | 0, l = l | 0), this.rawScrollLeft = r, this.rawScrollTop = l, e < 0 && (e = 0), r + e > i && (r = i - e), r < 0 && (r = 0), n < 0 && (n = 0), l + n > o2 && (l = o2 - n), l < 0 && (l = 0), this.width = e, this.scrollWidth = i, this.scrollLeft = r, this.height = n, this.scrollHeight = o2, this.scrollTop = l;
  }
  equals(t) {
    return this.rawScrollLeft === t.rawScrollLeft && this.rawScrollTop === t.rawScrollTop && this.width === t.width && this.scrollWidth === t.scrollWidth && this.scrollLeft === t.scrollLeft && this.height === t.height && this.scrollHeight === t.scrollHeight && this.scrollTop === t.scrollTop;
  }
  withScrollDimensions(t, e) {
    return new s9(this._forceIntegerValues, typeof t.width < "u" ? t.width : this.width, typeof t.scrollWidth < "u" ? t.scrollWidth : this.scrollWidth, e ? this.rawScrollLeft : this.scrollLeft, typeof t.height < "u" ? t.height : this.height, typeof t.scrollHeight < "u" ? t.scrollHeight : this.scrollHeight, e ? this.rawScrollTop : this.scrollTop);
  }
  withScrollPosition(t) {
    return new s9(this._forceIntegerValues, this.width, this.scrollWidth, typeof t.scrollLeft < "u" ? t.scrollLeft : this.rawScrollLeft, this.height, this.scrollHeight, typeof t.scrollTop < "u" ? t.scrollTop : this.rawScrollTop);
  }
  createScrollEvent(t, e) {
    let i = this.width !== t.width, r = this.scrollWidth !== t.scrollWidth, n = this.scrollLeft !== t.scrollLeft, o2 = this.height !== t.height, l = this.scrollHeight !== t.scrollHeight, a = this.scrollTop !== t.scrollTop;
    return { inSmoothScrolling: e, oldWidth: t.width, oldScrollWidth: t.scrollWidth, oldScrollLeft: t.scrollLeft, width: this.width, scrollWidth: this.scrollWidth, scrollLeft: this.scrollLeft, oldHeight: t.height, oldScrollHeight: t.scrollHeight, oldScrollTop: t.scrollTop, height: this.height, scrollHeight: this.scrollHeight, scrollTop: this.scrollTop, widthChanged: i, scrollWidthChanged: r, scrollLeftChanged: n, heightChanged: o2, scrollHeightChanged: l, scrollTopChanged: a };
  }
};
var Ri = class extends D {
  constructor(e) {
    super();
    this._scrollableBrand = void 0;
    this._onScroll = this._register(new v());
    this.onScroll = this._onScroll.event;
    this._smoothScrollDuration = e.smoothScrollDuration, this._scheduleAtNextAnimationFrame = e.scheduleAtNextAnimationFrame, this._state = new cs(e.forceIntegerValues, 0, 0, 0, 0, 0, 0), this._smoothScrolling = null;
  }
  dispose() {
    this._smoothScrolling && (this._smoothScrolling.dispose(), this._smoothScrolling = null), super.dispose();
  }
  setSmoothScrollDuration(e) {
    this._smoothScrollDuration = e;
  }
  validateScrollPosition(e) {
    return this._state.withScrollPosition(e);
  }
  getScrollDimensions() {
    return this._state;
  }
  setScrollDimensions(e, i) {
    let r = this._state.withScrollDimensions(e, i);
    this._setState(r, !!this._smoothScrolling), this._smoothScrolling?.acceptScrollDimensions(this._state);
  }
  getFutureScrollPosition() {
    return this._smoothScrolling ? this._smoothScrolling.to : this._state;
  }
  getCurrentScrollPosition() {
    return this._state;
  }
  setScrollPositionNow(e) {
    let i = this._state.withScrollPosition(e);
    this._smoothScrolling && (this._smoothScrolling.dispose(), this._smoothScrolling = null), this._setState(i, false);
  }
  setScrollPositionSmooth(e, i) {
    if (this._smoothScrollDuration === 0) return this.setScrollPositionNow(e);
    if (this._smoothScrolling) {
      e = { scrollLeft: typeof e.scrollLeft > "u" ? this._smoothScrolling.to.scrollLeft : e.scrollLeft, scrollTop: typeof e.scrollTop > "u" ? this._smoothScrolling.to.scrollTop : e.scrollTop };
      let r = this._state.withScrollPosition(e);
      if (this._smoothScrolling.to.scrollLeft === r.scrollLeft && this._smoothScrolling.to.scrollTop === r.scrollTop) return;
      let n;
      i ? n = new Nr(this._smoothScrolling.from, r, this._smoothScrolling.startTime, this._smoothScrolling.duration) : n = this._smoothScrolling.combine(this._state, r, this._smoothScrollDuration), this._smoothScrolling.dispose(), this._smoothScrolling = n;
    } else {
      let r = this._state.withScrollPosition(e);
      this._smoothScrolling = Nr.start(this._state, r, this._smoothScrollDuration);
    }
    this._smoothScrolling.animationFrameDisposable = this._scheduleAtNextAnimationFrame(() => {
      this._smoothScrolling && (this._smoothScrolling.animationFrameDisposable = null, this._performSmoothScrolling());
    });
  }
  hasPendingScrollAnimation() {
    return !!this._smoothScrolling;
  }
  _performSmoothScrolling() {
    if (!this._smoothScrolling) return;
    let e = this._smoothScrolling.tick(), i = this._state.withScrollPosition(e);
    if (this._setState(i, true), !!this._smoothScrolling) {
      if (e.isDone) {
        this._smoothScrolling.dispose(), this._smoothScrolling = null;
        return;
      }
      this._smoothScrolling.animationFrameDisposable = this._scheduleAtNextAnimationFrame(() => {
        this._smoothScrolling && (this._smoothScrolling.animationFrameDisposable = null, this._performSmoothScrolling());
      });
    }
  }
  _setState(e, i) {
    let r = this._state;
    r.equals(e) || (this._state = e, this._onScroll.fire(this._state.createScrollEvent(r, i)));
  }
};
var Br = class {
  constructor(t, e, i) {
    this.scrollLeft = t, this.scrollTop = e, this.isDone = i;
  }
};
function as(s15, t) {
  let e = t - s15;
  return function(i) {
    return s15 + e * ka(i);
  };
}
function La(s15, t, e) {
  return function(i) {
    return i < e ? s15(i / e) : t((i - e) / (1 - e));
  };
}
var Nr = class s10 {
  constructor(t, e, i, r) {
    this.from = t, this.to = e, this.duration = r, this.startTime = i, this.animationFrameDisposable = null, this._initAnimations();
  }
  _initAnimations() {
    this.scrollLeft = this._initAnimation(this.from.scrollLeft, this.to.scrollLeft, this.to.width), this.scrollTop = this._initAnimation(this.from.scrollTop, this.to.scrollTop, this.to.height);
  }
  _initAnimation(t, e, i) {
    if (Math.abs(t - e) > 2.5 * i) {
      let n, o2;
      return t < e ? (n = t + 0.75 * i, o2 = e - 0.75 * i) : (n = t - 0.75 * i, o2 = e + 0.75 * i), La(as(t, n), as(o2, e), 0.33);
    }
    return as(t, e);
  }
  dispose() {
    this.animationFrameDisposable !== null && (this.animationFrameDisposable.dispose(), this.animationFrameDisposable = null);
  }
  acceptScrollDimensions(t) {
    this.to = t.withScrollPosition(this.to), this._initAnimations();
  }
  tick() {
    return this._tick(Date.now());
  }
  _tick(t) {
    let e = (t - this.startTime) / this.duration;
    if (e < 1) {
      let i = this.scrollLeft(e), r = this.scrollTop(e);
      return new Br(i, r, false);
    }
    return new Br(this.to.scrollLeft, this.to.scrollTop, true);
  }
  combine(t, e, i) {
    return s10.start(t, e, i);
  }
  static start(t, e, i) {
    i = i + 10;
    let r = Date.now() - 10;
    return new s10(t, e, r, i);
  }
};
function Aa(s15) {
  return Math.pow(s15, 3);
}
function ka(s15) {
  return 1 - Aa(1 - s15);
}
var Fr = class extends D {
  constructor(t, e, i) {
    super(), this._visibility = t, this._visibleClassName = e, this._invisibleClassName = i, this._domNode = null, this._isVisible = false, this._isNeeded = false, this._rawShouldBeVisible = false, this._shouldBeVisible = false, this._revealTimer = this._register(new Ye());
  }
  setVisibility(t) {
    this._visibility !== t && (this._visibility = t, this._updateShouldBeVisible());
  }
  setShouldBeVisible(t) {
    this._rawShouldBeVisible = t, this._updateShouldBeVisible();
  }
  _applyVisibilitySetting() {
    return this._visibility === 2 ? false : this._visibility === 3 ? true : this._rawShouldBeVisible;
  }
  _updateShouldBeVisible() {
    let t = this._applyVisibilitySetting();
    this._shouldBeVisible !== t && (this._shouldBeVisible = t, this.ensureVisibility());
  }
  setIsNeeded(t) {
    this._isNeeded !== t && (this._isNeeded = t, this.ensureVisibility());
  }
  setDomNode(t) {
    this._domNode = t, this._domNode.setClassName(this._invisibleClassName), this.setShouldBeVisible(false);
  }
  ensureVisibility() {
    if (!this._isNeeded) {
      this._hide(false);
      return;
    }
    this._shouldBeVisible ? this._reveal() : this._hide(true);
  }
  _reveal() {
    this._isVisible || (this._isVisible = true, this._revealTimer.setIfNotSet(() => {
      this._domNode?.setClassName(this._visibleClassName);
    }, 0));
  }
  _hide(t) {
    this._revealTimer.cancel(), this._isVisible && (this._isVisible = false, this._domNode?.setClassName(this._invisibleClassName + (t ? " fade" : "")));
  }
};
var Ca = 140;
var Ut = class extends lt {
  constructor(t) {
    super(), this._lazyRender = t.lazyRender, this._host = t.host, this._scrollable = t.scrollable, this._scrollByPage = t.scrollByPage, this._scrollbarState = t.scrollbarState, this._visibilityController = this._register(new Fr(t.visibility, "visible scrollbar " + t.extraScrollbarClassName, "invisible scrollbar " + t.extraScrollbarClassName)), this._visibilityController.setIsNeeded(this._scrollbarState.isNeeded()), this._pointerMoveMonitor = this._register(new Wt()), this._shouldRender = true, this.domNode = _t(document.createElement("div")), this.domNode.setAttribute("role", "presentation"), this.domNode.setAttribute("aria-hidden", "true"), this._visibilityController.setDomNode(this.domNode), this.domNode.setPosition("absolute"), this._register(L(this.domNode.domNode, Y.POINTER_DOWN, (e) => this._domNodePointerDown(e)));
  }
  _createArrow(t) {
    let e = this._register(new Or(t));
    this.domNode.domNode.appendChild(e.bgDomNode), this.domNode.domNode.appendChild(e.domNode);
  }
  _createSlider(t, e, i, r) {
    this.slider = _t(document.createElement("div")), this.slider.setClassName("slider"), this.slider.setPosition("absolute"), this.slider.setTop(t), this.slider.setLeft(e), typeof i == "number" && this.slider.setWidth(i), typeof r == "number" && this.slider.setHeight(r), this.slider.setLayerHinting(true), this.slider.setContain("strict"), this.domNode.domNode.appendChild(this.slider.domNode), this._register(L(this.slider.domNode, Y.POINTER_DOWN, (n) => {
      n.button === 0 && (n.preventDefault(), this._sliderPointerDown(n));
    })), this.onclick(this.slider.domNode, (n) => {
      n.leftButton && n.stopPropagation();
    });
  }
  _onElementSize(t) {
    return this._scrollbarState.setVisibleSize(t) && (this._visibilityController.setIsNeeded(this._scrollbarState.isNeeded()), this._shouldRender = true, this._lazyRender || this.render()), this._shouldRender;
  }
  _onElementScrollSize(t) {
    return this._scrollbarState.setScrollSize(t) && (this._visibilityController.setIsNeeded(this._scrollbarState.isNeeded()), this._shouldRender = true, this._lazyRender || this.render()), this._shouldRender;
  }
  _onElementScrollPosition(t) {
    return this._scrollbarState.setScrollPosition(t) && (this._visibilityController.setIsNeeded(this._scrollbarState.isNeeded()), this._shouldRender = true, this._lazyRender || this.render()), this._shouldRender;
  }
  beginReveal() {
    this._visibilityController.setShouldBeVisible(true);
  }
  beginHide() {
    this._visibilityController.setShouldBeVisible(false);
  }
  render() {
    this._shouldRender && (this._shouldRender = false, this._renderDomNode(this._scrollbarState.getRectangleLargeSize(), this._scrollbarState.getRectangleSmallSize()), this._updateSlider(this._scrollbarState.getSliderSize(), this._scrollbarState.getArrowSize() + this._scrollbarState.getSliderPosition()));
  }
  _domNodePointerDown(t) {
    t.target === this.domNode.domNode && this._onPointerDown(t);
  }
  delegatePointerDown(t) {
    let e = this.domNode.domNode.getClientRects()[0].top, i = e + this._scrollbarState.getSliderPosition(), r = e + this._scrollbarState.getSliderPosition() + this._scrollbarState.getSliderSize(), n = this._sliderPointerPosition(t);
    i <= n && n <= r ? t.button === 0 && (t.preventDefault(), this._sliderPointerDown(t)) : this._onPointerDown(t);
  }
  _onPointerDown(t) {
    let e, i;
    if (t.target === this.domNode.domNode && typeof t.offsetX == "number" && typeof t.offsetY == "number") e = t.offsetX, i = t.offsetY;
    else {
      let n = Fo(this.domNode.domNode);
      e = t.pageX - n.left, i = t.pageY - n.top;
    }
    let r = this._pointerDownRelativePosition(e, i);
    this._setDesiredScrollPositionNow(this._scrollByPage ? this._scrollbarState.getDesiredScrollPositionFromOffsetPaged(r) : this._scrollbarState.getDesiredScrollPositionFromOffset(r)), t.button === 0 && (t.preventDefault(), this._sliderPointerDown(t));
  }
  _sliderPointerDown(t) {
    if (!t.target || !(t.target instanceof Element)) return;
    let e = this._sliderPointerPosition(t), i = this._sliderOrthogonalPointerPosition(t), r = this._scrollbarState.clone();
    this.slider.toggleClassName("active", true), this._pointerMoveMonitor.startMonitoring(t.target, t.pointerId, t.buttons, (n) => {
      let o2 = this._sliderOrthogonalPointerPosition(n), l = Math.abs(o2 - i);
      if (wr && l > Ca) {
        this._setDesiredScrollPositionNow(r.getScrollPosition());
        return;
      }
      let u = this._sliderPointerPosition(n) - e;
      this._setDesiredScrollPositionNow(r.getDesiredScrollPositionFromDelta(u));
    }, () => {
      this.slider.toggleClassName("active", false), this._host.onDragEnd();
    }), this._host.onDragStart();
  }
  _setDesiredScrollPositionNow(t) {
    let e = {};
    this.writeScrollPosition(e, t), this._scrollable.setScrollPositionNow(e);
  }
  updateScrollbarSize(t) {
    this._updateScrollbarSize(t), this._scrollbarState.setScrollbarSize(t), this._shouldRender = true, this._lazyRender || this.render();
  }
  isNeeded() {
    return this._scrollbarState.isNeeded();
  }
};
var Kt = class s11 {
  constructor(t, e, i, r, n, o2) {
    this._scrollbarSize = Math.round(e), this._oppositeScrollbarSize = Math.round(i), this._arrowSize = Math.round(t), this._visibleSize = r, this._scrollSize = n, this._scrollPosition = o2, this._computedAvailableSize = 0, this._computedIsNeeded = false, this._computedSliderSize = 0, this._computedSliderRatio = 0, this._computedSliderPosition = 0, this._refreshComputedValues();
  }
  clone() {
    return new s11(this._arrowSize, this._scrollbarSize, this._oppositeScrollbarSize, this._visibleSize, this._scrollSize, this._scrollPosition);
  }
  setVisibleSize(t) {
    let e = Math.round(t);
    return this._visibleSize !== e ? (this._visibleSize = e, this._refreshComputedValues(), true) : false;
  }
  setScrollSize(t) {
    let e = Math.round(t);
    return this._scrollSize !== e ? (this._scrollSize = e, this._refreshComputedValues(), true) : false;
  }
  setScrollPosition(t) {
    let e = Math.round(t);
    return this._scrollPosition !== e ? (this._scrollPosition = e, this._refreshComputedValues(), true) : false;
  }
  setScrollbarSize(t) {
    this._scrollbarSize = Math.round(t);
  }
  setOppositeScrollbarSize(t) {
    this._oppositeScrollbarSize = Math.round(t);
  }
  static _computeValues(t, e, i, r, n) {
    let o2 = Math.max(0, i - t), l = Math.max(0, o2 - 2 * e), a = r > 0 && r > i;
    if (!a) return { computedAvailableSize: Math.round(o2), computedIsNeeded: a, computedSliderSize: Math.round(l), computedSliderRatio: 0, computedSliderPosition: 0 };
    let u = Math.round(Math.max(20, Math.floor(i * l / r))), h3 = (l - u) / (r - i), c = n * h3;
    return { computedAvailableSize: Math.round(o2), computedIsNeeded: a, computedSliderSize: Math.round(u), computedSliderRatio: h3, computedSliderPosition: Math.round(c) };
  }
  _refreshComputedValues() {
    let t = s11._computeValues(this._oppositeScrollbarSize, this._arrowSize, this._visibleSize, this._scrollSize, this._scrollPosition);
    this._computedAvailableSize = t.computedAvailableSize, this._computedIsNeeded = t.computedIsNeeded, this._computedSliderSize = t.computedSliderSize, this._computedSliderRatio = t.computedSliderRatio, this._computedSliderPosition = t.computedSliderPosition;
  }
  getArrowSize() {
    return this._arrowSize;
  }
  getScrollPosition() {
    return this._scrollPosition;
  }
  getRectangleLargeSize() {
    return this._computedAvailableSize;
  }
  getRectangleSmallSize() {
    return this._scrollbarSize;
  }
  isNeeded() {
    return this._computedIsNeeded;
  }
  getSliderSize() {
    return this._computedSliderSize;
  }
  getSliderPosition() {
    return this._computedSliderPosition;
  }
  getDesiredScrollPositionFromOffset(t) {
    if (!this._computedIsNeeded) return 0;
    let e = t - this._arrowSize - this._computedSliderSize / 2;
    return Math.round(e / this._computedSliderRatio);
  }
  getDesiredScrollPositionFromOffsetPaged(t) {
    if (!this._computedIsNeeded) return 0;
    let e = t - this._arrowSize, i = this._scrollPosition;
    return e < this._computedSliderPosition ? i -= this._visibleSize : i += this._visibleSize, i;
  }
  getDesiredScrollPositionFromDelta(t) {
    if (!this._computedIsNeeded) return 0;
    let e = this._computedSliderPosition + t;
    return Math.round(e / this._computedSliderRatio);
  }
};
var Wr = class extends Ut {
  constructor(t, e, i) {
    let r = t.getScrollDimensions(), n = t.getCurrentScrollPosition();
    if (super({ lazyRender: e.lazyRender, host: i, scrollbarState: new Kt(e.horizontalHasArrows ? e.arrowSize : 0, e.horizontal === 2 ? 0 : e.horizontalScrollbarSize, e.vertical === 2 ? 0 : e.verticalScrollbarSize, r.width, r.scrollWidth, n.scrollLeft), visibility: e.horizontal, extraScrollbarClassName: "horizontal", scrollable: t, scrollByPage: e.scrollByPage }), e.horizontalHasArrows) throw new Error("horizontalHasArrows is not supported in xterm.js");
    this._createSlider(Math.floor((e.horizontalScrollbarSize - e.horizontalSliderSize) / 2), 0, void 0, e.horizontalSliderSize);
  }
  _updateSlider(t, e) {
    this.slider.setWidth(t), this.slider.setLeft(e);
  }
  _renderDomNode(t, e) {
    this.domNode.setWidth(t), this.domNode.setHeight(e), this.domNode.setLeft(0), this.domNode.setBottom(0);
  }
  onDidScroll(t) {
    return this._shouldRender = this._onElementScrollSize(t.scrollWidth) || this._shouldRender, this._shouldRender = this._onElementScrollPosition(t.scrollLeft) || this._shouldRender, this._shouldRender = this._onElementSize(t.width) || this._shouldRender, this._shouldRender;
  }
  _pointerDownRelativePosition(t, e) {
    return t;
  }
  _sliderPointerPosition(t) {
    return t.pageX;
  }
  _sliderOrthogonalPointerPosition(t) {
    return t.pageY;
  }
  _updateScrollbarSize(t) {
    this.slider.setHeight(t);
  }
  writeScrollPosition(t, e) {
    t.scrollLeft = e;
  }
  updateOptions(t) {
    this.updateScrollbarSize(t.horizontal === 2 ? 0 : t.horizontalScrollbarSize), this._scrollbarState.setOppositeScrollbarSize(t.vertical === 2 ? 0 : t.verticalScrollbarSize), this._visibilityController.setVisibility(t.horizontal), this._scrollByPage = t.scrollByPage;
  }
};
var Ur = class extends Ut {
  constructor(t, e, i) {
    let r = t.getScrollDimensions(), n = t.getCurrentScrollPosition();
    if (super({ lazyRender: e.lazyRender, host: i, scrollbarState: new Kt(e.verticalHasArrows ? e.arrowSize : 0, e.vertical === 2 ? 0 : e.verticalScrollbarSize, 0, r.height, r.scrollHeight, n.scrollTop), visibility: e.vertical, extraScrollbarClassName: "vertical", scrollable: t, scrollByPage: e.scrollByPage }), e.verticalHasArrows) throw new Error("horizontalHasArrows is not supported in xterm.js");
    this._createSlider(0, Math.floor((e.verticalScrollbarSize - e.verticalSliderSize) / 2), e.verticalSliderSize, void 0);
  }
  _updateSlider(t, e) {
    this.slider.setHeight(t), this.slider.setTop(e);
  }
  _renderDomNode(t, e) {
    this.domNode.setWidth(e), this.domNode.setHeight(t), this.domNode.setRight(0), this.domNode.setTop(0);
  }
  onDidScroll(t) {
    return this._shouldRender = this._onElementScrollSize(t.scrollHeight) || this._shouldRender, this._shouldRender = this._onElementScrollPosition(t.scrollTop) || this._shouldRender, this._shouldRender = this._onElementSize(t.height) || this._shouldRender, this._shouldRender;
  }
  _pointerDownRelativePosition(t, e) {
    return e;
  }
  _sliderPointerPosition(t) {
    return t.pageY;
  }
  _sliderOrthogonalPointerPosition(t) {
    return t.pageX;
  }
  _updateScrollbarSize(t) {
    this.slider.setWidth(t);
  }
  writeScrollPosition(t, e) {
    t.scrollTop = e;
  }
  updateOptions(t) {
    this.updateScrollbarSize(t.vertical === 2 ? 0 : t.verticalScrollbarSize), this._scrollbarState.setOppositeScrollbarSize(0), this._visibilityController.setVisibility(t.vertical), this._scrollByPage = t.scrollByPage;
  }
};
var Ma = 500;
var Ko = 50;
var zo = true;
var us = class {
  constructor(t, e, i) {
    this.timestamp = t, this.deltaX = e, this.deltaY = i, this.score = 0;
  }
};
var zr = class zr2 {
  constructor() {
    this._capacity = 5, this._memory = [], this._front = -1, this._rear = -1;
  }
  isPhysicalMouseWheel() {
    if (this._front === -1 && this._rear === -1) return false;
    let t = 1, e = 0, i = 1, r = this._rear;
    do {
      let n = r === this._front ? t : Math.pow(2, -i);
      if (t -= n, e += this._memory[r].score * n, r === this._front) break;
      r = (this._capacity + r - 1) % this._capacity, i++;
    } while (true);
    return e <= 0.5;
  }
  acceptStandardWheelEvent(t) {
    if (Ti) {
      let e = be(t.browserEvent), i = mo(e);
      this.accept(Date.now(), t.deltaX * i, t.deltaY * i);
    } else this.accept(Date.now(), t.deltaX, t.deltaY);
  }
  accept(t, e, i) {
    let r = null, n = new us(t, e, i);
    this._front === -1 && this._rear === -1 ? (this._memory[0] = n, this._front = 0, this._rear = 0) : (r = this._memory[this._rear], this._rear = (this._rear + 1) % this._capacity, this._rear === this._front && (this._front = (this._front + 1) % this._capacity), this._memory[this._rear] = n), n.score = this._computeScore(n, r);
  }
  _computeScore(t, e) {
    if (Math.abs(t.deltaX) > 0 && Math.abs(t.deltaY) > 0) return 1;
    let i = 0.5;
    if ((!this._isAlmostInt(t.deltaX) || !this._isAlmostInt(t.deltaY)) && (i += 0.25), e) {
      let r = Math.abs(t.deltaX), n = Math.abs(t.deltaY), o2 = Math.abs(e.deltaX), l = Math.abs(e.deltaY), a = Math.max(Math.min(r, o2), 1), u = Math.max(Math.min(n, l), 1), h3 = Math.max(r, o2), c = Math.max(n, l);
      h3 % a === 0 && c % u === 0 && (i -= 0.5);
    }
    return Math.min(Math.max(i, 0), 1);
  }
  _isAlmostInt(t) {
    return Math.abs(Math.round(t) - t) < 0.01;
  }
};
zr.INSTANCE = new zr();
var hs = zr;
var ds = class extends lt {
  constructor(e, i, r) {
    super();
    this._onScroll = this._register(new v());
    this.onScroll = this._onScroll.event;
    this._onWillScroll = this._register(new v());
    this.onWillScroll = this._onWillScroll.event;
    this._options = Pa(i), this._scrollable = r, this._register(this._scrollable.onScroll((o2) => {
      this._onWillScroll.fire(o2), this._onDidScroll(o2), this._onScroll.fire(o2);
    }));
    let n = { onMouseWheel: (o2) => this._onMouseWheel(o2), onDragStart: () => this._onDragStart(), onDragEnd: () => this._onDragEnd() };
    this._verticalScrollbar = this._register(new Ur(this._scrollable, this._options, n)), this._horizontalScrollbar = this._register(new Wr(this._scrollable, this._options, n)), this._domNode = document.createElement("div"), this._domNode.className = "xterm-scrollable-element " + this._options.className, this._domNode.setAttribute("role", "presentation"), this._domNode.style.position = "relative", this._domNode.appendChild(e), this._domNode.appendChild(this._horizontalScrollbar.domNode.domNode), this._domNode.appendChild(this._verticalScrollbar.domNode.domNode), this._options.useShadows ? (this._leftShadowDomNode = _t(document.createElement("div")), this._leftShadowDomNode.setClassName("shadow"), this._domNode.appendChild(this._leftShadowDomNode.domNode), this._topShadowDomNode = _t(document.createElement("div")), this._topShadowDomNode.setClassName("shadow"), this._domNode.appendChild(this._topShadowDomNode.domNode), this._topLeftShadowDomNode = _t(document.createElement("div")), this._topLeftShadowDomNode.setClassName("shadow"), this._domNode.appendChild(this._topLeftShadowDomNode.domNode)) : (this._leftShadowDomNode = null, this._topShadowDomNode = null, this._topLeftShadowDomNode = null), this._listenOnDomNode = this._options.listenOnDomNode || this._domNode, this._mouseWheelToDispose = [], this._setListeningToMouseWheel(this._options.handleMouseWheel), this.onmouseover(this._listenOnDomNode, (o2) => this._onMouseOver(o2)), this.onmouseleave(this._listenOnDomNode, (o2) => this._onMouseLeave(o2)), this._hideTimeout = this._register(new Ye()), this._isDragging = false, this._mouseIsOver = false, this._shouldRender = true, this._revealOnScroll = true;
  }
  get options() {
    return this._options;
  }
  dispose() {
    this._mouseWheelToDispose = Ne(this._mouseWheelToDispose), super.dispose();
  }
  getDomNode() {
    return this._domNode;
  }
  getOverviewRulerLayoutInfo() {
    return { parent: this._domNode, insertBefore: this._verticalScrollbar.domNode.domNode };
  }
  delegateVerticalScrollbarPointerDown(e) {
    this._verticalScrollbar.delegatePointerDown(e);
  }
  getScrollDimensions() {
    return this._scrollable.getScrollDimensions();
  }
  setScrollDimensions(e) {
    this._scrollable.setScrollDimensions(e, false);
  }
  updateClassName(e) {
    this._options.className = e, Te && (this._options.className += " mac"), this._domNode.className = "xterm-scrollable-element " + this._options.className;
  }
  updateOptions(e) {
    typeof e.handleMouseWheel < "u" && (this._options.handleMouseWheel = e.handleMouseWheel, this._setListeningToMouseWheel(this._options.handleMouseWheel)), typeof e.mouseWheelScrollSensitivity < "u" && (this._options.mouseWheelScrollSensitivity = e.mouseWheelScrollSensitivity), typeof e.fastScrollSensitivity < "u" && (this._options.fastScrollSensitivity = e.fastScrollSensitivity), typeof e.scrollPredominantAxis < "u" && (this._options.scrollPredominantAxis = e.scrollPredominantAxis), typeof e.horizontal < "u" && (this._options.horizontal = e.horizontal), typeof e.vertical < "u" && (this._options.vertical = e.vertical), typeof e.horizontalScrollbarSize < "u" && (this._options.horizontalScrollbarSize = e.horizontalScrollbarSize), typeof e.verticalScrollbarSize < "u" && (this._options.verticalScrollbarSize = e.verticalScrollbarSize), typeof e.scrollByPage < "u" && (this._options.scrollByPage = e.scrollByPage), this._horizontalScrollbar.updateOptions(this._options), this._verticalScrollbar.updateOptions(this._options), this._options.lazyRender || this._render();
  }
  setRevealOnScroll(e) {
    this._revealOnScroll = e;
  }
  delegateScrollFromMouseWheelEvent(e) {
    this._onMouseWheel(new xi(e));
  }
  _setListeningToMouseWheel(e) {
    if (this._mouseWheelToDispose.length > 0 !== e && (this._mouseWheelToDispose = Ne(this._mouseWheelToDispose), e)) {
      let r = (n) => {
        this._onMouseWheel(new xi(n));
      };
      this._mouseWheelToDispose.push(L(this._listenOnDomNode, Y.MOUSE_WHEEL, r, { passive: false }));
    }
  }
  _onMouseWheel(e) {
    if (e.browserEvent?.defaultPrevented) return;
    let i = hs.INSTANCE;
    zo && i.acceptStandardWheelEvent(e);
    let r = false;
    if (e.deltaY || e.deltaX) {
      let o2 = e.deltaY * this._options.mouseWheelScrollSensitivity, l = e.deltaX * this._options.mouseWheelScrollSensitivity;
      this._options.scrollPredominantAxis && (this._options.scrollYToX && l + o2 === 0 ? l = o2 = 0 : Math.abs(o2) >= Math.abs(l) ? l = 0 : o2 = 0), this._options.flipAxes && ([o2, l] = [l, o2]);
      let a = !Te && e.browserEvent && e.browserEvent.shiftKey;
      (this._options.scrollYToX || a) && !l && (l = o2, o2 = 0), e.browserEvent && e.browserEvent.altKey && (l = l * this._options.fastScrollSensitivity, o2 = o2 * this._options.fastScrollSensitivity);
      let u = this._scrollable.getFutureScrollPosition(), h3 = {};
      if (o2) {
        let c = Ko * o2, d = u.scrollTop - (c < 0 ? Math.floor(c) : Math.ceil(c));
        this._verticalScrollbar.writeScrollPosition(h3, d);
      }
      if (l) {
        let c = Ko * l, d = u.scrollLeft - (c < 0 ? Math.floor(c) : Math.ceil(c));
        this._horizontalScrollbar.writeScrollPosition(h3, d);
      }
      h3 = this._scrollable.validateScrollPosition(h3), (u.scrollLeft !== h3.scrollLeft || u.scrollTop !== h3.scrollTop) && (zo && this._options.mouseWheelSmoothScroll && i.isPhysicalMouseWheel() ? this._scrollable.setScrollPositionSmooth(h3) : this._scrollable.setScrollPositionNow(h3), r = true);
    }
    let n = r;
    !n && this._options.alwaysConsumeMouseWheel && (n = true), !n && this._options.consumeMouseWheelIfScrollbarIsNeeded && (this._verticalScrollbar.isNeeded() || this._horizontalScrollbar.isNeeded()) && (n = true), n && (e.preventDefault(), e.stopPropagation());
  }
  _onDidScroll(e) {
    this._shouldRender = this._horizontalScrollbar.onDidScroll(e) || this._shouldRender, this._shouldRender = this._verticalScrollbar.onDidScroll(e) || this._shouldRender, this._options.useShadows && (this._shouldRender = true), this._revealOnScroll && this._reveal(), this._options.lazyRender || this._render();
  }
  renderNow() {
    if (!this._options.lazyRender) throw new Error("Please use `lazyRender` together with `renderNow`!");
    this._render();
  }
  _render() {
    if (this._shouldRender && (this._shouldRender = false, this._horizontalScrollbar.render(), this._verticalScrollbar.render(), this._options.useShadows)) {
      let e = this._scrollable.getCurrentScrollPosition(), i = e.scrollTop > 0, r = e.scrollLeft > 0, n = r ? " left" : "", o2 = i ? " top" : "", l = r || i ? " top-left-corner" : "";
      this._leftShadowDomNode.setClassName(`shadow${n}`), this._topShadowDomNode.setClassName(`shadow${o2}`), this._topLeftShadowDomNode.setClassName(`shadow${l}${o2}${n}`);
    }
  }
  _onDragStart() {
    this._isDragging = true, this._reveal();
  }
  _onDragEnd() {
    this._isDragging = false, this._hide();
  }
  _onMouseLeave(e) {
    this._mouseIsOver = false, this._hide();
  }
  _onMouseOver(e) {
    this._mouseIsOver = true, this._reveal();
  }
  _reveal() {
    this._verticalScrollbar.beginReveal(), this._horizontalScrollbar.beginReveal(), this._scheduleHide();
  }
  _hide() {
    !this._mouseIsOver && !this._isDragging && (this._verticalScrollbar.beginHide(), this._horizontalScrollbar.beginHide());
  }
  _scheduleHide() {
    !this._mouseIsOver && !this._isDragging && this._hideTimeout.cancelAndSet(() => this._hide(), Ma);
  }
};
var Kr = class extends ds {
  constructor(t, e, i) {
    super(t, e, i);
  }
  setScrollPosition(t) {
    t.reuseAnimation ? this._scrollable.setScrollPositionSmooth(t, t.reuseAnimation) : this._scrollable.setScrollPositionNow(t);
  }
  getScrollPosition() {
    return this._scrollable.getCurrentScrollPosition();
  }
};
function Pa(s15) {
  let t = { lazyRender: typeof s15.lazyRender < "u" ? s15.lazyRender : false, className: typeof s15.className < "u" ? s15.className : "", useShadows: typeof s15.useShadows < "u" ? s15.useShadows : true, handleMouseWheel: typeof s15.handleMouseWheel < "u" ? s15.handleMouseWheel : true, flipAxes: typeof s15.flipAxes < "u" ? s15.flipAxes : false, consumeMouseWheelIfScrollbarIsNeeded: typeof s15.consumeMouseWheelIfScrollbarIsNeeded < "u" ? s15.consumeMouseWheelIfScrollbarIsNeeded : false, alwaysConsumeMouseWheel: typeof s15.alwaysConsumeMouseWheel < "u" ? s15.alwaysConsumeMouseWheel : false, scrollYToX: typeof s15.scrollYToX < "u" ? s15.scrollYToX : false, mouseWheelScrollSensitivity: typeof s15.mouseWheelScrollSensitivity < "u" ? s15.mouseWheelScrollSensitivity : 1, fastScrollSensitivity: typeof s15.fastScrollSensitivity < "u" ? s15.fastScrollSensitivity : 5, scrollPredominantAxis: typeof s15.scrollPredominantAxis < "u" ? s15.scrollPredominantAxis : true, mouseWheelSmoothScroll: typeof s15.mouseWheelSmoothScroll < "u" ? s15.mouseWheelSmoothScroll : true, arrowSize: typeof s15.arrowSize < "u" ? s15.arrowSize : 11, listenOnDomNode: typeof s15.listenOnDomNode < "u" ? s15.listenOnDomNode : null, horizontal: typeof s15.horizontal < "u" ? s15.horizontal : 1, horizontalScrollbarSize: typeof s15.horizontalScrollbarSize < "u" ? s15.horizontalScrollbarSize : 10, horizontalSliderSize: typeof s15.horizontalSliderSize < "u" ? s15.horizontalSliderSize : 0, horizontalHasArrows: typeof s15.horizontalHasArrows < "u" ? s15.horizontalHasArrows : false, vertical: typeof s15.vertical < "u" ? s15.vertical : 1, verticalScrollbarSize: typeof s15.verticalScrollbarSize < "u" ? s15.verticalScrollbarSize : 10, verticalHasArrows: typeof s15.verticalHasArrows < "u" ? s15.verticalHasArrows : false, verticalSliderSize: typeof s15.verticalSliderSize < "u" ? s15.verticalSliderSize : 0, scrollByPage: typeof s15.scrollByPage < "u" ? s15.scrollByPage : false };
  return t.horizontalSliderSize = typeof s15.horizontalSliderSize < "u" ? s15.horizontalSliderSize : t.horizontalScrollbarSize, t.verticalSliderSize = typeof s15.verticalSliderSize < "u" ? s15.verticalSliderSize : t.verticalScrollbarSize, Te && (t.className += " mac"), t;
}
var zt = class extends D {
  constructor(e, i, r, n, o2, l, a, u) {
    super();
    this._bufferService = r;
    this._optionsService = a;
    this._renderService = u;
    this._onRequestScrollLines = this._register(new v());
    this.onRequestScrollLines = this._onRequestScrollLines.event;
    this._isSyncing = false;
    this._isHandlingScroll = false;
    this._suppressOnScrollHandler = false;
    let h3 = this._register(new Ri({ forceIntegerValues: false, smoothScrollDuration: this._optionsService.rawOptions.smoothScrollDuration, scheduleAtNextAnimationFrame: (c) => mt(n.window, c) }));
    this._register(this._optionsService.onSpecificOptionChange("smoothScrollDuration", () => {
      h3.setSmoothScrollDuration(this._optionsService.rawOptions.smoothScrollDuration);
    })), this._scrollableElement = this._register(new Kr(i, { vertical: 1, horizontal: 2, useShadows: false, mouseWheelSmoothScroll: true, ...this._getChangeOptions() }, h3)), this._register(this._optionsService.onMultipleOptionChange(["scrollSensitivity", "fastScrollSensitivity", "overviewRuler"], () => this._scrollableElement.updateOptions(this._getChangeOptions()))), this._register(o2.onProtocolChange((c) => {
      this._scrollableElement.updateOptions({ handleMouseWheel: !(c & 16) });
    })), this._scrollableElement.setScrollDimensions({ height: 0, scrollHeight: 0 }), this._register($.runAndSubscribe(l.onChangeColors, () => {
      this._scrollableElement.getDomNode().style.backgroundColor = l.colors.background.css;
    })), e.appendChild(this._scrollableElement.getDomNode()), this._register(C(() => this._scrollableElement.getDomNode().remove())), this._styleElement = n.mainDocument.createElement("style"), i.appendChild(this._styleElement), this._register(C(() => this._styleElement.remove())), this._register($.runAndSubscribe(l.onChangeColors, () => {
      this._styleElement.textContent = [".xterm .xterm-scrollable-element > .scrollbar > .slider {", `  background: ${l.colors.scrollbarSliderBackground.css};`, "}", ".xterm .xterm-scrollable-element > .scrollbar > .slider:hover {", `  background: ${l.colors.scrollbarSliderHoverBackground.css};`, "}", ".xterm .xterm-scrollable-element > .scrollbar > .slider.active {", `  background: ${l.colors.scrollbarSliderActiveBackground.css};`, "}"].join(`
`);
    })), this._register(this._bufferService.onResize(() => this.queueSync())), this._register(this._bufferService.buffers.onBufferActivate(() => {
      this._latestYDisp = void 0, this.queueSync();
    })), this._register(this._bufferService.onScroll(() => this._sync())), this._register(this._scrollableElement.onScroll((c) => this._handleScroll(c)));
  }
  scrollLines(e) {
    let i = this._scrollableElement.getScrollPosition();
    this._scrollableElement.setScrollPosition({ reuseAnimation: true, scrollTop: i.scrollTop + e * this._renderService.dimensions.css.cell.height });
  }
  scrollToLine(e, i) {
    i && (this._latestYDisp = e), this._scrollableElement.setScrollPosition({ reuseAnimation: !i, scrollTop: e * this._renderService.dimensions.css.cell.height });
  }
  _getChangeOptions() {
    return { mouseWheelScrollSensitivity: this._optionsService.rawOptions.scrollSensitivity, fastScrollSensitivity: this._optionsService.rawOptions.fastScrollSensitivity, verticalScrollbarSize: this._optionsService.rawOptions.overviewRuler?.width || 14 };
  }
  queueSync(e) {
    e !== void 0 && (this._latestYDisp = e), this._queuedAnimationFrame === void 0 && (this._queuedAnimationFrame = this._renderService.addRefreshCallback(() => {
      this._queuedAnimationFrame = void 0, this._sync(this._latestYDisp);
    }));
  }
  _sync(e = this._bufferService.buffer.ydisp) {
    !this._renderService || this._isSyncing || (this._isSyncing = true, this._suppressOnScrollHandler = true, this._scrollableElement.setScrollDimensions({ height: this._renderService.dimensions.css.canvas.height, scrollHeight: this._renderService.dimensions.css.cell.height * this._bufferService.buffer.lines.length }), this._suppressOnScrollHandler = false, e !== this._latestYDisp && this._scrollableElement.setScrollPosition({ scrollTop: e * this._renderService.dimensions.css.cell.height }), this._isSyncing = false);
  }
  _handleScroll(e) {
    if (!this._renderService || this._isHandlingScroll || this._suppressOnScrollHandler) return;
    this._isHandlingScroll = true;
    let i = Math.round(e.scrollTop / this._renderService.dimensions.css.cell.height), r = i - this._bufferService.buffer.ydisp;
    r !== 0 && (this._latestYDisp = i, this._onRequestScrollLines.fire(r)), this._isHandlingScroll = false;
  }
};
zt = M([S(2, F), S(3, ae), S(4, rr), S(5, Re), S(6, H), S(7, ce)], zt);
var Gt = class extends D {
  constructor(e, i, r, n, o2) {
    super();
    this._screenElement = e;
    this._bufferService = i;
    this._coreBrowserService = r;
    this._decorationService = n;
    this._renderService = o2;
    this._decorationElements = /* @__PURE__ */ new Map();
    this._altBufferIsActive = false;
    this._dimensionsChanged = false;
    this._container = document.createElement("div"), this._container.classList.add("xterm-decoration-container"), this._screenElement.appendChild(this._container), this._register(this._renderService.onRenderedViewportChange(() => this._doRefreshDecorations())), this._register(this._renderService.onDimensionsChange(() => {
      this._dimensionsChanged = true, this._queueRefresh();
    })), this._register(this._coreBrowserService.onDprChange(() => this._queueRefresh())), this._register(this._bufferService.buffers.onBufferActivate(() => {
      this._altBufferIsActive = this._bufferService.buffer === this._bufferService.buffers.alt;
    })), this._register(this._decorationService.onDecorationRegistered(() => this._queueRefresh())), this._register(this._decorationService.onDecorationRemoved((l) => this._removeDecoration(l))), this._register(C(() => {
      this._container.remove(), this._decorationElements.clear();
    }));
  }
  _queueRefresh() {
    this._animationFrame === void 0 && (this._animationFrame = this._renderService.addRefreshCallback(() => {
      this._doRefreshDecorations(), this._animationFrame = void 0;
    }));
  }
  _doRefreshDecorations() {
    for (let e of this._decorationService.decorations) this._renderDecoration(e);
    this._dimensionsChanged = false;
  }
  _renderDecoration(e) {
    this._refreshStyle(e), this._dimensionsChanged && this._refreshXPosition(e);
  }
  _createElement(e) {
    let i = this._coreBrowserService.mainDocument.createElement("div");
    i.classList.add("xterm-decoration"), i.classList.toggle("xterm-decoration-top-layer", e?.options?.layer === "top"), i.style.width = `${Math.round((e.options.width || 1) * this._renderService.dimensions.css.cell.width)}px`, i.style.height = `${(e.options.height || 1) * this._renderService.dimensions.css.cell.height}px`, i.style.top = `${(e.marker.line - this._bufferService.buffers.active.ydisp) * this._renderService.dimensions.css.cell.height}px`, i.style.lineHeight = `${this._renderService.dimensions.css.cell.height}px`;
    let r = e.options.x ?? 0;
    return r && r > this._bufferService.cols && (i.style.display = "none"), this._refreshXPosition(e, i), i;
  }
  _refreshStyle(e) {
    let i = e.marker.line - this._bufferService.buffers.active.ydisp;
    if (i < 0 || i >= this._bufferService.rows) e.element && (e.element.style.display = "none", e.onRenderEmitter.fire(e.element));
    else {
      let r = this._decorationElements.get(e);
      r || (r = this._createElement(e), e.element = r, this._decorationElements.set(e, r), this._container.appendChild(r), e.onDispose(() => {
        this._decorationElements.delete(e), r.remove();
      })), r.style.display = this._altBufferIsActive ? "none" : "block", this._altBufferIsActive || (r.style.width = `${Math.round((e.options.width || 1) * this._renderService.dimensions.css.cell.width)}px`, r.style.height = `${(e.options.height || 1) * this._renderService.dimensions.css.cell.height}px`, r.style.top = `${i * this._renderService.dimensions.css.cell.height}px`, r.style.lineHeight = `${this._renderService.dimensions.css.cell.height}px`), e.onRenderEmitter.fire(r);
    }
  }
  _refreshXPosition(e, i = e.element) {
    if (!i) return;
    let r = e.options.x ?? 0;
    (e.options.anchor || "left") === "right" ? i.style.right = r ? `${r * this._renderService.dimensions.css.cell.width}px` : "" : i.style.left = r ? `${r * this._renderService.dimensions.css.cell.width}px` : "";
  }
  _removeDecoration(e) {
    this._decorationElements.get(e)?.remove(), this._decorationElements.delete(e), e.dispose();
  }
};
Gt = M([S(1, F), S(2, ae), S(3, Be), S(4, ce)], Gt);
var Gr = class {
  constructor() {
    this._zones = [];
    this._zonePool = [];
    this._zonePoolIndex = 0;
    this._linePadding = { full: 0, left: 0, center: 0, right: 0 };
  }
  get zones() {
    return this._zonePool.length = Math.min(this._zonePool.length, this._zones.length), this._zones;
  }
  clear() {
    this._zones.length = 0, this._zonePoolIndex = 0;
  }
  addDecoration(t) {
    if (t.options.overviewRulerOptions) {
      for (let e of this._zones) if (e.color === t.options.overviewRulerOptions.color && e.position === t.options.overviewRulerOptions.position) {
        if (this._lineIntersectsZone(e, t.marker.line)) return;
        if (this._lineAdjacentToZone(e, t.marker.line, t.options.overviewRulerOptions.position)) {
          this._addLineToZone(e, t.marker.line);
          return;
        }
      }
      if (this._zonePoolIndex < this._zonePool.length) {
        this._zonePool[this._zonePoolIndex].color = t.options.overviewRulerOptions.color, this._zonePool[this._zonePoolIndex].position = t.options.overviewRulerOptions.position, this._zonePool[this._zonePoolIndex].startBufferLine = t.marker.line, this._zonePool[this._zonePoolIndex].endBufferLine = t.marker.line, this._zones.push(this._zonePool[this._zonePoolIndex++]);
        return;
      }
      this._zones.push({ color: t.options.overviewRulerOptions.color, position: t.options.overviewRulerOptions.position, startBufferLine: t.marker.line, endBufferLine: t.marker.line }), this._zonePool.push(this._zones[this._zones.length - 1]), this._zonePoolIndex++;
    }
  }
  setPadding(t) {
    this._linePadding = t;
  }
  _lineIntersectsZone(t, e) {
    return e >= t.startBufferLine && e <= t.endBufferLine;
  }
  _lineAdjacentToZone(t, e, i) {
    return e >= t.startBufferLine - this._linePadding[i || "full"] && e <= t.endBufferLine + this._linePadding[i || "full"];
  }
  _addLineToZone(t, e) {
    t.startBufferLine = Math.min(t.startBufferLine, e), t.endBufferLine = Math.max(t.endBufferLine, e);
  }
};
var We = { full: 0, left: 0, center: 0, right: 0 };
var at = { full: 0, left: 0, center: 0, right: 0 };
var Li = { full: 0, left: 0, center: 0, right: 0 };
var bt = class extends D {
  constructor(e, i, r, n, o2, l, a, u) {
    super();
    this._viewportElement = e;
    this._screenElement = i;
    this._bufferService = r;
    this._decorationService = n;
    this._renderService = o2;
    this._optionsService = l;
    this._themeService = a;
    this._coreBrowserService = u;
    this._colorZoneStore = new Gr();
    this._shouldUpdateDimensions = true;
    this._shouldUpdateAnchor = true;
    this._lastKnownBufferLength = 0;
    this._canvas = this._coreBrowserService.mainDocument.createElement("canvas"), this._canvas.classList.add("xterm-decoration-overview-ruler"), this._refreshCanvasDimensions(), this._viewportElement.parentElement?.insertBefore(this._canvas, this._viewportElement), this._register(C(() => this._canvas?.remove()));
    let h3 = this._canvas.getContext("2d");
    if (h3) this._ctx = h3;
    else throw new Error("Ctx cannot be null");
    this._register(this._decorationService.onDecorationRegistered(() => this._queueRefresh(void 0, true))), this._register(this._decorationService.onDecorationRemoved(() => this._queueRefresh(void 0, true))), this._register(this._renderService.onRenderedViewportChange(() => this._queueRefresh())), this._register(this._bufferService.buffers.onBufferActivate(() => {
      this._canvas.style.display = this._bufferService.buffer === this._bufferService.buffers.alt ? "none" : "block";
    })), this._register(this._bufferService.onScroll(() => {
      this._lastKnownBufferLength !== this._bufferService.buffers.normal.lines.length && (this._refreshDrawHeightConstants(), this._refreshColorZonePadding());
    })), this._register(this._renderService.onRender(() => {
      (!this._containerHeight || this._containerHeight !== this._screenElement.clientHeight) && (this._queueRefresh(true), this._containerHeight = this._screenElement.clientHeight);
    })), this._register(this._coreBrowserService.onDprChange(() => this._queueRefresh(true))), this._register(this._optionsService.onSpecificOptionChange("overviewRuler", () => this._queueRefresh(true))), this._register(this._themeService.onChangeColors(() => this._queueRefresh())), this._queueRefresh(true);
  }
  get _width() {
    return this._optionsService.options.overviewRuler?.width || 0;
  }
  _refreshDrawConstants() {
    let e = Math.floor((this._canvas.width - 1) / 3), i = Math.ceil((this._canvas.width - 1) / 3);
    at.full = this._canvas.width, at.left = e, at.center = i, at.right = e, this._refreshDrawHeightConstants(), Li.full = 1, Li.left = 1, Li.center = 1 + at.left, Li.right = 1 + at.left + at.center;
  }
  _refreshDrawHeightConstants() {
    We.full = Math.round(2 * this._coreBrowserService.dpr);
    let e = this._canvas.height / this._bufferService.buffer.lines.length, i = Math.round(Math.max(Math.min(e, 12), 6) * this._coreBrowserService.dpr);
    We.left = i, We.center = i, We.right = i;
  }
  _refreshColorZonePadding() {
    this._colorZoneStore.setPadding({ full: Math.floor(this._bufferService.buffers.active.lines.length / (this._canvas.height - 1) * We.full), left: Math.floor(this._bufferService.buffers.active.lines.length / (this._canvas.height - 1) * We.left), center: Math.floor(this._bufferService.buffers.active.lines.length / (this._canvas.height - 1) * We.center), right: Math.floor(this._bufferService.buffers.active.lines.length / (this._canvas.height - 1) * We.right) }), this._lastKnownBufferLength = this._bufferService.buffers.normal.lines.length;
  }
  _refreshCanvasDimensions() {
    this._canvas.style.width = `${this._width}px`, this._canvas.width = Math.round(this._width * this._coreBrowserService.dpr), this._canvas.style.height = `${this._screenElement.clientHeight}px`, this._canvas.height = Math.round(this._screenElement.clientHeight * this._coreBrowserService.dpr), this._refreshDrawConstants(), this._refreshColorZonePadding();
  }
  _refreshDecorations() {
    this._shouldUpdateDimensions && this._refreshCanvasDimensions(), this._ctx.clearRect(0, 0, this._canvas.width, this._canvas.height), this._colorZoneStore.clear();
    for (let i of this._decorationService.decorations) this._colorZoneStore.addDecoration(i);
    this._ctx.lineWidth = 1, this._renderRulerOutline();
    let e = this._colorZoneStore.zones;
    for (let i of e) i.position !== "full" && this._renderColorZone(i);
    for (let i of e) i.position === "full" && this._renderColorZone(i);
    this._shouldUpdateDimensions = false, this._shouldUpdateAnchor = false;
  }
  _renderRulerOutline() {
    this._ctx.fillStyle = this._themeService.colors.overviewRulerBorder.css, this._ctx.fillRect(0, 0, 1, this._canvas.height), this._optionsService.rawOptions.overviewRuler.showTopBorder && this._ctx.fillRect(1, 0, this._canvas.width - 1, 1), this._optionsService.rawOptions.overviewRuler.showBottomBorder && this._ctx.fillRect(1, this._canvas.height - 1, this._canvas.width - 1, this._canvas.height);
  }
  _renderColorZone(e) {
    this._ctx.fillStyle = e.color, this._ctx.fillRect(Li[e.position || "full"], Math.round((this._canvas.height - 1) * (e.startBufferLine / this._bufferService.buffers.active.lines.length) - We[e.position || "full"] / 2), at[e.position || "full"], Math.round((this._canvas.height - 1) * ((e.endBufferLine - e.startBufferLine) / this._bufferService.buffers.active.lines.length) + We[e.position || "full"]));
  }
  _queueRefresh(e, i) {
    this._shouldUpdateDimensions = e || this._shouldUpdateDimensions, this._shouldUpdateAnchor = i || this._shouldUpdateAnchor, this._animationFrame === void 0 && (this._animationFrame = this._coreBrowserService.window.requestAnimationFrame(() => {
      this._refreshDecorations(), this._animationFrame = void 0;
    }));
  }
};
bt = M([S(2, F), S(3, Be), S(4, ce), S(5, H), S(6, Re), S(7, ae)], bt);
var b;
((E) => (E.NUL = "\0", E.SOH = "", E.STX = "", E.ETX = "", E.EOT = "", E.ENQ = "", E.ACK = "", E.BEL = "\x07", E.BS = "\b", E.HT = "	", E.LF = `
`, E.VT = "\v", E.FF = "\f", E.CR = "\r", E.SO = "", E.SI = "", E.DLE = "", E.DC1 = "", E.DC2 = "", E.DC3 = "", E.DC4 = "", E.NAK = "", E.SYN = "", E.ETB = "", E.CAN = "", E.EM = "", E.SUB = "", E.ESC = "\x1B", E.FS = "", E.GS = "", E.RS = "", E.US = "", E.SP = " ", E.DEL = "\x7F"))(b || (b = {}));
var Ai;
((g) => (g.PAD = "\x80", g.HOP = "\x81", g.BPH = "\x82", g.NBH = "\x83", g.IND = "\x84", g.NEL = "\x85", g.SSA = "\x86", g.ESA = "\x87", g.HTS = "\x88", g.HTJ = "\x89", g.VTS = "\x8A", g.PLD = "\x8B", g.PLU = "\x8C", g.RI = "\x8D", g.SS2 = "\x8E", g.SS3 = "\x8F", g.DCS = "\x90", g.PU1 = "\x91", g.PU2 = "\x92", g.STS = "\x93", g.CCH = "\x94", g.MW = "\x95", g.SPA = "\x96", g.EPA = "\x97", g.SOS = "\x98", g.SGCI = "\x99", g.SCI = "\x9A", g.CSI = "\x9B", g.ST = "\x9C", g.OSC = "\x9D", g.PM = "\x9E", g.APC = "\x9F"))(Ai || (Ai = {}));
var fs;
((t) => t.ST = `${b.ESC}\\`)(fs || (fs = {}));
var $t = class {
  constructor(t, e, i, r, n, o2) {
    this._textarea = t;
    this._compositionView = e;
    this._bufferService = i;
    this._optionsService = r;
    this._coreService = n;
    this._renderService = o2;
    this._isComposing = false, this._isSendingComposition = false, this._compositionPosition = { start: 0, end: 0 }, this._dataAlreadySent = "";
  }
  get isComposing() {
    return this._isComposing;
  }
  compositionstart() {
    this._isComposing = true, this._compositionPosition.start = this._textarea.value.length, this._compositionView.textContent = "", this._dataAlreadySent = "", this._compositionView.classList.add("active");
  }
  compositionupdate(t) {
    this._compositionView.textContent = t.data, this.updateCompositionElements(), setTimeout(() => {
      this._compositionPosition.end = this._textarea.value.length;
    }, 0);
  }
  compositionend() {
    this._finalizeComposition(true);
  }
  keydown(t) {
    if (this._isComposing || this._isSendingComposition) {
      if (t.keyCode === 20 || t.keyCode === 229 || t.keyCode === 16 || t.keyCode === 17 || t.keyCode === 18) return false;
      this._finalizeComposition(false);
    }
    return t.keyCode === 229 ? (this._handleAnyTextareaChanges(), false) : true;
  }
  _finalizeComposition(t) {
    if (this._compositionView.classList.remove("active"), this._isComposing = false, t) {
      let e = { start: this._compositionPosition.start, end: this._compositionPosition.end };
      this._isSendingComposition = true, setTimeout(() => {
        if (this._isSendingComposition) {
          this._isSendingComposition = false;
          let i;
          e.start += this._dataAlreadySent.length, this._isComposing ? i = this._textarea.value.substring(e.start, this._compositionPosition.start) : i = this._textarea.value.substring(e.start), i.length > 0 && this._coreService.triggerDataEvent(i, true);
        }
      }, 0);
    } else {
      this._isSendingComposition = false;
      let e = this._textarea.value.substring(this._compositionPosition.start, this._compositionPosition.end);
      this._coreService.triggerDataEvent(e, true);
    }
  }
  _handleAnyTextareaChanges() {
    let t = this._textarea.value;
    setTimeout(() => {
      if (!this._isComposing) {
        let e = this._textarea.value, i = e.replace(t, "");
        this._dataAlreadySent = i, e.length > t.length ? this._coreService.triggerDataEvent(i, true) : e.length < t.length ? this._coreService.triggerDataEvent(`${b.DEL}`, true) : e.length === t.length && e !== t && this._coreService.triggerDataEvent(e, true);
      }
    }, 0);
  }
  updateCompositionElements(t) {
    if (this._isComposing) {
      if (this._bufferService.buffer.isCursorInViewport) {
        let e = Math.min(this._bufferService.buffer.x, this._bufferService.cols - 1), i = this._renderService.dimensions.css.cell.height, r = this._bufferService.buffer.y * this._renderService.dimensions.css.cell.height, n = e * this._renderService.dimensions.css.cell.width;
        this._compositionView.style.left = n + "px", this._compositionView.style.top = r + "px", this._compositionView.style.height = i + "px", this._compositionView.style.lineHeight = i + "px", this._compositionView.style.fontFamily = this._optionsService.rawOptions.fontFamily, this._compositionView.style.fontSize = this._optionsService.rawOptions.fontSize + "px";
        let o2 = this._compositionView.getBoundingClientRect();
        this._textarea.style.left = n + "px", this._textarea.style.top = r + "px", this._textarea.style.width = Math.max(o2.width, 1) + "px", this._textarea.style.height = Math.max(o2.height, 1) + "px", this._textarea.style.lineHeight = o2.height + "px";
      }
      t || setTimeout(() => this.updateCompositionElements(true), 0);
    }
  }
};
$t = M([S(2, F), S(3, H), S(4, ge), S(5, ce)], $t);
var ue = 0;
var he = 0;
var de = 0;
var J = 0;
var ps = { css: "#00000000", rgba: 0 };
var j;
((i) => {
  function s15(r, n, o2, l) {
    return l !== void 0 ? `#${vt(r)}${vt(n)}${vt(o2)}${vt(l)}` : `#${vt(r)}${vt(n)}${vt(o2)}`;
  }
  i.toCss = s15;
  function t(r, n, o2, l = 255) {
    return (r << 24 | n << 16 | o2 << 8 | l) >>> 0;
  }
  i.toRgba = t;
  function e(r, n, o2, l) {
    return { css: i.toCss(r, n, o2, l), rgba: i.toRgba(r, n, o2, l) };
  }
  i.toColor = e;
})(j || (j = {}));
var U;
((l) => {
  function s15(a, u) {
    if (J = (u.rgba & 255) / 255, J === 1) return { css: u.css, rgba: u.rgba };
    let h3 = u.rgba >> 24 & 255, c = u.rgba >> 16 & 255, d = u.rgba >> 8 & 255, _2 = a.rgba >> 24 & 255, p = a.rgba >> 16 & 255, m = a.rgba >> 8 & 255;
    ue = _2 + Math.round((h3 - _2) * J), he = p + Math.round((c - p) * J), de = m + Math.round((d - m) * J);
    let f = j.toCss(ue, he, de), A = j.toRgba(ue, he, de);
    return { css: f, rgba: A };
  }
  l.blend = s15;
  function t(a) {
    return (a.rgba & 255) === 255;
  }
  l.isOpaque = t;
  function e(a, u, h3) {
    let c = $r.ensureContrastRatio(a.rgba, u.rgba, h3);
    if (c) return j.toColor(c >> 24 & 255, c >> 16 & 255, c >> 8 & 255);
  }
  l.ensureContrastRatio = e;
  function i(a) {
    let u = (a.rgba | 255) >>> 0;
    return [ue, he, de] = $r.toChannels(u), { css: j.toCss(ue, he, de), rgba: u };
  }
  l.opaque = i;
  function r(a, u) {
    return J = Math.round(u * 255), [ue, he, de] = $r.toChannels(a.rgba), { css: j.toCss(ue, he, de, J), rgba: j.toRgba(ue, he, de, J) };
  }
  l.opacity = r;
  function n(a, u) {
    return J = a.rgba & 255, r(a, J * u / 255);
  }
  l.multiplyOpacity = n;
  function o2(a) {
    return [a.rgba >> 24 & 255, a.rgba >> 16 & 255, a.rgba >> 8 & 255];
  }
  l.toColorRGB = o2;
})(U || (U = {}));
var z;
((i) => {
  let s15, t;
  try {
    let r = document.createElement("canvas");
    r.width = 1, r.height = 1;
    let n = r.getContext("2d", { willReadFrequently: true });
    n && (s15 = n, s15.globalCompositeOperation = "copy", t = s15.createLinearGradient(0, 0, 1, 1));
  } catch {
  }
  function e(r) {
    if (r.match(/#[\da-f]{3,8}/i)) switch (r.length) {
      case 4:
        return ue = parseInt(r.slice(1, 2).repeat(2), 16), he = parseInt(r.slice(2, 3).repeat(2), 16), de = parseInt(r.slice(3, 4).repeat(2), 16), j.toColor(ue, he, de);
      case 5:
        return ue = parseInt(r.slice(1, 2).repeat(2), 16), he = parseInt(r.slice(2, 3).repeat(2), 16), de = parseInt(r.slice(3, 4).repeat(2), 16), J = parseInt(r.slice(4, 5).repeat(2), 16), j.toColor(ue, he, de, J);
      case 7:
        return { css: r, rgba: (parseInt(r.slice(1), 16) << 8 | 255) >>> 0 };
      case 9:
        return { css: r, rgba: parseInt(r.slice(1), 16) >>> 0 };
    }
    let n = r.match(/rgba?\(\s*(\d{1,3})\s*,\s*(\d{1,3})\s*,\s*(\d{1,3})\s*(,\s*(0|1|\d?\.(\d+))\s*)?\)/);
    if (n) return ue = parseInt(n[1]), he = parseInt(n[2]), de = parseInt(n[3]), J = Math.round((n[5] === void 0 ? 1 : parseFloat(n[5])) * 255), j.toColor(ue, he, de, J);
    if (!s15 || !t) throw new Error("css.toColor: Unsupported css format");
    if (s15.fillStyle = t, s15.fillStyle = r, typeof s15.fillStyle != "string") throw new Error("css.toColor: Unsupported css format");
    if (s15.fillRect(0, 0, 1, 1), [ue, he, de, J] = s15.getImageData(0, 0, 1, 1).data, J !== 255) throw new Error("css.toColor: Unsupported css format");
    return { rgba: j.toRgba(ue, he, de, J), css: r };
  }
  i.toColor = e;
})(z || (z = {}));
var ve;
((e) => {
  function s15(i) {
    return t(i >> 16 & 255, i >> 8 & 255, i & 255);
  }
  e.relativeLuminance = s15;
  function t(i, r, n) {
    let o2 = i / 255, l = r / 255, a = n / 255, u = o2 <= 0.03928 ? o2 / 12.92 : Math.pow((o2 + 0.055) / 1.055, 2.4), h3 = l <= 0.03928 ? l / 12.92 : Math.pow((l + 0.055) / 1.055, 2.4), c = a <= 0.03928 ? a / 12.92 : Math.pow((a + 0.055) / 1.055, 2.4);
    return u * 0.2126 + h3 * 0.7152 + c * 0.0722;
  }
  e.relativeLuminance2 = t;
})(ve || (ve = {}));
var $r;
((n) => {
  function s15(o2, l) {
    if (J = (l & 255) / 255, J === 1) return l;
    let a = l >> 24 & 255, u = l >> 16 & 255, h3 = l >> 8 & 255, c = o2 >> 24 & 255, d = o2 >> 16 & 255, _2 = o2 >> 8 & 255;
    return ue = c + Math.round((a - c) * J), he = d + Math.round((u - d) * J), de = _2 + Math.round((h3 - _2) * J), j.toRgba(ue, he, de);
  }
  n.blend = s15;
  function t(o2, l, a) {
    let u = ve.relativeLuminance(o2 >> 8), h3 = ve.relativeLuminance(l >> 8);
    if (Xe(u, h3) < a) {
      if (h3 < u) {
        let p = e(o2, l, a), m = Xe(u, ve.relativeLuminance(p >> 8));
        if (m < a) {
          let f = i(o2, l, a), A = Xe(u, ve.relativeLuminance(f >> 8));
          return m > A ? p : f;
        }
        return p;
      }
      let d = i(o2, l, a), _2 = Xe(u, ve.relativeLuminance(d >> 8));
      if (_2 < a) {
        let p = e(o2, l, a), m = Xe(u, ve.relativeLuminance(p >> 8));
        return _2 > m ? d : p;
      }
      return d;
    }
  }
  n.ensureContrastRatio = t;
  function e(o2, l, a) {
    let u = o2 >> 24 & 255, h3 = o2 >> 16 & 255, c = o2 >> 8 & 255, d = l >> 24 & 255, _2 = l >> 16 & 255, p = l >> 8 & 255, m = Xe(ve.relativeLuminance2(d, _2, p), ve.relativeLuminance2(u, h3, c));
    for (; m < a && (d > 0 || _2 > 0 || p > 0); ) d -= Math.max(0, Math.ceil(d * 0.1)), _2 -= Math.max(0, Math.ceil(_2 * 0.1)), p -= Math.max(0, Math.ceil(p * 0.1)), m = Xe(ve.relativeLuminance2(d, _2, p), ve.relativeLuminance2(u, h3, c));
    return (d << 24 | _2 << 16 | p << 8 | 255) >>> 0;
  }
  n.reduceLuminance = e;
  function i(o2, l, a) {
    let u = o2 >> 24 & 255, h3 = o2 >> 16 & 255, c = o2 >> 8 & 255, d = l >> 24 & 255, _2 = l >> 16 & 255, p = l >> 8 & 255, m = Xe(ve.relativeLuminance2(d, _2, p), ve.relativeLuminance2(u, h3, c));
    for (; m < a && (d < 255 || _2 < 255 || p < 255); ) d = Math.min(255, d + Math.ceil((255 - d) * 0.1)), _2 = Math.min(255, _2 + Math.ceil((255 - _2) * 0.1)), p = Math.min(255, p + Math.ceil((255 - p) * 0.1)), m = Xe(ve.relativeLuminance2(d, _2, p), ve.relativeLuminance2(u, h3, c));
    return (d << 24 | _2 << 16 | p << 8 | 255) >>> 0;
  }
  n.increaseLuminance = i;
  function r(o2) {
    return [o2 >> 24 & 255, o2 >> 16 & 255, o2 >> 8 & 255, o2 & 255];
  }
  n.toChannels = r;
})($r || ($r = {}));
function vt(s15) {
  let t = s15.toString(16);
  return t.length < 2 ? "0" + t : t;
}
function Xe(s15, t) {
  return s15 < t ? (t + 0.05) / (s15 + 0.05) : (s15 + 0.05) / (t + 0.05);
}
var Vr = class extends De {
  constructor(e, i, r) {
    super();
    this.content = 0;
    this.combinedData = "";
    this.fg = e.fg, this.bg = e.bg, this.combinedData = i, this._width = r;
  }
  isCombined() {
    return 2097152;
  }
  getWidth() {
    return this._width;
  }
  getChars() {
    return this.combinedData;
  }
  getCode() {
    return 2097151;
  }
  setFromCharData(e) {
    throw new Error("not implemented");
  }
  getAsCharData() {
    return [this.fg, this.getChars(), this.getWidth(), this.getCode()];
  }
};
var ct = class {
  constructor(t) {
    this._bufferService = t;
    this._characterJoiners = [];
    this._nextCharacterJoinerId = 0;
    this._workCell = new q();
  }
  register(t) {
    let e = { id: this._nextCharacterJoinerId++, handler: t };
    return this._characterJoiners.push(e), e.id;
  }
  deregister(t) {
    for (let e = 0; e < this._characterJoiners.length; e++) if (this._characterJoiners[e].id === t) return this._characterJoiners.splice(e, 1), true;
    return false;
  }
  getJoinedCharacters(t) {
    if (this._characterJoiners.length === 0) return [];
    let e = this._bufferService.buffer.lines.get(t);
    if (!e || e.length === 0) return [];
    let i = [], r = e.translateToString(true), n = 0, o2 = 0, l = 0, a = e.getFg(0), u = e.getBg(0);
    for (let h3 = 0; h3 < e.getTrimmedLength(); h3++) if (e.loadCell(h3, this._workCell), this._workCell.getWidth() !== 0) {
      if (this._workCell.fg !== a || this._workCell.bg !== u) {
        if (h3 - n > 1) {
          let c = this._getJoinedRanges(r, l, o2, e, n);
          for (let d = 0; d < c.length; d++) i.push(c[d]);
        }
        n = h3, l = o2, a = this._workCell.fg, u = this._workCell.bg;
      }
      o2 += this._workCell.getChars().length || we.length;
    }
    if (this._bufferService.cols - n > 1) {
      let h3 = this._getJoinedRanges(r, l, o2, e, n);
      for (let c = 0; c < h3.length; c++) i.push(h3[c]);
    }
    return i;
  }
  _getJoinedRanges(t, e, i, r, n) {
    let o2 = t.substring(e, i), l = [];
    try {
      l = this._characterJoiners[0].handler(o2);
    } catch (a) {
      console.error(a);
    }
    for (let a = 1; a < this._characterJoiners.length; a++) try {
      let u = this._characterJoiners[a].handler(o2);
      for (let h3 = 0; h3 < u.length; h3++) ct._mergeRanges(l, u[h3]);
    } catch (u) {
      console.error(u);
    }
    return this._stringRangesToCellRanges(l, r, n), l;
  }
  _stringRangesToCellRanges(t, e, i) {
    let r = 0, n = false, o2 = 0, l = t[r];
    if (l) {
      for (let a = i; a < this._bufferService.cols; a++) {
        let u = e.getWidth(a), h3 = e.getString(a).length || we.length;
        if (u !== 0) {
          if (!n && l[0] <= o2 && (l[0] = a, n = true), l[1] <= o2) {
            if (l[1] = a, l = t[++r], !l) break;
            l[0] <= o2 ? (l[0] = a, n = true) : n = false;
          }
          o2 += h3;
        }
      }
      l && (l[1] = this._bufferService.cols);
    }
  }
  static _mergeRanges(t, e) {
    let i = false;
    for (let r = 0; r < t.length; r++) {
      let n = t[r];
      if (i) {
        if (e[1] <= n[0]) return t[r - 1][1] = e[1], t;
        if (e[1] <= n[1]) return t[r - 1][1] = Math.max(e[1], n[1]), t.splice(r, 1), t;
        t.splice(r, 1), r--;
      } else {
        if (e[1] <= n[0]) return t.splice(r, 0, e), t;
        if (e[1] <= n[1]) return n[0] = Math.min(e[0], n[0]), t;
        e[0] < n[1] && (n[0] = Math.min(e[0], n[0]), i = true);
        continue;
      }
    }
    return i ? t[t.length - 1][1] = e[1] : t.push(e), t;
  }
};
ct = M([S(0, F)], ct);
function Oa(s15) {
  return 57508 <= s15 && s15 <= 57558;
}
function Ba(s15) {
  return 9472 <= s15 && s15 <= 9631;
}
function $o(s15) {
  return Oa(s15) || Ba(s15);
}
function Vo() {
  return { css: { canvas: qr(), cell: qr() }, device: { canvas: qr(), cell: qr(), char: { width: 0, height: 0, left: 0, top: 0 } } };
}
function qr() {
  return { width: 0, height: 0 };
}
var Vt = class {
  constructor(t, e, i, r, n, o2, l) {
    this._document = t;
    this._characterJoinerService = e;
    this._optionsService = i;
    this._coreBrowserService = r;
    this._coreService = n;
    this._decorationService = o2;
    this._themeService = l;
    this._workCell = new q();
    this._columnSelectMode = false;
    this.defaultSpacing = 0;
  }
  handleSelectionChanged(t, e, i) {
    this._selectionStart = t, this._selectionEnd = e, this._columnSelectMode = i;
  }
  createRow(t, e, i, r, n, o2, l, a, u, h3, c) {
    let d = [], _2 = this._characterJoinerService.getJoinedCharacters(e), p = this._themeService.colors, m = t.getNoBgTrimmedLength();
    i && m < o2 + 1 && (m = o2 + 1);
    let f, A = 0, R = "", O = 0, I = 0, k = 0, P = 0, oe = false, Me = 0, Pe = false, Ke = 0, di = 0, V = [], Qe = h3 !== -1 && c !== -1;
    for (let y = 0; y < m; y++) {
      t.loadCell(y, this._workCell);
      let T = this._workCell.getWidth();
      if (T === 0) continue;
      let g = false, w = y >= di, E = y, x = this._workCell;
      if (_2.length > 0 && y === _2[0][0] && w) {
        let W = _2.shift(), An = this._isCellInSelection(W[0], e);
        for (O = W[0] + 1; O < W[1]; O++) w && (w = An === this._isCellInSelection(O, e));
        w && (w = !i || o2 < W[0] || o2 >= W[1]), w ? (g = true, x = new Vr(this._workCell, t.translateToString(true, W[0], W[1]), W[1] - W[0]), E = W[1] - 1, T = x.getWidth()) : di = W[1];
      }
      let N = this._isCellInSelection(y, e), Z = i && y === o2, te = Qe && y >= h3 && y <= c, Oe = false;
      this._decorationService.forEachDecorationAtCell(y, e, void 0, (W) => {
        Oe = true;
      });
      let ze = x.getChars() || we;
      if (ze === " " && (x.isUnderline() || x.isOverline()) && (ze = "\xA0"), Ke = T * a - u.get(ze, x.isBold(), x.isItalic()), !f) f = this._document.createElement("span");
      else if (A && (N && Pe || !N && !Pe && x.bg === I) && (N && Pe && p.selectionForeground || x.fg === k) && x.extended.ext === P && te === oe && Ke === Me && !Z && !g && !Oe && w) {
        x.isInvisible() ? R += we : R += ze, A++;
        continue;
      } else A && (f.textContent = R), f = this._document.createElement("span"), A = 0, R = "";
      if (I = x.bg, k = x.fg, P = x.extended.ext, oe = te, Me = Ke, Pe = N, g && o2 >= y && o2 <= E && (o2 = y), !this._coreService.isCursorHidden && Z && this._coreService.isCursorInitialized) {
        if (V.push("xterm-cursor"), this._coreBrowserService.isFocused) l && V.push("xterm-cursor-blink"), V.push(r === "bar" ? "xterm-cursor-bar" : r === "underline" ? "xterm-cursor-underline" : "xterm-cursor-block");
        else if (n) switch (n) {
          case "outline":
            V.push("xterm-cursor-outline");
            break;
          case "block":
            V.push("xterm-cursor-block");
            break;
          case "bar":
            V.push("xterm-cursor-bar");
            break;
          case "underline":
            V.push("xterm-cursor-underline");
            break;
          default:
            break;
        }
      }
      if (x.isBold() && V.push("xterm-bold"), x.isItalic() && V.push("xterm-italic"), x.isDim() && V.push("xterm-dim"), x.isInvisible() ? R = we : R = x.getChars() || we, x.isUnderline() && (V.push(`xterm-underline-${x.extended.underlineStyle}`), R === " " && (R = "\xA0"), !x.isUnderlineColorDefault())) if (x.isUnderlineColorRGB()) f.style.textDecorationColor = `rgb(${De.toColorRGB(x.getUnderlineColor()).join(",")})`;
      else {
        let W = x.getUnderlineColor();
        this._optionsService.rawOptions.drawBoldTextInBrightColors && x.isBold() && W < 8 && (W += 8), f.style.textDecorationColor = p.ansi[W].css;
      }
      x.isOverline() && (V.push("xterm-overline"), R === " " && (R = "\xA0")), x.isStrikethrough() && V.push("xterm-strikethrough"), te && (f.style.textDecoration = "underline");
      let le = x.getFgColor(), et = x.getFgColorMode(), me = x.getBgColor(), ht = x.getBgColorMode(), fi = !!x.isInverse();
      if (fi) {
        let W = le;
        le = me, me = W;
        let An = et;
        et = ht, ht = An;
      }
      let tt, Qi, pi = false;
      this._decorationService.forEachDecorationAtCell(y, e, void 0, (W) => {
        W.options.layer !== "top" && pi || (W.backgroundColorRGB && (ht = 50331648, me = W.backgroundColorRGB.rgba >> 8 & 16777215, tt = W.backgroundColorRGB), W.foregroundColorRGB && (et = 50331648, le = W.foregroundColorRGB.rgba >> 8 & 16777215, Qi = W.foregroundColorRGB), pi = W.options.layer === "top");
      }), !pi && N && (tt = this._coreBrowserService.isFocused ? p.selectionBackgroundOpaque : p.selectionInactiveBackgroundOpaque, me = tt.rgba >> 8 & 16777215, ht = 50331648, pi = true, p.selectionForeground && (et = 50331648, le = p.selectionForeground.rgba >> 8 & 16777215, Qi = p.selectionForeground)), pi && V.push("xterm-decoration-top");
      let it;
      switch (ht) {
        case 16777216:
        case 33554432:
          it = p.ansi[me], V.push(`xterm-bg-${me}`);
          break;
        case 50331648:
          it = j.toColor(me >> 16, me >> 8 & 255, me & 255), this._addStyle(f, `background-color:#${qo((me >>> 0).toString(16), "0", 6)}`);
          break;
        case 0:
        default:
          fi ? (it = p.foreground, V.push(`xterm-bg-${257}`)) : it = p.background;
      }
      switch (tt || x.isDim() && (tt = U.multiplyOpacity(it, 0.5)), et) {
        case 16777216:
        case 33554432:
          x.isBold() && le < 8 && this._optionsService.rawOptions.drawBoldTextInBrightColors && (le += 8), this._applyMinimumContrast(f, it, p.ansi[le], x, tt, void 0) || V.push(`xterm-fg-${le}`);
          break;
        case 50331648:
          let W = j.toColor(le >> 16 & 255, le >> 8 & 255, le & 255);
          this._applyMinimumContrast(f, it, W, x, tt, Qi) || this._addStyle(f, `color:#${qo(le.toString(16), "0", 6)}`);
          break;
        case 0:
        default:
          this._applyMinimumContrast(f, it, p.foreground, x, tt, Qi) || fi && V.push(`xterm-fg-${257}`);
      }
      V.length && (f.className = V.join(" "), V.length = 0), !Z && !g && !Oe && w ? A++ : f.textContent = R, Ke !== this.defaultSpacing && (f.style.letterSpacing = `${Ke}px`), d.push(f), y = E;
    }
    return f && A && (f.textContent = R), d;
  }
  _applyMinimumContrast(t, e, i, r, n, o2) {
    if (this._optionsService.rawOptions.minimumContrastRatio === 1 || $o(r.getCode())) return false;
    let l = this._getContrastCache(r), a;
    if (!n && !o2 && (a = l.getColor(e.rgba, i.rgba)), a === void 0) {
      let u = this._optionsService.rawOptions.minimumContrastRatio / (r.isDim() ? 2 : 1);
      a = U.ensureContrastRatio(n || e, o2 || i, u), l.setColor((n || e).rgba, (o2 || i).rgba, a ?? null);
    }
    return a ? (this._addStyle(t, `color:${a.css}`), true) : false;
  }
  _getContrastCache(t) {
    return t.isDim() ? this._themeService.colors.halfContrastCache : this._themeService.colors.contrastCache;
  }
  _addStyle(t, e) {
    t.setAttribute("style", `${t.getAttribute("style") || ""}${e};`);
  }
  _isCellInSelection(t, e) {
    let i = this._selectionStart, r = this._selectionEnd;
    return !i || !r ? false : this._columnSelectMode ? i[0] <= r[0] ? t >= i[0] && e >= i[1] && t < r[0] && e <= r[1] : t < i[0] && e >= i[1] && t >= r[0] && e <= r[1] : e > i[1] && e < r[1] || i[1] === r[1] && e === i[1] && t >= i[0] && t < r[0] || i[1] < r[1] && e === r[1] && t < r[0] || i[1] < r[1] && e === i[1] && t >= i[0];
  }
};
Vt = M([S(1, or), S(2, H), S(3, ae), S(4, ge), S(5, Be), S(6, Re)], Vt);
function qo(s15, t, e) {
  for (; s15.length < e; ) s15 = t + s15;
  return s15;
}
var Yr = class {
  constructor(t, e) {
    this._flat = new Float32Array(256);
    this._font = "";
    this._fontSize = 0;
    this._weight = "normal";
    this._weightBold = "bold";
    this._measureElements = [];
    this._container = t.createElement("div"), this._container.classList.add("xterm-width-cache-measure-container"), this._container.setAttribute("aria-hidden", "true"), this._container.style.whiteSpace = "pre", this._container.style.fontKerning = "none";
    let i = t.createElement("span");
    i.classList.add("xterm-char-measure-element");
    let r = t.createElement("span");
    r.classList.add("xterm-char-measure-element"), r.style.fontWeight = "bold";
    let n = t.createElement("span");
    n.classList.add("xterm-char-measure-element"), n.style.fontStyle = "italic";
    let o2 = t.createElement("span");
    o2.classList.add("xterm-char-measure-element"), o2.style.fontWeight = "bold", o2.style.fontStyle = "italic", this._measureElements = [i, r, n, o2], this._container.appendChild(i), this._container.appendChild(r), this._container.appendChild(n), this._container.appendChild(o2), e.appendChild(this._container), this.clear();
  }
  dispose() {
    this._container.remove(), this._measureElements.length = 0, this._holey = void 0;
  }
  clear() {
    this._flat.fill(-9999), this._holey = /* @__PURE__ */ new Map();
  }
  setFont(t, e, i, r) {
    t === this._font && e === this._fontSize && i === this._weight && r === this._weightBold || (this._font = t, this._fontSize = e, this._weight = i, this._weightBold = r, this._container.style.fontFamily = this._font, this._container.style.fontSize = `${this._fontSize}px`, this._measureElements[0].style.fontWeight = `${i}`, this._measureElements[1].style.fontWeight = `${r}`, this._measureElements[2].style.fontWeight = `${i}`, this._measureElements[3].style.fontWeight = `${r}`, this.clear());
  }
  get(t, e, i) {
    let r = 0;
    if (!e && !i && t.length === 1 && (r = t.charCodeAt(0)) < 256) {
      if (this._flat[r] !== -9999) return this._flat[r];
      let l = this._measure(t, 0);
      return l > 0 && (this._flat[r] = l), l;
    }
    let n = t;
    e && (n += "B"), i && (n += "I");
    let o2 = this._holey.get(n);
    if (o2 === void 0) {
      let l = 0;
      e && (l |= 1), i && (l |= 2), o2 = this._measure(t, l), o2 > 0 && this._holey.set(n, o2);
    }
    return o2;
  }
  _measure(t, e) {
    let i = this._measureElements[e];
    return i.textContent = t.repeat(32), i.offsetWidth / 32;
  }
};
var ms = class {
  constructor() {
    this.clear();
  }
  clear() {
    this.hasSelection = false, this.columnSelectMode = false, this.viewportStartRow = 0, this.viewportEndRow = 0, this.viewportCappedStartRow = 0, this.viewportCappedEndRow = 0, this.startCol = 0, this.endCol = 0, this.selectionStart = void 0, this.selectionEnd = void 0;
  }
  update(t, e, i, r = false) {
    if (this.selectionStart = e, this.selectionEnd = i, !e || !i || e[0] === i[0] && e[1] === i[1]) {
      this.clear();
      return;
    }
    let n = t.buffers.active.ydisp, o2 = e[1] - n, l = i[1] - n, a = Math.max(o2, 0), u = Math.min(l, t.rows - 1);
    if (a >= t.rows || u < 0) {
      this.clear();
      return;
    }
    this.hasSelection = true, this.columnSelectMode = r, this.viewportStartRow = o2, this.viewportEndRow = l, this.viewportCappedStartRow = a, this.viewportCappedEndRow = u, this.startCol = e[0], this.endCol = i[0];
  }
  isCellSelected(t, e, i) {
    return this.hasSelection ? (i -= t.buffer.active.viewportY, this.columnSelectMode ? this.startCol <= this.endCol ? e >= this.startCol && i >= this.viewportCappedStartRow && e < this.endCol && i <= this.viewportCappedEndRow : e < this.startCol && i >= this.viewportCappedStartRow && e >= this.endCol && i <= this.viewportCappedEndRow : i > this.viewportStartRow && i < this.viewportEndRow || this.viewportStartRow === this.viewportEndRow && i === this.viewportStartRow && e >= this.startCol && e < this.endCol || this.viewportStartRow < this.viewportEndRow && i === this.viewportEndRow && e < this.endCol || this.viewportStartRow < this.viewportEndRow && i === this.viewportStartRow && e >= this.startCol) : false;
  }
};
function Yo() {
  return new ms();
}
var _s = "xterm-dom-renderer-owner-";
var Le = "xterm-rows";
var jr = "xterm-fg-";
var jo = "xterm-bg-";
var ki = "xterm-focus";
var Xr = "xterm-selection";
var Na = 1;
var Yt = class extends D {
  constructor(e, i, r, n, o2, l, a, u, h3, c, d, _2, p, m) {
    super();
    this._terminal = e;
    this._document = i;
    this._element = r;
    this._screenElement = n;
    this._viewportElement = o2;
    this._helperContainer = l;
    this._linkifier2 = a;
    this._charSizeService = h3;
    this._optionsService = c;
    this._bufferService = d;
    this._coreService = _2;
    this._coreBrowserService = p;
    this._themeService = m;
    this._terminalClass = Na++;
    this._rowElements = [];
    this._selectionRenderModel = Yo();
    this.onRequestRedraw = this._register(new v()).event;
    this._rowContainer = this._document.createElement("div"), this._rowContainer.classList.add(Le), this._rowContainer.style.lineHeight = "normal", this._rowContainer.setAttribute("aria-hidden", "true"), this._refreshRowElements(this._bufferService.cols, this._bufferService.rows), this._selectionContainer = this._document.createElement("div"), this._selectionContainer.classList.add(Xr), this._selectionContainer.setAttribute("aria-hidden", "true"), this.dimensions = Vo(), this._updateDimensions(), this._register(this._optionsService.onOptionChange(() => this._handleOptionsChanged())), this._register(this._themeService.onChangeColors((f) => this._injectCss(f))), this._injectCss(this._themeService.colors), this._rowFactory = u.createInstance(Vt, document), this._element.classList.add(_s + this._terminalClass), this._screenElement.appendChild(this._rowContainer), this._screenElement.appendChild(this._selectionContainer), this._register(this._linkifier2.onShowLinkUnderline((f) => this._handleLinkHover(f))), this._register(this._linkifier2.onHideLinkUnderline((f) => this._handleLinkLeave(f))), this._register(C(() => {
      this._element.classList.remove(_s + this._terminalClass), this._rowContainer.remove(), this._selectionContainer.remove(), this._widthCache.dispose(), this._themeStyleElement.remove(), this._dimensionsStyleElement.remove();
    })), this._widthCache = new Yr(this._document, this._helperContainer), this._widthCache.setFont(this._optionsService.rawOptions.fontFamily, this._optionsService.rawOptions.fontSize, this._optionsService.rawOptions.fontWeight, this._optionsService.rawOptions.fontWeightBold), this._setDefaultSpacing();
  }
  _updateDimensions() {
    let e = this._coreBrowserService.dpr;
    this.dimensions.device.char.width = this._charSizeService.width * e, this.dimensions.device.char.height = Math.ceil(this._charSizeService.height * e), this.dimensions.device.cell.width = this.dimensions.device.char.width + Math.round(this._optionsService.rawOptions.letterSpacing), this.dimensions.device.cell.height = Math.floor(this.dimensions.device.char.height * this._optionsService.rawOptions.lineHeight), this.dimensions.device.char.left = 0, this.dimensions.device.char.top = 0, this.dimensions.device.canvas.width = this.dimensions.device.cell.width * this._bufferService.cols, this.dimensions.device.canvas.height = this.dimensions.device.cell.height * this._bufferService.rows, this.dimensions.css.canvas.width = Math.round(this.dimensions.device.canvas.width / e), this.dimensions.css.canvas.height = Math.round(this.dimensions.device.canvas.height / e), this.dimensions.css.cell.width = this.dimensions.css.canvas.width / this._bufferService.cols, this.dimensions.css.cell.height = this.dimensions.css.canvas.height / this._bufferService.rows;
    for (let r of this._rowElements) r.style.width = `${this.dimensions.css.canvas.width}px`, r.style.height = `${this.dimensions.css.cell.height}px`, r.style.lineHeight = `${this.dimensions.css.cell.height}px`, r.style.overflow = "hidden";
    this._dimensionsStyleElement || (this._dimensionsStyleElement = this._document.createElement("style"), this._screenElement.appendChild(this._dimensionsStyleElement));
    let i = `${this._terminalSelector} .${Le} span { display: inline-block; height: 100%; vertical-align: top;}`;
    this._dimensionsStyleElement.textContent = i, this._selectionContainer.style.height = this._viewportElement.style.height, this._screenElement.style.width = `${this.dimensions.css.canvas.width}px`, this._screenElement.style.height = `${this.dimensions.css.canvas.height}px`;
  }
  _injectCss(e) {
    this._themeStyleElement || (this._themeStyleElement = this._document.createElement("style"), this._screenElement.appendChild(this._themeStyleElement));
    let i = `${this._terminalSelector} .${Le} { pointer-events: none; color: ${e.foreground.css}; font-family: ${this._optionsService.rawOptions.fontFamily}; font-size: ${this._optionsService.rawOptions.fontSize}px; font-kerning: none; white-space: pre}`;
    i += `${this._terminalSelector} .${Le} .xterm-dim { color: ${U.multiplyOpacity(e.foreground, 0.5).css};}`, i += `${this._terminalSelector} span:not(.xterm-bold) { font-weight: ${this._optionsService.rawOptions.fontWeight};}${this._terminalSelector} span.xterm-bold { font-weight: ${this._optionsService.rawOptions.fontWeightBold};}${this._terminalSelector} span.xterm-italic { font-style: italic;}`;
    let r = `blink_underline_${this._terminalClass}`, n = `blink_bar_${this._terminalClass}`, o2 = `blink_block_${this._terminalClass}`;
    i += `@keyframes ${r} { 50% {  border-bottom-style: hidden; }}`, i += `@keyframes ${n} { 50% {  box-shadow: none; }}`, i += `@keyframes ${o2} { 0% {  background-color: ${e.cursor.css};  color: ${e.cursorAccent.css}; } 50% {  background-color: inherit;  color: ${e.cursor.css}; }}`, i += `${this._terminalSelector} .${Le}.${ki} .xterm-cursor.xterm-cursor-blink.xterm-cursor-underline { animation: ${r} 1s step-end infinite;}${this._terminalSelector} .${Le}.${ki} .xterm-cursor.xterm-cursor-blink.xterm-cursor-bar { animation: ${n} 1s step-end infinite;}${this._terminalSelector} .${Le}.${ki} .xterm-cursor.xterm-cursor-blink.xterm-cursor-block { animation: ${o2} 1s step-end infinite;}${this._terminalSelector} .${Le} .xterm-cursor.xterm-cursor-block { background-color: ${e.cursor.css}; color: ${e.cursorAccent.css};}${this._terminalSelector} .${Le} .xterm-cursor.xterm-cursor-block:not(.xterm-cursor-blink) { background-color: ${e.cursor.css} !important; color: ${e.cursorAccent.css} !important;}${this._terminalSelector} .${Le} .xterm-cursor.xterm-cursor-outline { outline: 1px solid ${e.cursor.css}; outline-offset: -1px;}${this._terminalSelector} .${Le} .xterm-cursor.xterm-cursor-bar { box-shadow: ${this._optionsService.rawOptions.cursorWidth}px 0 0 ${e.cursor.css} inset;}${this._terminalSelector} .${Le} .xterm-cursor.xterm-cursor-underline { border-bottom: 1px ${e.cursor.css}; border-bottom-style: solid; height: calc(100% - 1px);}`, i += `${this._terminalSelector} .${Xr} { position: absolute; top: 0; left: 0; z-index: 1; pointer-events: none;}${this._terminalSelector}.focus .${Xr} div { position: absolute; background-color: ${e.selectionBackgroundOpaque.css};}${this._terminalSelector} .${Xr} div { position: absolute; background-color: ${e.selectionInactiveBackgroundOpaque.css};}`;
    for (let [l, a] of e.ansi.entries()) i += `${this._terminalSelector} .${jr}${l} { color: ${a.css}; }${this._terminalSelector} .${jr}${l}.xterm-dim { color: ${U.multiplyOpacity(a, 0.5).css}; }${this._terminalSelector} .${jo}${l} { background-color: ${a.css}; }`;
    i += `${this._terminalSelector} .${jr}${257} { color: ${U.opaque(e.background).css}; }${this._terminalSelector} .${jr}${257}.xterm-dim { color: ${U.multiplyOpacity(U.opaque(e.background), 0.5).css}; }${this._terminalSelector} .${jo}${257} { background-color: ${e.foreground.css}; }`, this._themeStyleElement.textContent = i;
  }
  _setDefaultSpacing() {
    let e = this.dimensions.css.cell.width - this._widthCache.get("W", false, false);
    this._rowContainer.style.letterSpacing = `${e}px`, this._rowFactory.defaultSpacing = e;
  }
  handleDevicePixelRatioChange() {
    this._updateDimensions(), this._widthCache.clear(), this._setDefaultSpacing();
  }
  _refreshRowElements(e, i) {
    for (let r = this._rowElements.length; r <= i; r++) {
      let n = this._document.createElement("div");
      this._rowContainer.appendChild(n), this._rowElements.push(n);
    }
    for (; this._rowElements.length > i; ) this._rowContainer.removeChild(this._rowElements.pop());
  }
  handleResize(e, i) {
    this._refreshRowElements(e, i), this._updateDimensions(), this.handleSelectionChanged(this._selectionRenderModel.selectionStart, this._selectionRenderModel.selectionEnd, this._selectionRenderModel.columnSelectMode);
  }
  handleCharSizeChanged() {
    this._updateDimensions(), this._widthCache.clear(), this._setDefaultSpacing();
  }
  handleBlur() {
    this._rowContainer.classList.remove(ki), this.renderRows(0, this._bufferService.rows - 1);
  }
  handleFocus() {
    this._rowContainer.classList.add(ki), this.renderRows(this._bufferService.buffer.y, this._bufferService.buffer.y);
  }
  handleSelectionChanged(e, i, r) {
    if (this._selectionContainer.replaceChildren(), this._rowFactory.handleSelectionChanged(e, i, r), this.renderRows(0, this._bufferService.rows - 1), !e || !i || (this._selectionRenderModel.update(this._terminal, e, i, r), !this._selectionRenderModel.hasSelection)) return;
    let n = this._selectionRenderModel.viewportStartRow, o2 = this._selectionRenderModel.viewportEndRow, l = this._selectionRenderModel.viewportCappedStartRow, a = this._selectionRenderModel.viewportCappedEndRow, u = this._document.createDocumentFragment();
    if (r) {
      let h3 = e[0] > i[0];
      u.appendChild(this._createSelectionElement(l, h3 ? i[0] : e[0], h3 ? e[0] : i[0], a - l + 1));
    } else {
      let h3 = n === l ? e[0] : 0, c = l === o2 ? i[0] : this._bufferService.cols;
      u.appendChild(this._createSelectionElement(l, h3, c));
      let d = a - l - 1;
      if (u.appendChild(this._createSelectionElement(l + 1, 0, this._bufferService.cols, d)), l !== a) {
        let _2 = o2 === a ? i[0] : this._bufferService.cols;
        u.appendChild(this._createSelectionElement(a, 0, _2));
      }
    }
    this._selectionContainer.appendChild(u);
  }
  _createSelectionElement(e, i, r, n = 1) {
    let o2 = this._document.createElement("div"), l = i * this.dimensions.css.cell.width, a = this.dimensions.css.cell.width * (r - i);
    return l + a > this.dimensions.css.canvas.width && (a = this.dimensions.css.canvas.width - l), o2.style.height = `${n * this.dimensions.css.cell.height}px`, o2.style.top = `${e * this.dimensions.css.cell.height}px`, o2.style.left = `${l}px`, o2.style.width = `${a}px`, o2;
  }
  handleCursorMove() {
  }
  _handleOptionsChanged() {
    this._updateDimensions(), this._injectCss(this._themeService.colors), this._widthCache.setFont(this._optionsService.rawOptions.fontFamily, this._optionsService.rawOptions.fontSize, this._optionsService.rawOptions.fontWeight, this._optionsService.rawOptions.fontWeightBold), this._setDefaultSpacing();
  }
  clear() {
    for (let e of this._rowElements) e.replaceChildren();
  }
  renderRows(e, i) {
    let r = this._bufferService.buffer, n = r.ybase + r.y, o2 = Math.min(r.x, this._bufferService.cols - 1), l = this._coreService.decPrivateModes.cursorBlink ?? this._optionsService.rawOptions.cursorBlink, a = this._coreService.decPrivateModes.cursorStyle ?? this._optionsService.rawOptions.cursorStyle, u = this._optionsService.rawOptions.cursorInactiveStyle;
    for (let h3 = e; h3 <= i; h3++) {
      let c = h3 + r.ydisp, d = this._rowElements[h3], _2 = r.lines.get(c);
      if (!d || !_2) break;
      d.replaceChildren(...this._rowFactory.createRow(_2, c, c === n, a, u, o2, l, this.dimensions.css.cell.width, this._widthCache, -1, -1));
    }
  }
  get _terminalSelector() {
    return `.${_s}${this._terminalClass}`;
  }
  _handleLinkHover(e) {
    this._setCellUnderline(e.x1, e.x2, e.y1, e.y2, e.cols, true);
  }
  _handleLinkLeave(e) {
    this._setCellUnderline(e.x1, e.x2, e.y1, e.y2, e.cols, false);
  }
  _setCellUnderline(e, i, r, n, o2, l) {
    r < 0 && (e = 0), n < 0 && (i = 0);
    let a = this._bufferService.rows - 1;
    r = Math.max(Math.min(r, a), 0), n = Math.max(Math.min(n, a), 0), o2 = Math.min(o2, this._bufferService.cols);
    let u = this._bufferService.buffer, h3 = u.ybase + u.y, c = Math.min(u.x, o2 - 1), d = this._optionsService.rawOptions.cursorBlink, _2 = this._optionsService.rawOptions.cursorStyle, p = this._optionsService.rawOptions.cursorInactiveStyle;
    for (let m = r; m <= n; ++m) {
      let f = m + u.ydisp, A = this._rowElements[m], R = u.lines.get(f);
      if (!A || !R) break;
      A.replaceChildren(...this._rowFactory.createRow(R, f, f === h3, _2, p, c, d, this.dimensions.css.cell.width, this._widthCache, l ? m === r ? e : 0 : -1, l ? (m === n ? i : o2) - 1 : -1));
    }
  }
};
Yt = M([S(7, xt), S(8, nt), S(9, H), S(10, F), S(11, ge), S(12, ae), S(13, Re)], Yt);
var jt = class extends D {
  constructor(e, i, r) {
    super();
    this._optionsService = r;
    this.width = 0;
    this.height = 0;
    this._onCharSizeChange = this._register(new v());
    this.onCharSizeChange = this._onCharSizeChange.event;
    try {
      this._measureStrategy = this._register(new vs(this._optionsService));
    } catch {
      this._measureStrategy = this._register(new bs(e, i, this._optionsService));
    }
    this._register(this._optionsService.onMultipleOptionChange(["fontFamily", "fontSize"], () => this.measure()));
  }
  get hasValidSize() {
    return this.width > 0 && this.height > 0;
  }
  measure() {
    let e = this._measureStrategy.measure();
    (e.width !== this.width || e.height !== this.height) && (this.width = e.width, this.height = e.height, this._onCharSizeChange.fire());
  }
};
jt = M([S(2, H)], jt);
var Zr = class extends D {
  constructor() {
    super(...arguments);
    this._result = { width: 0, height: 0 };
  }
  _validateAndSet(e, i) {
    e !== void 0 && e > 0 && i !== void 0 && i > 0 && (this._result.width = e, this._result.height = i);
  }
};
var bs = class extends Zr {
  constructor(e, i, r) {
    super();
    this._document = e;
    this._parentElement = i;
    this._optionsService = r;
    this._measureElement = this._document.createElement("span"), this._measureElement.classList.add("xterm-char-measure-element"), this._measureElement.textContent = "W".repeat(32), this._measureElement.setAttribute("aria-hidden", "true"), this._measureElement.style.whiteSpace = "pre", this._measureElement.style.fontKerning = "none", this._parentElement.appendChild(this._measureElement);
  }
  measure() {
    return this._measureElement.style.fontFamily = this._optionsService.rawOptions.fontFamily, this._measureElement.style.fontSize = `${this._optionsService.rawOptions.fontSize}px`, this._validateAndSet(Number(this._measureElement.offsetWidth) / 32, Number(this._measureElement.offsetHeight)), this._result;
  }
};
var vs = class extends Zr {
  constructor(e) {
    super();
    this._optionsService = e;
    this._canvas = new OffscreenCanvas(100, 100), this._ctx = this._canvas.getContext("2d");
    let i = this._ctx.measureText("W");
    if (!("width" in i && "fontBoundingBoxAscent" in i && "fontBoundingBoxDescent" in i)) throw new Error("Required font metrics not supported");
  }
  measure() {
    this._ctx.font = `${this._optionsService.rawOptions.fontSize}px ${this._optionsService.rawOptions.fontFamily}`;
    let e = this._ctx.measureText("W");
    return this._validateAndSet(e.width, e.fontBoundingBoxAscent + e.fontBoundingBoxDescent), this._result;
  }
};
var Jr = class extends D {
  constructor(e, i, r) {
    super();
    this._textarea = e;
    this._window = i;
    this.mainDocument = r;
    this._isFocused = false;
    this._cachedIsFocused = void 0;
    this._screenDprMonitor = this._register(new gs(this._window));
    this._onDprChange = this._register(new v());
    this.onDprChange = this._onDprChange.event;
    this._onWindowChange = this._register(new v());
    this.onWindowChange = this._onWindowChange.event;
    this._register(this.onWindowChange((n) => this._screenDprMonitor.setWindow(n))), this._register($.forward(this._screenDprMonitor.onDprChange, this._onDprChange)), this._register(L(this._textarea, "focus", () => this._isFocused = true)), this._register(L(this._textarea, "blur", () => this._isFocused = false));
  }
  get window() {
    return this._window;
  }
  set window(e) {
    this._window !== e && (this._window = e, this._onWindowChange.fire(this._window));
  }
  get dpr() {
    return this.window.devicePixelRatio;
  }
  get isFocused() {
    return this._cachedIsFocused === void 0 && (this._cachedIsFocused = this._isFocused && this._textarea.ownerDocument.hasFocus(), queueMicrotask(() => this._cachedIsFocused = void 0)), this._cachedIsFocused;
  }
};
var gs = class extends D {
  constructor(e) {
    super();
    this._parentWindow = e;
    this._windowResizeListener = this._register(new ye());
    this._onDprChange = this._register(new v());
    this.onDprChange = this._onDprChange.event;
    this._outerListener = () => this._setDprAndFireIfDiffers(), this._currentDevicePixelRatio = this._parentWindow.devicePixelRatio, this._updateDpr(), this._setWindowResizeListener(), this._register(C(() => this.clearListener()));
  }
  setWindow(e) {
    this._parentWindow = e, this._setWindowResizeListener(), this._setDprAndFireIfDiffers();
  }
  _setWindowResizeListener() {
    this._windowResizeListener.value = L(this._parentWindow, "resize", () => this._setDprAndFireIfDiffers());
  }
  _setDprAndFireIfDiffers() {
    this._parentWindow.devicePixelRatio !== this._currentDevicePixelRatio && this._onDprChange.fire(this._parentWindow.devicePixelRatio), this._updateDpr();
  }
  _updateDpr() {
    this._outerListener && (this._resolutionMediaMatchList?.removeListener(this._outerListener), this._currentDevicePixelRatio = this._parentWindow.devicePixelRatio, this._resolutionMediaMatchList = this._parentWindow.matchMedia(`screen and (resolution: ${this._parentWindow.devicePixelRatio}dppx)`), this._resolutionMediaMatchList.addListener(this._outerListener));
  }
  clearListener() {
    !this._resolutionMediaMatchList || !this._outerListener || (this._resolutionMediaMatchList.removeListener(this._outerListener), this._resolutionMediaMatchList = void 0, this._outerListener = void 0);
  }
};
var Qr = class extends D {
  constructor() {
    super();
    this.linkProviders = [];
    this._register(C(() => this.linkProviders.length = 0));
  }
  registerLinkProvider(e) {
    return this.linkProviders.push(e), { dispose: () => {
      let i = this.linkProviders.indexOf(e);
      i !== -1 && this.linkProviders.splice(i, 1);
    } };
  }
};
function Ci(s15, t, e) {
  let i = e.getBoundingClientRect(), r = s15.getComputedStyle(e), n = parseInt(r.getPropertyValue("padding-left")), o2 = parseInt(r.getPropertyValue("padding-top"));
  return [t.clientX - i.left - n, t.clientY - i.top - o2];
}
function Xo(s15, t, e, i, r, n, o2, l, a) {
  if (!n) return;
  let u = Ci(s15, t, e);
  if (u) return u[0] = Math.ceil((u[0] + (a ? o2 / 2 : 0)) / o2), u[1] = Math.ceil(u[1] / l), u[0] = Math.min(Math.max(u[0], 1), i + (a ? 1 : 0)), u[1] = Math.min(Math.max(u[1], 1), r), u;
}
var Xt = class {
  constructor(t, e) {
    this._renderService = t;
    this._charSizeService = e;
  }
  getCoords(t, e, i, r, n) {
    return Xo(window, t, e, i, r, this._charSizeService.hasValidSize, this._renderService.dimensions.css.cell.width, this._renderService.dimensions.css.cell.height, n);
  }
  getMouseReportCoords(t, e) {
    let i = Ci(window, t, e);
    if (this._charSizeService.hasValidSize) return i[0] = Math.min(Math.max(i[0], 0), this._renderService.dimensions.css.canvas.width - 1), i[1] = Math.min(Math.max(i[1], 0), this._renderService.dimensions.css.canvas.height - 1), { col: Math.floor(i[0] / this._renderService.dimensions.css.cell.width), row: Math.floor(i[1] / this._renderService.dimensions.css.cell.height), x: Math.floor(i[0]), y: Math.floor(i[1]) };
  }
};
Xt = M([S(0, ce), S(1, nt)], Xt);
var en = class {
  constructor(t, e) {
    this._renderCallback = t;
    this._coreBrowserService = e;
    this._refreshCallbacks = [];
  }
  dispose() {
    this._animationFrame && (this._coreBrowserService.window.cancelAnimationFrame(this._animationFrame), this._animationFrame = void 0);
  }
  addRefreshCallback(t) {
    return this._refreshCallbacks.push(t), this._animationFrame || (this._animationFrame = this._coreBrowserService.window.requestAnimationFrame(() => this._innerRefresh())), this._animationFrame;
  }
  refresh(t, e, i) {
    this._rowCount = i, t = t !== void 0 ? t : 0, e = e !== void 0 ? e : this._rowCount - 1, this._rowStart = this._rowStart !== void 0 ? Math.min(this._rowStart, t) : t, this._rowEnd = this._rowEnd !== void 0 ? Math.max(this._rowEnd, e) : e, !this._animationFrame && (this._animationFrame = this._coreBrowserService.window.requestAnimationFrame(() => this._innerRefresh()));
  }
  _innerRefresh() {
    if (this._animationFrame = void 0, this._rowStart === void 0 || this._rowEnd === void 0 || this._rowCount === void 0) {
      this._runRefreshCallbacks();
      return;
    }
    let t = Math.max(this._rowStart, 0), e = Math.min(this._rowEnd, this._rowCount - 1);
    this._rowStart = void 0, this._rowEnd = void 0, this._renderCallback(t, e), this._runRefreshCallbacks();
  }
  _runRefreshCallbacks() {
    for (let t of this._refreshCallbacks) t(0);
    this._refreshCallbacks = [];
  }
};
var tn = {};
Ll(tn, { getSafariVersion: () => Ha, isChromeOS: () => Ts, isFirefox: () => Ss, isIpad: () => Wa, isIphone: () => Ua, isLegacyEdge: () => Fa, isLinux: () => Bi, isMac: () => Zt, isNode: () => Mi, isSafari: () => Zo, isWindows: () => Es });
var Mi = typeof process < "u" && "title" in process;
var Pi = Mi ? "node" : navigator.userAgent;
var Oi = Mi ? "node" : navigator.platform;
var Ss = Pi.includes("Firefox");
var Fa = Pi.includes("Edge");
var Zo = /^((?!chrome|android).)*safari/i.test(Pi);
function Ha() {
  if (!Zo) return 0;
  let s15 = Pi.match(/Version\/(\d+)/);
  return s15 === null || s15.length < 2 ? 0 : parseInt(s15[1]);
}
var Zt = ["Macintosh", "MacIntel", "MacPPC", "Mac68K"].includes(Oi);
var Wa = Oi === "iPad";
var Ua = Oi === "iPhone";
var Es = ["Windows", "Win16", "Win32", "WinCE"].includes(Oi);
var Bi = Oi.indexOf("Linux") >= 0;
var Ts = /\bCrOS\b/.test(Pi);
var rn = class {
  constructor() {
    this._tasks = [];
    this._i = 0;
  }
  enqueue(t) {
    this._tasks.push(t), this._start();
  }
  flush() {
    for (; this._i < this._tasks.length; ) this._tasks[this._i]() || this._i++;
    this.clear();
  }
  clear() {
    this._idleCallback && (this._cancelCallback(this._idleCallback), this._idleCallback = void 0), this._i = 0, this._tasks.length = 0;
  }
  _start() {
    this._idleCallback || (this._idleCallback = this._requestCallback(this._process.bind(this)));
  }
  _process(t) {
    this._idleCallback = void 0;
    let e = 0, i = 0, r = t.timeRemaining(), n = 0;
    for (; this._i < this._tasks.length; ) {
      if (e = performance.now(), this._tasks[this._i]() || this._i++, e = Math.max(1, performance.now() - e), i = Math.max(e, i), n = t.timeRemaining(), i * 1.5 > n) {
        r - e < -20 && console.warn(`task queue exceeded allotted deadline by ${Math.abs(Math.round(r - e))}ms`), this._start();
        return;
      }
      r = n;
    }
    this.clear();
  }
};
var Is = class extends rn {
  _requestCallback(t) {
    return setTimeout(() => t(this._createDeadline(16)));
  }
  _cancelCallback(t) {
    clearTimeout(t);
  }
  _createDeadline(t) {
    let e = performance.now() + t;
    return { timeRemaining: () => Math.max(0, e - performance.now()) };
  }
};
var ys = class extends rn {
  _requestCallback(t) {
    return requestIdleCallback(t);
  }
  _cancelCallback(t) {
    cancelIdleCallback(t);
  }
};
var Jt = !Mi && "requestIdleCallback" in window ? ys : Is;
var nn = class {
  constructor() {
    this._queue = new Jt();
  }
  set(t) {
    this._queue.clear(), this._queue.enqueue(t);
  }
  flush() {
    this._queue.flush();
  }
};
var Qt = class extends D {
  constructor(e, i, r, n, o2, l, a, u, h3) {
    super();
    this._rowCount = e;
    this._optionsService = r;
    this._charSizeService = n;
    this._coreService = o2;
    this._coreBrowserService = u;
    this._renderer = this._register(new ye());
    this._pausedResizeTask = new nn();
    this._observerDisposable = this._register(new ye());
    this._isPaused = false;
    this._needsFullRefresh = false;
    this._isNextRenderRedrawOnly = true;
    this._needsSelectionRefresh = false;
    this._canvasWidth = 0;
    this._canvasHeight = 0;
    this._selectionState = { start: void 0, end: void 0, columnSelectMode: false };
    this._onDimensionsChange = this._register(new v());
    this.onDimensionsChange = this._onDimensionsChange.event;
    this._onRenderedViewportChange = this._register(new v());
    this.onRenderedViewportChange = this._onRenderedViewportChange.event;
    this._onRender = this._register(new v());
    this.onRender = this._onRender.event;
    this._onRefreshRequest = this._register(new v());
    this.onRefreshRequest = this._onRefreshRequest.event;
    this._renderDebouncer = new en((c, d) => this._renderRows(c, d), this._coreBrowserService), this._register(this._renderDebouncer), this._syncOutputHandler = new xs(this._coreBrowserService, this._coreService, () => this._fullRefresh()), this._register(C(() => this._syncOutputHandler.dispose())), this._register(this._coreBrowserService.onDprChange(() => this.handleDevicePixelRatioChange())), this._register(a.onResize(() => this._fullRefresh())), this._register(a.buffers.onBufferActivate(() => this._renderer.value?.clear())), this._register(this._optionsService.onOptionChange(() => this._handleOptionsChanged())), this._register(this._charSizeService.onCharSizeChange(() => this.handleCharSizeChanged())), this._register(l.onDecorationRegistered(() => this._fullRefresh())), this._register(l.onDecorationRemoved(() => this._fullRefresh())), this._register(this._optionsService.onMultipleOptionChange(["customGlyphs", "drawBoldTextInBrightColors", "letterSpacing", "lineHeight", "fontFamily", "fontSize", "fontWeight", "fontWeightBold", "minimumContrastRatio", "rescaleOverlappingGlyphs"], () => {
      this.clear(), this.handleResize(a.cols, a.rows), this._fullRefresh();
    })), this._register(this._optionsService.onMultipleOptionChange(["cursorBlink", "cursorStyle"], () => this.refreshRows(a.buffer.y, a.buffer.y, true))), this._register(h3.onChangeColors(() => this._fullRefresh())), this._registerIntersectionObserver(this._coreBrowserService.window, i), this._register(this._coreBrowserService.onWindowChange((c) => this._registerIntersectionObserver(c, i)));
  }
  get dimensions() {
    return this._renderer.value.dimensions;
  }
  _registerIntersectionObserver(e, i) {
    if ("IntersectionObserver" in e) {
      let r = new e.IntersectionObserver((n) => this._handleIntersectionChange(n[n.length - 1]), { threshold: 0 });
      r.observe(i), this._observerDisposable.value = C(() => r.disconnect());
    }
  }
  _handleIntersectionChange(e) {
    this._isPaused = e.isIntersecting === void 0 ? e.intersectionRatio === 0 : !e.isIntersecting, !this._isPaused && !this._charSizeService.hasValidSize && this._charSizeService.measure(), !this._isPaused && this._needsFullRefresh && (this._pausedResizeTask.flush(), this.refreshRows(0, this._rowCount - 1), this._needsFullRefresh = false);
  }
  refreshRows(e, i, r = false) {
    if (this._isPaused) {
      this._needsFullRefresh = true;
      return;
    }
    if (this._coreService.decPrivateModes.synchronizedOutput) {
      this._syncOutputHandler.bufferRows(e, i);
      return;
    }
    let n = this._syncOutputHandler.flush();
    n && (e = Math.min(e, n.start), i = Math.max(i, n.end)), r || (this._isNextRenderRedrawOnly = false), this._renderDebouncer.refresh(e, i, this._rowCount);
  }
  _renderRows(e, i) {
    if (this._renderer.value) {
      if (this._coreService.decPrivateModes.synchronizedOutput) {
        this._syncOutputHandler.bufferRows(e, i);
        return;
      }
      e = Math.min(e, this._rowCount - 1), i = Math.min(i, this._rowCount - 1), this._renderer.value.renderRows(e, i), this._needsSelectionRefresh && (this._renderer.value.handleSelectionChanged(this._selectionState.start, this._selectionState.end, this._selectionState.columnSelectMode), this._needsSelectionRefresh = false), this._isNextRenderRedrawOnly || this._onRenderedViewportChange.fire({ start: e, end: i }), this._onRender.fire({ start: e, end: i }), this._isNextRenderRedrawOnly = true;
    }
  }
  resize(e, i) {
    this._rowCount = i, this._fireOnCanvasResize();
  }
  _handleOptionsChanged() {
    this._renderer.value && (this.refreshRows(0, this._rowCount - 1), this._fireOnCanvasResize());
  }
  _fireOnCanvasResize() {
    this._renderer.value && (this._renderer.value.dimensions.css.canvas.width === this._canvasWidth && this._renderer.value.dimensions.css.canvas.height === this._canvasHeight || this._onDimensionsChange.fire(this._renderer.value.dimensions));
  }
  hasRenderer() {
    return !!this._renderer.value;
  }
  setRenderer(e) {
    this._renderer.value = e, this._renderer.value && (this._renderer.value.onRequestRedraw((i) => this.refreshRows(i.start, i.end, true)), this._needsSelectionRefresh = true, this._fullRefresh());
  }
  addRefreshCallback(e) {
    return this._renderDebouncer.addRefreshCallback(e);
  }
  _fullRefresh() {
    this._isPaused ? this._needsFullRefresh = true : this.refreshRows(0, this._rowCount - 1);
  }
  clearTextureAtlas() {
    this._renderer.value && (this._renderer.value.clearTextureAtlas?.(), this._fullRefresh());
  }
  handleDevicePixelRatioChange() {
    this._charSizeService.measure(), this._renderer.value && (this._renderer.value.handleDevicePixelRatioChange(), this.refreshRows(0, this._rowCount - 1));
  }
  handleResize(e, i) {
    this._renderer.value && (this._isPaused ? this._pausedResizeTask.set(() => this._renderer.value?.handleResize(e, i)) : this._renderer.value.handleResize(e, i), this._fullRefresh());
  }
  handleCharSizeChanged() {
    this._renderer.value?.handleCharSizeChanged();
  }
  handleBlur() {
    this._renderer.value?.handleBlur();
  }
  handleFocus() {
    this._renderer.value?.handleFocus();
  }
  handleSelectionChanged(e, i, r) {
    this._selectionState.start = e, this._selectionState.end = i, this._selectionState.columnSelectMode = r, this._renderer.value?.handleSelectionChanged(e, i, r);
  }
  handleCursorMove() {
    this._renderer.value?.handleCursorMove();
  }
  clear() {
    this._renderer.value?.clear();
  }
};
Qt = M([S(2, H), S(3, nt), S(4, ge), S(5, Be), S(6, F), S(7, ae), S(8, Re)], Qt);
var xs = class {
  constructor(t, e, i) {
    this._coreBrowserService = t;
    this._coreService = e;
    this._onTimeout = i;
    this._start = 0;
    this._end = 0;
    this._isBuffering = false;
  }
  bufferRows(t, e) {
    this._isBuffering ? (this._start = Math.min(this._start, t), this._end = Math.max(this._end, e)) : (this._start = t, this._end = e, this._isBuffering = true), this._timeout === void 0 && (this._timeout = this._coreBrowserService.window.setTimeout(() => {
      this._timeout = void 0, this._coreService.decPrivateModes.synchronizedOutput = false, this._onTimeout();
    }, 1e3));
  }
  flush() {
    if (this._timeout !== void 0 && (this._coreBrowserService.window.clearTimeout(this._timeout), this._timeout = void 0), !this._isBuffering) return;
    let t = { start: this._start, end: this._end };
    return this._isBuffering = false, t;
  }
  dispose() {
    this._timeout !== void 0 && (this._coreBrowserService.window.clearTimeout(this._timeout), this._timeout = void 0);
  }
};
function Jo(s15, t, e, i) {
  let r = e.buffer.x, n = e.buffer.y;
  if (!e.buffer.hasScrollback) return Ga(r, n, s15, t, e, i) + sn(n, t, e, i) + $a(r, n, s15, t, e, i);
  let o2;
  if (n === t) return o2 = r > s15 ? "D" : "C", Fi(Math.abs(r - s15), Ni(o2, i));
  o2 = n > t ? "D" : "C";
  let l = Math.abs(n - t), a = za(n > t ? s15 : r, e) + (l - 1) * e.cols + 1 + Ka(n > t ? r : s15, e);
  return Fi(a, Ni(o2, i));
}
function Ka(s15, t) {
  return s15 - 1;
}
function za(s15, t) {
  return t.cols - s15;
}
function Ga(s15, t, e, i, r, n) {
  return sn(t, i, r, n).length === 0 ? "" : Fi(el(s15, t, s15, t - gt(t, r), false, r).length, Ni("D", n));
}
function sn(s15, t, e, i) {
  let r = s15 - gt(s15, e), n = t - gt(t, e), o2 = Math.abs(r - n) - Va(s15, t, e);
  return Fi(o2, Ni(Qo(s15, t), i));
}
function $a(s15, t, e, i, r, n) {
  let o2;
  sn(t, i, r, n).length > 0 ? o2 = i - gt(i, r) : o2 = t;
  let l = i, a = qa(s15, t, e, i, r, n);
  return Fi(el(s15, o2, e, l, a === "C", r).length, Ni(a, n));
}
function Va(s15, t, e) {
  let i = 0, r = s15 - gt(s15, e), n = t - gt(t, e);
  for (let o2 = 0; o2 < Math.abs(r - n); o2++) {
    let l = Qo(s15, t) === "A" ? -1 : 1;
    e.buffer.lines.get(r + l * o2)?.isWrapped && i++;
  }
  return i;
}
function gt(s15, t) {
  let e = 0, i = t.buffer.lines.get(s15), r = i?.isWrapped;
  for (; r && s15 >= 0 && s15 < t.rows; ) e++, i = t.buffer.lines.get(--s15), r = i?.isWrapped;
  return e;
}
function qa(s15, t, e, i, r, n) {
  let o2;
  return sn(e, i, r, n).length > 0 ? o2 = i - gt(i, r) : o2 = t, s15 < e && o2 <= i || s15 >= e && o2 < i ? "C" : "D";
}
function Qo(s15, t) {
  return s15 > t ? "A" : "B";
}
function el(s15, t, e, i, r, n) {
  let o2 = s15, l = t, a = "";
  for (; (o2 !== e || l !== i) && l >= 0 && l < n.buffer.lines.length; ) o2 += r ? 1 : -1, r && o2 > n.cols - 1 ? (a += n.buffer.translateBufferLineToString(l, false, s15, o2), o2 = 0, s15 = 0, l++) : !r && o2 < 0 && (a += n.buffer.translateBufferLineToString(l, false, 0, s15 + 1), o2 = n.cols - 1, s15 = o2, l--);
  return a + n.buffer.translateBufferLineToString(l, false, s15, o2);
}
function Ni(s15, t) {
  let e = t ? "O" : "[";
  return b.ESC + e + s15;
}
function Fi(s15, t) {
  s15 = Math.floor(s15);
  let e = "";
  for (let i = 0; i < s15; i++) e += t;
  return e;
}
var on = class {
  constructor(t) {
    this._bufferService = t;
    this.isSelectAllActive = false;
    this.selectionStartLength = 0;
  }
  clearSelection() {
    this.selectionStart = void 0, this.selectionEnd = void 0, this.isSelectAllActive = false, this.selectionStartLength = 0;
  }
  get finalSelectionStart() {
    return this.isSelectAllActive ? [0, 0] : !this.selectionEnd || !this.selectionStart ? this.selectionStart : this.areSelectionValuesReversed() ? this.selectionEnd : this.selectionStart;
  }
  get finalSelectionEnd() {
    if (this.isSelectAllActive) return [this._bufferService.cols, this._bufferService.buffer.ybase + this._bufferService.rows - 1];
    if (this.selectionStart) {
      if (!this.selectionEnd || this.areSelectionValuesReversed()) {
        let t = this.selectionStart[0] + this.selectionStartLength;
        return t > this._bufferService.cols ? t % this._bufferService.cols === 0 ? [this._bufferService.cols, this.selectionStart[1] + Math.floor(t / this._bufferService.cols) - 1] : [t % this._bufferService.cols, this.selectionStart[1] + Math.floor(t / this._bufferService.cols)] : [t, this.selectionStart[1]];
      }
      if (this.selectionStartLength && this.selectionEnd[1] === this.selectionStart[1]) {
        let t = this.selectionStart[0] + this.selectionStartLength;
        return t > this._bufferService.cols ? [t % this._bufferService.cols, this.selectionStart[1] + Math.floor(t / this._bufferService.cols)] : [Math.max(t, this.selectionEnd[0]), this.selectionEnd[1]];
      }
      return this.selectionEnd;
    }
  }
  areSelectionValuesReversed() {
    let t = this.selectionStart, e = this.selectionEnd;
    return !t || !e ? false : t[1] > e[1] || t[1] === e[1] && t[0] > e[0];
  }
  handleTrim(t) {
    return this.selectionStart && (this.selectionStart[1] -= t), this.selectionEnd && (this.selectionEnd[1] -= t), this.selectionEnd && this.selectionEnd[1] < 0 ? (this.clearSelection(), true) : (this.selectionStart && this.selectionStart[1] < 0 && (this.selectionStart[1] = 0), false);
  }
};
function ws(s15, t) {
  if (s15.start.y > s15.end.y) throw new Error(`Buffer range end (${s15.end.x}, ${s15.end.y}) cannot be before start (${s15.start.x}, ${s15.start.y})`);
  return t * (s15.end.y - s15.start.y) + (s15.end.x - s15.start.x + 1);
}
var Ds = 50;
var Ya = 15;
var ja = 50;
var Xa = 500;
var Za = "\xA0";
var Ja = new RegExp(Za, "g");
var ei = class extends D {
  constructor(e, i, r, n, o2, l, a, u, h3) {
    super();
    this._element = e;
    this._screenElement = i;
    this._linkifier = r;
    this._bufferService = n;
    this._coreService = o2;
    this._mouseService = l;
    this._optionsService = a;
    this._renderService = u;
    this._coreBrowserService = h3;
    this._dragScrollAmount = 0;
    this._enabled = true;
    this._workCell = new q();
    this._mouseDownTimeStamp = 0;
    this._oldHasSelection = false;
    this._oldSelectionStart = void 0;
    this._oldSelectionEnd = void 0;
    this._onLinuxMouseSelection = this._register(new v());
    this.onLinuxMouseSelection = this._onLinuxMouseSelection.event;
    this._onRedrawRequest = this._register(new v());
    this.onRequestRedraw = this._onRedrawRequest.event;
    this._onSelectionChange = this._register(new v());
    this.onSelectionChange = this._onSelectionChange.event;
    this._onRequestScrollLines = this._register(new v());
    this.onRequestScrollLines = this._onRequestScrollLines.event;
    this._mouseMoveListener = (c) => this._handleMouseMove(c), this._mouseUpListener = (c) => this._handleMouseUp(c), this._coreService.onUserInput(() => {
      this.hasSelection && this.clearSelection();
    }), this._trimListener = this._bufferService.buffer.lines.onTrim((c) => this._handleTrim(c)), this._register(this._bufferService.buffers.onBufferActivate((c) => this._handleBufferActivate(c))), this.enable(), this._model = new on(this._bufferService), this._activeSelectionMode = 0, this._register(C(() => {
      this._removeMouseDownListeners();
    })), this._register(this._bufferService.onResize((c) => {
      c.rowsChanged && this.clearSelection();
    }));
  }
  reset() {
    this.clearSelection();
  }
  disable() {
    this.clearSelection(), this._enabled = false;
  }
  enable() {
    this._enabled = true;
  }
  get selectionStart() {
    return this._model.finalSelectionStart;
  }
  get selectionEnd() {
    return this._model.finalSelectionEnd;
  }
  get hasSelection() {
    let e = this._model.finalSelectionStart, i = this._model.finalSelectionEnd;
    return !e || !i ? false : e[0] !== i[0] || e[1] !== i[1];
  }
  get selectionText() {
    let e = this._model.finalSelectionStart, i = this._model.finalSelectionEnd;
    if (!e || !i) return "";
    let r = this._bufferService.buffer, n = [];
    if (this._activeSelectionMode === 3) {
      if (e[0] === i[0]) return "";
      let l = e[0] < i[0] ? e[0] : i[0], a = e[0] < i[0] ? i[0] : e[0];
      for (let u = e[1]; u <= i[1]; u++) {
        let h3 = r.translateBufferLineToString(u, true, l, a);
        n.push(h3);
      }
    } else {
      let l = e[1] === i[1] ? i[0] : void 0;
      n.push(r.translateBufferLineToString(e[1], true, e[0], l));
      for (let a = e[1] + 1; a <= i[1] - 1; a++) {
        let u = r.lines.get(a), h3 = r.translateBufferLineToString(a, true);
        u?.isWrapped ? n[n.length - 1] += h3 : n.push(h3);
      }
      if (e[1] !== i[1]) {
        let a = r.lines.get(i[1]), u = r.translateBufferLineToString(i[1], true, 0, i[0]);
        a && a.isWrapped ? n[n.length - 1] += u : n.push(u);
      }
    }
    return n.map((l) => l.replace(Ja, " ")).join(Es ? `\r
` : `
`);
  }
  clearSelection() {
    this._model.clearSelection(), this._removeMouseDownListeners(), this.refresh(), this._onSelectionChange.fire();
  }
  refresh(e) {
    this._refreshAnimationFrame || (this._refreshAnimationFrame = this._coreBrowserService.window.requestAnimationFrame(() => this._refresh())), Bi && e && this.selectionText.length && this._onLinuxMouseSelection.fire(this.selectionText);
  }
  _refresh() {
    this._refreshAnimationFrame = void 0, this._onRedrawRequest.fire({ start: this._model.finalSelectionStart, end: this._model.finalSelectionEnd, columnSelectMode: this._activeSelectionMode === 3 });
  }
  _isClickInSelection(e) {
    let i = this._getMouseBufferCoords(e), r = this._model.finalSelectionStart, n = this._model.finalSelectionEnd;
    return !r || !n || !i ? false : this._areCoordsInSelection(i, r, n);
  }
  isCellInSelection(e, i) {
    let r = this._model.finalSelectionStart, n = this._model.finalSelectionEnd;
    return !r || !n ? false : this._areCoordsInSelection([e, i], r, n);
  }
  _areCoordsInSelection(e, i, r) {
    return e[1] > i[1] && e[1] < r[1] || i[1] === r[1] && e[1] === i[1] && e[0] >= i[0] && e[0] < r[0] || i[1] < r[1] && e[1] === r[1] && e[0] < r[0] || i[1] < r[1] && e[1] === i[1] && e[0] >= i[0];
  }
  _selectWordAtCursor(e, i) {
    let r = this._linkifier.currentLink?.link?.range;
    if (r) return this._model.selectionStart = [r.start.x - 1, r.start.y - 1], this._model.selectionStartLength = ws(r, this._bufferService.cols), this._model.selectionEnd = void 0, true;
    let n = this._getMouseBufferCoords(e);
    return n ? (this._selectWordAt(n, i), this._model.selectionEnd = void 0, true) : false;
  }
  selectAll() {
    this._model.isSelectAllActive = true, this.refresh(), this._onSelectionChange.fire();
  }
  selectLines(e, i) {
    this._model.clearSelection(), e = Math.max(e, 0), i = Math.min(i, this._bufferService.buffer.lines.length - 1), this._model.selectionStart = [0, e], this._model.selectionEnd = [this._bufferService.cols, i], this.refresh(), this._onSelectionChange.fire();
  }
  _handleTrim(e) {
    this._model.handleTrim(e) && this.refresh();
  }
  _getMouseBufferCoords(e) {
    let i = this._mouseService.getCoords(e, this._screenElement, this._bufferService.cols, this._bufferService.rows, true);
    if (i) return i[0]--, i[1]--, i[1] += this._bufferService.buffer.ydisp, i;
  }
  _getMouseEventScrollAmount(e) {
    let i = Ci(this._coreBrowserService.window, e, this._screenElement)[1], r = this._renderService.dimensions.css.canvas.height;
    return i >= 0 && i <= r ? 0 : (i > r && (i -= r), i = Math.min(Math.max(i, -Ds), Ds), i /= Ds, i / Math.abs(i) + Math.round(i * (Ya - 1)));
  }
  shouldForceSelection(e) {
    return Zt ? e.altKey && this._optionsService.rawOptions.macOptionClickForcesSelection : e.shiftKey;
  }
  handleMouseDown(e) {
    if (this._mouseDownTimeStamp = e.timeStamp, !(e.button === 2 && this.hasSelection) && e.button === 0) {
      if (!this._enabled) {
        if (!this.shouldForceSelection(e)) return;
        e.stopPropagation();
      }
      e.preventDefault(), this._dragScrollAmount = 0, this._enabled && e.shiftKey ? this._handleIncrementalClick(e) : e.detail === 1 ? this._handleSingleClick(e) : e.detail === 2 ? this._handleDoubleClick(e) : e.detail === 3 && this._handleTripleClick(e), this._addMouseDownListeners(), this.refresh(true);
    }
  }
  _addMouseDownListeners() {
    this._screenElement.ownerDocument && (this._screenElement.ownerDocument.addEventListener("mousemove", this._mouseMoveListener), this._screenElement.ownerDocument.addEventListener("mouseup", this._mouseUpListener)), this._dragScrollIntervalTimer = this._coreBrowserService.window.setInterval(() => this._dragScroll(), ja);
  }
  _removeMouseDownListeners() {
    this._screenElement.ownerDocument && (this._screenElement.ownerDocument.removeEventListener("mousemove", this._mouseMoveListener), this._screenElement.ownerDocument.removeEventListener("mouseup", this._mouseUpListener)), this._coreBrowserService.window.clearInterval(this._dragScrollIntervalTimer), this._dragScrollIntervalTimer = void 0;
  }
  _handleIncrementalClick(e) {
    this._model.selectionStart && (this._model.selectionEnd = this._getMouseBufferCoords(e));
  }
  _handleSingleClick(e) {
    if (this._model.selectionStartLength = 0, this._model.isSelectAllActive = false, this._activeSelectionMode = this.shouldColumnSelect(e) ? 3 : 0, this._model.selectionStart = this._getMouseBufferCoords(e), !this._model.selectionStart) return;
    this._model.selectionEnd = void 0;
    let i = this._bufferService.buffer.lines.get(this._model.selectionStart[1]);
    i && i.length !== this._model.selectionStart[0] && i.hasWidth(this._model.selectionStart[0]) === 0 && this._model.selectionStart[0]++;
  }
  _handleDoubleClick(e) {
    this._selectWordAtCursor(e, true) && (this._activeSelectionMode = 1);
  }
  _handleTripleClick(e) {
    let i = this._getMouseBufferCoords(e);
    i && (this._activeSelectionMode = 2, this._selectLineAt(i[1]));
  }
  shouldColumnSelect(e) {
    return e.altKey && !(Zt && this._optionsService.rawOptions.macOptionClickForcesSelection);
  }
  _handleMouseMove(e) {
    if (e.stopImmediatePropagation(), !this._model.selectionStart) return;
    let i = this._model.selectionEnd ? [this._model.selectionEnd[0], this._model.selectionEnd[1]] : null;
    if (this._model.selectionEnd = this._getMouseBufferCoords(e), !this._model.selectionEnd) {
      this.refresh(true);
      return;
    }
    this._activeSelectionMode === 2 ? this._model.selectionEnd[1] < this._model.selectionStart[1] ? this._model.selectionEnd[0] = 0 : this._model.selectionEnd[0] = this._bufferService.cols : this._activeSelectionMode === 1 && this._selectToWordAt(this._model.selectionEnd), this._dragScrollAmount = this._getMouseEventScrollAmount(e), this._activeSelectionMode !== 3 && (this._dragScrollAmount > 0 ? this._model.selectionEnd[0] = this._bufferService.cols : this._dragScrollAmount < 0 && (this._model.selectionEnd[0] = 0));
    let r = this._bufferService.buffer;
    if (this._model.selectionEnd[1] < r.lines.length) {
      let n = r.lines.get(this._model.selectionEnd[1]);
      n && n.hasWidth(this._model.selectionEnd[0]) === 0 && this._model.selectionEnd[0] < this._bufferService.cols && this._model.selectionEnd[0]++;
    }
    (!i || i[0] !== this._model.selectionEnd[0] || i[1] !== this._model.selectionEnd[1]) && this.refresh(true);
  }
  _dragScroll() {
    if (!(!this._model.selectionEnd || !this._model.selectionStart) && this._dragScrollAmount) {
      this._onRequestScrollLines.fire({ amount: this._dragScrollAmount, suppressScrollEvent: false });
      let e = this._bufferService.buffer;
      this._dragScrollAmount > 0 ? (this._activeSelectionMode !== 3 && (this._model.selectionEnd[0] = this._bufferService.cols), this._model.selectionEnd[1] = Math.min(e.ydisp + this._bufferService.rows, e.lines.length - 1)) : (this._activeSelectionMode !== 3 && (this._model.selectionEnd[0] = 0), this._model.selectionEnd[1] = e.ydisp), this.refresh();
    }
  }
  _handleMouseUp(e) {
    let i = e.timeStamp - this._mouseDownTimeStamp;
    if (this._removeMouseDownListeners(), this.selectionText.length <= 1 && i < Xa && e.altKey && this._optionsService.rawOptions.altClickMovesCursor) {
      if (this._bufferService.buffer.ybase === this._bufferService.buffer.ydisp) {
        let r = this._mouseService.getCoords(e, this._element, this._bufferService.cols, this._bufferService.rows, false);
        if (r && r[0] !== void 0 && r[1] !== void 0) {
          let n = Jo(r[0] - 1, r[1] - 1, this._bufferService, this._coreService.decPrivateModes.applicationCursorKeys);
          this._coreService.triggerDataEvent(n, true);
        }
      }
    } else this._fireEventIfSelectionChanged();
  }
  _fireEventIfSelectionChanged() {
    let e = this._model.finalSelectionStart, i = this._model.finalSelectionEnd, r = !!e && !!i && (e[0] !== i[0] || e[1] !== i[1]);
    if (!r) {
      this._oldHasSelection && this._fireOnSelectionChange(e, i, r);
      return;
    }
    !e || !i || (!this._oldSelectionStart || !this._oldSelectionEnd || e[0] !== this._oldSelectionStart[0] || e[1] !== this._oldSelectionStart[1] || i[0] !== this._oldSelectionEnd[0] || i[1] !== this._oldSelectionEnd[1]) && this._fireOnSelectionChange(e, i, r);
  }
  _fireOnSelectionChange(e, i, r) {
    this._oldSelectionStart = e, this._oldSelectionEnd = i, this._oldHasSelection = r, this._onSelectionChange.fire();
  }
  _handleBufferActivate(e) {
    this.clearSelection(), this._trimListener.dispose(), this._trimListener = e.activeBuffer.lines.onTrim((i) => this._handleTrim(i));
  }
  _convertViewportColToCharacterIndex(e, i) {
    let r = i;
    for (let n = 0; i >= n; n++) {
      let o2 = e.loadCell(n, this._workCell).getChars().length;
      this._workCell.getWidth() === 0 ? r-- : o2 > 1 && i !== n && (r += o2 - 1);
    }
    return r;
  }
  setSelection(e, i, r) {
    this._model.clearSelection(), this._removeMouseDownListeners(), this._model.selectionStart = [e, i], this._model.selectionStartLength = r, this.refresh(), this._fireEventIfSelectionChanged();
  }
  rightClickSelect(e) {
    this._isClickInSelection(e) || (this._selectWordAtCursor(e, false) && this.refresh(true), this._fireEventIfSelectionChanged());
  }
  _getWordAt(e, i, r = true, n = true) {
    if (e[0] >= this._bufferService.cols) return;
    let o2 = this._bufferService.buffer, l = o2.lines.get(e[1]);
    if (!l) return;
    let a = o2.translateBufferLineToString(e[1], false), u = this._convertViewportColToCharacterIndex(l, e[0]), h3 = u, c = e[0] - u, d = 0, _2 = 0, p = 0, m = 0;
    if (a.charAt(u) === " ") {
      for (; u > 0 && a.charAt(u - 1) === " "; ) u--;
      for (; h3 < a.length && a.charAt(h3 + 1) === " "; ) h3++;
    } else {
      let R = e[0], O = e[0];
      l.getWidth(R) === 0 && (d++, R--), l.getWidth(O) === 2 && (_2++, O++);
      let I = l.getString(O).length;
      for (I > 1 && (m += I - 1, h3 += I - 1); R > 0 && u > 0 && !this._isCharWordSeparator(l.loadCell(R - 1, this._workCell)); ) {
        l.loadCell(R - 1, this._workCell);
        let k = this._workCell.getChars().length;
        this._workCell.getWidth() === 0 ? (d++, R--) : k > 1 && (p += k - 1, u -= k - 1), u--, R--;
      }
      for (; O < l.length && h3 + 1 < a.length && !this._isCharWordSeparator(l.loadCell(O + 1, this._workCell)); ) {
        l.loadCell(O + 1, this._workCell);
        let k = this._workCell.getChars().length;
        this._workCell.getWidth() === 2 ? (_2++, O++) : k > 1 && (m += k - 1, h3 += k - 1), h3++, O++;
      }
    }
    h3++;
    let f = u + c - d + p, A = Math.min(this._bufferService.cols, h3 - u + d + _2 - p - m);
    if (!(!i && a.slice(u, h3).trim() === "")) {
      if (r && f === 0 && l.getCodePoint(0) !== 32) {
        let R = o2.lines.get(e[1] - 1);
        if (R && l.isWrapped && R.getCodePoint(this._bufferService.cols - 1) !== 32) {
          let O = this._getWordAt([this._bufferService.cols - 1, e[1] - 1], false, true, false);
          if (O) {
            let I = this._bufferService.cols - O.start;
            f -= I, A += I;
          }
        }
      }
      if (n && f + A === this._bufferService.cols && l.getCodePoint(this._bufferService.cols - 1) !== 32) {
        let R = o2.lines.get(e[1] + 1);
        if (R?.isWrapped && R.getCodePoint(0) !== 32) {
          let O = this._getWordAt([0, e[1] + 1], false, false, true);
          O && (A += O.length);
        }
      }
      return { start: f, length: A };
    }
  }
  _selectWordAt(e, i) {
    let r = this._getWordAt(e, i);
    if (r) {
      for (; r.start < 0; ) r.start += this._bufferService.cols, e[1]--;
      this._model.selectionStart = [r.start, e[1]], this._model.selectionStartLength = r.length;
    }
  }
  _selectToWordAt(e) {
    let i = this._getWordAt(e, true);
    if (i) {
      let r = e[1];
      for (; i.start < 0; ) i.start += this._bufferService.cols, r--;
      if (!this._model.areSelectionValuesReversed()) for (; i.start + i.length > this._bufferService.cols; ) i.length -= this._bufferService.cols, r++;
      this._model.selectionEnd = [this._model.areSelectionValuesReversed() ? i.start : i.start + i.length, r];
    }
  }
  _isCharWordSeparator(e) {
    return e.getWidth() === 0 ? false : this._optionsService.rawOptions.wordSeparator.indexOf(e.getChars()) >= 0;
  }
  _selectLineAt(e) {
    let i = this._bufferService.buffer.getWrappedRangeForLine(e), r = { start: { x: 0, y: i.first }, end: { x: this._bufferService.cols - 1, y: i.last } };
    this._model.selectionStart = [0, i.first], this._model.selectionEnd = void 0, this._model.selectionStartLength = ws(r, this._bufferService.cols);
  }
};
ei = M([S(3, F), S(4, ge), S(5, Dt), S(6, H), S(7, ce), S(8, ae)], ei);
var Hi = class {
  constructor() {
    this._data = {};
  }
  set(t, e, i) {
    this._data[t] || (this._data[t] = {}), this._data[t][e] = i;
  }
  get(t, e) {
    return this._data[t] ? this._data[t][e] : void 0;
  }
  clear() {
    this._data = {};
  }
};
var Wi = class {
  constructor() {
    this._color = new Hi();
    this._css = new Hi();
  }
  setCss(t, e, i) {
    this._css.set(t, e, i);
  }
  getCss(t, e) {
    return this._css.get(t, e);
  }
  setColor(t, e, i) {
    this._color.set(t, e, i);
  }
  getColor(t, e) {
    return this._color.get(t, e);
  }
  clear() {
    this._color.clear(), this._css.clear();
  }
};
var re = Object.freeze((() => {
  let s15 = [z.toColor("#2e3436"), z.toColor("#cc0000"), z.toColor("#4e9a06"), z.toColor("#c4a000"), z.toColor("#3465a4"), z.toColor("#75507b"), z.toColor("#06989a"), z.toColor("#d3d7cf"), z.toColor("#555753"), z.toColor("#ef2929"), z.toColor("#8ae234"), z.toColor("#fce94f"), z.toColor("#729fcf"), z.toColor("#ad7fa8"), z.toColor("#34e2e2"), z.toColor("#eeeeec")], t = [0, 95, 135, 175, 215, 255];
  for (let e = 0; e < 216; e++) {
    let i = t[e / 36 % 6 | 0], r = t[e / 6 % 6 | 0], n = t[e % 6];
    s15.push({ css: j.toCss(i, r, n), rgba: j.toRgba(i, r, n) });
  }
  for (let e = 0; e < 24; e++) {
    let i = 8 + e * 10;
    s15.push({ css: j.toCss(i, i, i), rgba: j.toRgba(i, i, i) });
  }
  return s15;
})());
var St = z.toColor("#ffffff");
var Ki = z.toColor("#000000");
var tl = z.toColor("#ffffff");
var il = Ki;
var Ui = { css: "rgba(255, 255, 255, 0.3)", rgba: 4294967117 };
var Qa = St;
var ti = class extends D {
  constructor(e) {
    super();
    this._optionsService = e;
    this._contrastCache = new Wi();
    this._halfContrastCache = new Wi();
    this._onChangeColors = this._register(new v());
    this.onChangeColors = this._onChangeColors.event;
    this._colors = { foreground: St, background: Ki, cursor: tl, cursorAccent: il, selectionForeground: void 0, selectionBackgroundTransparent: Ui, selectionBackgroundOpaque: U.blend(Ki, Ui), selectionInactiveBackgroundTransparent: Ui, selectionInactiveBackgroundOpaque: U.blend(Ki, Ui), scrollbarSliderBackground: U.opacity(St, 0.2), scrollbarSliderHoverBackground: U.opacity(St, 0.4), scrollbarSliderActiveBackground: U.opacity(St, 0.5), overviewRulerBorder: St, ansi: re.slice(), contrastCache: this._contrastCache, halfContrastCache: this._halfContrastCache }, this._updateRestoreColors(), this._setTheme(this._optionsService.rawOptions.theme), this._register(this._optionsService.onSpecificOptionChange("minimumContrastRatio", () => this._contrastCache.clear())), this._register(this._optionsService.onSpecificOptionChange("theme", () => this._setTheme(this._optionsService.rawOptions.theme)));
  }
  get colors() {
    return this._colors;
  }
  _setTheme(e = {}) {
    let i = this._colors;
    if (i.foreground = K(e.foreground, St), i.background = K(e.background, Ki), i.cursor = U.blend(i.background, K(e.cursor, tl)), i.cursorAccent = U.blend(i.background, K(e.cursorAccent, il)), i.selectionBackgroundTransparent = K(e.selectionBackground, Ui), i.selectionBackgroundOpaque = U.blend(i.background, i.selectionBackgroundTransparent), i.selectionInactiveBackgroundTransparent = K(e.selectionInactiveBackground, i.selectionBackgroundTransparent), i.selectionInactiveBackgroundOpaque = U.blend(i.background, i.selectionInactiveBackgroundTransparent), i.selectionForeground = e.selectionForeground ? K(e.selectionForeground, ps) : void 0, i.selectionForeground === ps && (i.selectionForeground = void 0), U.isOpaque(i.selectionBackgroundTransparent) && (i.selectionBackgroundTransparent = U.opacity(i.selectionBackgroundTransparent, 0.3)), U.isOpaque(i.selectionInactiveBackgroundTransparent) && (i.selectionInactiveBackgroundTransparent = U.opacity(i.selectionInactiveBackgroundTransparent, 0.3)), i.scrollbarSliderBackground = K(e.scrollbarSliderBackground, U.opacity(i.foreground, 0.2)), i.scrollbarSliderHoverBackground = K(e.scrollbarSliderHoverBackground, U.opacity(i.foreground, 0.4)), i.scrollbarSliderActiveBackground = K(e.scrollbarSliderActiveBackground, U.opacity(i.foreground, 0.5)), i.overviewRulerBorder = K(e.overviewRulerBorder, Qa), i.ansi = re.slice(), i.ansi[0] = K(e.black, re[0]), i.ansi[1] = K(e.red, re[1]), i.ansi[2] = K(e.green, re[2]), i.ansi[3] = K(e.yellow, re[3]), i.ansi[4] = K(e.blue, re[4]), i.ansi[5] = K(e.magenta, re[5]), i.ansi[6] = K(e.cyan, re[6]), i.ansi[7] = K(e.white, re[7]), i.ansi[8] = K(e.brightBlack, re[8]), i.ansi[9] = K(e.brightRed, re[9]), i.ansi[10] = K(e.brightGreen, re[10]), i.ansi[11] = K(e.brightYellow, re[11]), i.ansi[12] = K(e.brightBlue, re[12]), i.ansi[13] = K(e.brightMagenta, re[13]), i.ansi[14] = K(e.brightCyan, re[14]), i.ansi[15] = K(e.brightWhite, re[15]), e.extendedAnsi) {
      let r = Math.min(i.ansi.length - 16, e.extendedAnsi.length);
      for (let n = 0; n < r; n++) i.ansi[n + 16] = K(e.extendedAnsi[n], re[n + 16]);
    }
    this._contrastCache.clear(), this._halfContrastCache.clear(), this._updateRestoreColors(), this._onChangeColors.fire(this.colors);
  }
  restoreColor(e) {
    this._restoreColor(e), this._onChangeColors.fire(this.colors);
  }
  _restoreColor(e) {
    if (e === void 0) {
      for (let i = 0; i < this._restoreColors.ansi.length; ++i) this._colors.ansi[i] = this._restoreColors.ansi[i];
      return;
    }
    switch (e) {
      case 256:
        this._colors.foreground = this._restoreColors.foreground;
        break;
      case 257:
        this._colors.background = this._restoreColors.background;
        break;
      case 258:
        this._colors.cursor = this._restoreColors.cursor;
        break;
      default:
        this._colors.ansi[e] = this._restoreColors.ansi[e];
    }
  }
  modifyColors(e) {
    e(this._colors), this._onChangeColors.fire(this.colors);
  }
  _updateRestoreColors() {
    this._restoreColors = { foreground: this._colors.foreground, background: this._colors.background, cursor: this._colors.cursor, ansi: this._colors.ansi.slice() };
  }
};
ti = M([S(0, H)], ti);
function K(s15, t) {
  if (s15 !== void 0) try {
    return z.toColor(s15);
  } catch {
  }
  return t;
}
var Rs = class {
  constructor(...t) {
    this._entries = /* @__PURE__ */ new Map();
    for (let [e, i] of t) this.set(e, i);
  }
  set(t, e) {
    let i = this._entries.get(t);
    return this._entries.set(t, e), i;
  }
  forEach(t) {
    for (let [e, i] of this._entries.entries()) t(e, i);
  }
  has(t) {
    return this._entries.has(t);
  }
  get(t) {
    return this._entries.get(t);
  }
};
var ln = class {
  constructor() {
    this._services = new Rs();
    this._services.set(xt, this);
  }
  setService(t, e) {
    this._services.set(t, e);
  }
  getService(t) {
    return this._services.get(t);
  }
  createInstance(t, ...e) {
    let i = Xs(t).sort((o2, l) => o2.index - l.index), r = [];
    for (let o2 of i) {
      let l = this._services.get(o2.id);
      if (!l) throw new Error(`[createInstance] ${t.name} depends on UNKNOWN service ${o2.id._id}.`);
      r.push(l);
    }
    let n = i.length > 0 ? i[0].index : e.length;
    if (e.length !== n) throw new Error(`[createInstance] First service dependency of ${t.name} at position ${n + 1} conflicts with ${e.length} static arguments`);
    return new t(...e, ...r);
  }
};
var ec = { trace: 0, debug: 1, info: 2, warn: 3, error: 4, off: 5 };
var tc = "xterm.js: ";
var ii = class extends D {
  constructor(e) {
    super();
    this._optionsService = e;
    this._logLevel = 5;
    this._updateLogLevel(), this._register(this._optionsService.onSpecificOptionChange("logLevel", () => this._updateLogLevel())), ic = this;
  }
  get logLevel() {
    return this._logLevel;
  }
  _updateLogLevel() {
    this._logLevel = ec[this._optionsService.rawOptions.logLevel];
  }
  _evalLazyOptionalParams(e) {
    for (let i = 0; i < e.length; i++) typeof e[i] == "function" && (e[i] = e[i]());
  }
  _log(e, i, r) {
    this._evalLazyOptionalParams(r), e.call(console, (this._optionsService.options.logger ? "" : tc) + i, ...r);
  }
  trace(e, ...i) {
    this._logLevel <= 0 && this._log(this._optionsService.options.logger?.trace.bind(this._optionsService.options.logger) ?? console.log, e, i);
  }
  debug(e, ...i) {
    this._logLevel <= 1 && this._log(this._optionsService.options.logger?.debug.bind(this._optionsService.options.logger) ?? console.log, e, i);
  }
  info(e, ...i) {
    this._logLevel <= 2 && this._log(this._optionsService.options.logger?.info.bind(this._optionsService.options.logger) ?? console.info, e, i);
  }
  warn(e, ...i) {
    this._logLevel <= 3 && this._log(this._optionsService.options.logger?.warn.bind(this._optionsService.options.logger) ?? console.warn, e, i);
  }
  error(e, ...i) {
    this._logLevel <= 4 && this._log(this._optionsService.options.logger?.error.bind(this._optionsService.options.logger) ?? console.error, e, i);
  }
};
ii = M([S(0, H)], ii);
var ic;
var zi = class extends D {
  constructor(e) {
    super();
    this._maxLength = e;
    this.onDeleteEmitter = this._register(new v());
    this.onDelete = this.onDeleteEmitter.event;
    this.onInsertEmitter = this._register(new v());
    this.onInsert = this.onInsertEmitter.event;
    this.onTrimEmitter = this._register(new v());
    this.onTrim = this.onTrimEmitter.event;
    this._array = new Array(this._maxLength), this._startIndex = 0, this._length = 0;
  }
  get maxLength() {
    return this._maxLength;
  }
  set maxLength(e) {
    if (this._maxLength === e) return;
    let i = new Array(e);
    for (let r = 0; r < Math.min(e, this.length); r++) i[r] = this._array[this._getCyclicIndex(r)];
    this._array = i, this._maxLength = e, this._startIndex = 0;
  }
  get length() {
    return this._length;
  }
  set length(e) {
    if (e > this._length) for (let i = this._length; i < e; i++) this._array[i] = void 0;
    this._length = e;
  }
  get(e) {
    return this._array[this._getCyclicIndex(e)];
  }
  set(e, i) {
    this._array[this._getCyclicIndex(e)] = i;
  }
  push(e) {
    this._array[this._getCyclicIndex(this._length)] = e, this._length === this._maxLength ? (this._startIndex = ++this._startIndex % this._maxLength, this.onTrimEmitter.fire(1)) : this._length++;
  }
  recycle() {
    if (this._length !== this._maxLength) throw new Error("Can only recycle when the buffer is full");
    return this._startIndex = ++this._startIndex % this._maxLength, this.onTrimEmitter.fire(1), this._array[this._getCyclicIndex(this._length - 1)];
  }
  get isFull() {
    return this._length === this._maxLength;
  }
  pop() {
    return this._array[this._getCyclicIndex(this._length-- - 1)];
  }
  splice(e, i, ...r) {
    if (i) {
      for (let n = e; n < this._length - i; n++) this._array[this._getCyclicIndex(n)] = this._array[this._getCyclicIndex(n + i)];
      this._length -= i, this.onDeleteEmitter.fire({ index: e, amount: i });
    }
    for (let n = this._length - 1; n >= e; n--) this._array[this._getCyclicIndex(n + r.length)] = this._array[this._getCyclicIndex(n)];
    for (let n = 0; n < r.length; n++) this._array[this._getCyclicIndex(e + n)] = r[n];
    if (r.length && this.onInsertEmitter.fire({ index: e, amount: r.length }), this._length + r.length > this._maxLength) {
      let n = this._length + r.length - this._maxLength;
      this._startIndex += n, this._length = this._maxLength, this.onTrimEmitter.fire(n);
    } else this._length += r.length;
  }
  trimStart(e) {
    e > this._length && (e = this._length), this._startIndex += e, this._length -= e, this.onTrimEmitter.fire(e);
  }
  shiftElements(e, i, r) {
    if (!(i <= 0)) {
      if (e < 0 || e >= this._length) throw new Error("start argument out of range");
      if (e + r < 0) throw new Error("Cannot shift elements in list beyond index 0");
      if (r > 0) {
        for (let o2 = i - 1; o2 >= 0; o2--) this.set(e + o2 + r, this.get(e + o2));
        let n = e + i + r - this._length;
        if (n > 0) for (this._length += n; this._length > this._maxLength; ) this._length--, this._startIndex++, this.onTrimEmitter.fire(1);
      } else for (let n = 0; n < i; n++) this.set(e + n + r, this.get(e + n));
    }
  }
  _getCyclicIndex(e) {
    return (this._startIndex + e) % this._maxLength;
  }
};
var B = 3;
var X = Object.freeze(new De());
var an = 0;
var Ls = 2;
var Ze = class s12 {
  constructor(t, e, i = false) {
    this.isWrapped = i;
    this._combined = {};
    this._extendedAttrs = {};
    this._data = new Uint32Array(t * B);
    let r = e || q.fromCharData([0, ir, 1, 0]);
    for (let n = 0; n < t; ++n) this.setCell(n, r);
    this.length = t;
  }
  get(t) {
    let e = this._data[t * B + 0], i = e & 2097151;
    return [this._data[t * B + 1], e & 2097152 ? this._combined[t] : i ? Ce(i) : "", e >> 22, e & 2097152 ? this._combined[t].charCodeAt(this._combined[t].length - 1) : i];
  }
  set(t, e) {
    this._data[t * B + 1] = e[0], e[1].length > 1 ? (this._combined[t] = e[1], this._data[t * B + 0] = t | 2097152 | e[2] << 22) : this._data[t * B + 0] = e[1].charCodeAt(0) | e[2] << 22;
  }
  getWidth(t) {
    return this._data[t * B + 0] >> 22;
  }
  hasWidth(t) {
    return this._data[t * B + 0] & 12582912;
  }
  getFg(t) {
    return this._data[t * B + 1];
  }
  getBg(t) {
    return this._data[t * B + 2];
  }
  hasContent(t) {
    return this._data[t * B + 0] & 4194303;
  }
  getCodePoint(t) {
    let e = this._data[t * B + 0];
    return e & 2097152 ? this._combined[t].charCodeAt(this._combined[t].length - 1) : e & 2097151;
  }
  isCombined(t) {
    return this._data[t * B + 0] & 2097152;
  }
  getString(t) {
    let e = this._data[t * B + 0];
    return e & 2097152 ? this._combined[t] : e & 2097151 ? Ce(e & 2097151) : "";
  }
  isProtected(t) {
    return this._data[t * B + 2] & 536870912;
  }
  loadCell(t, e) {
    return an = t * B, e.content = this._data[an + 0], e.fg = this._data[an + 1], e.bg = this._data[an + 2], e.content & 2097152 && (e.combinedData = this._combined[t]), e.bg & 268435456 && (e.extended = this._extendedAttrs[t]), e;
  }
  setCell(t, e) {
    e.content & 2097152 && (this._combined[t] = e.combinedData), e.bg & 268435456 && (this._extendedAttrs[t] = e.extended), this._data[t * B + 0] = e.content, this._data[t * B + 1] = e.fg, this._data[t * B + 2] = e.bg;
  }
  setCellFromCodepoint(t, e, i, r) {
    r.bg & 268435456 && (this._extendedAttrs[t] = r.extended), this._data[t * B + 0] = e | i << 22, this._data[t * B + 1] = r.fg, this._data[t * B + 2] = r.bg;
  }
  addCodepointToCell(t, e, i) {
    let r = this._data[t * B + 0];
    r & 2097152 ? this._combined[t] += Ce(e) : r & 2097151 ? (this._combined[t] = Ce(r & 2097151) + Ce(e), r &= -2097152, r |= 2097152) : r = e | 1 << 22, i && (r &= -12582913, r |= i << 22), this._data[t * B + 0] = r;
  }
  insertCells(t, e, i) {
    if (t %= this.length, t && this.getWidth(t - 1) === 2 && this.setCellFromCodepoint(t - 1, 0, 1, i), e < this.length - t) {
      let r = new q();
      for (let n = this.length - t - e - 1; n >= 0; --n) this.setCell(t + e + n, this.loadCell(t + n, r));
      for (let n = 0; n < e; ++n) this.setCell(t + n, i);
    } else for (let r = t; r < this.length; ++r) this.setCell(r, i);
    this.getWidth(this.length - 1) === 2 && this.setCellFromCodepoint(this.length - 1, 0, 1, i);
  }
  deleteCells(t, e, i) {
    if (t %= this.length, e < this.length - t) {
      let r = new q();
      for (let n = 0; n < this.length - t - e; ++n) this.setCell(t + n, this.loadCell(t + e + n, r));
      for (let n = this.length - e; n < this.length; ++n) this.setCell(n, i);
    } else for (let r = t; r < this.length; ++r) this.setCell(r, i);
    t && this.getWidth(t - 1) === 2 && this.setCellFromCodepoint(t - 1, 0, 1, i), this.getWidth(t) === 0 && !this.hasContent(t) && this.setCellFromCodepoint(t, 0, 1, i);
  }
  replaceCells(t, e, i, r = false) {
    if (r) {
      for (t && this.getWidth(t - 1) === 2 && !this.isProtected(t - 1) && this.setCellFromCodepoint(t - 1, 0, 1, i), e < this.length && this.getWidth(e - 1) === 2 && !this.isProtected(e) && this.setCellFromCodepoint(e, 0, 1, i); t < e && t < this.length; ) this.isProtected(t) || this.setCell(t, i), t++;
      return;
    }
    for (t && this.getWidth(t - 1) === 2 && this.setCellFromCodepoint(t - 1, 0, 1, i), e < this.length && this.getWidth(e - 1) === 2 && this.setCellFromCodepoint(e, 0, 1, i); t < e && t < this.length; ) this.setCell(t++, i);
  }
  resize(t, e) {
    if (t === this.length) return this._data.length * 4 * Ls < this._data.buffer.byteLength;
    let i = t * B;
    if (t > this.length) {
      if (this._data.buffer.byteLength >= i * 4) this._data = new Uint32Array(this._data.buffer, 0, i);
      else {
        let r = new Uint32Array(i);
        r.set(this._data), this._data = r;
      }
      for (let r = this.length; r < t; ++r) this.setCell(r, e);
    } else {
      this._data = this._data.subarray(0, i);
      let r = Object.keys(this._combined);
      for (let o2 = 0; o2 < r.length; o2++) {
        let l = parseInt(r[o2], 10);
        l >= t && delete this._combined[l];
      }
      let n = Object.keys(this._extendedAttrs);
      for (let o2 = 0; o2 < n.length; o2++) {
        let l = parseInt(n[o2], 10);
        l >= t && delete this._extendedAttrs[l];
      }
    }
    return this.length = t, i * 4 * Ls < this._data.buffer.byteLength;
  }
  cleanupMemory() {
    if (this._data.length * 4 * Ls < this._data.buffer.byteLength) {
      let t = new Uint32Array(this._data.length);
      return t.set(this._data), this._data = t, 1;
    }
    return 0;
  }
  fill(t, e = false) {
    if (e) {
      for (let i = 0; i < this.length; ++i) this.isProtected(i) || this.setCell(i, t);
      return;
    }
    this._combined = {}, this._extendedAttrs = {};
    for (let i = 0; i < this.length; ++i) this.setCell(i, t);
  }
  copyFrom(t) {
    this.length !== t.length ? this._data = new Uint32Array(t._data) : this._data.set(t._data), this.length = t.length, this._combined = {};
    for (let e in t._combined) this._combined[e] = t._combined[e];
    this._extendedAttrs = {};
    for (let e in t._extendedAttrs) this._extendedAttrs[e] = t._extendedAttrs[e];
    this.isWrapped = t.isWrapped;
  }
  clone() {
    let t = new s12(0);
    t._data = new Uint32Array(this._data), t.length = this.length;
    for (let e in this._combined) t._combined[e] = this._combined[e];
    for (let e in this._extendedAttrs) t._extendedAttrs[e] = this._extendedAttrs[e];
    return t.isWrapped = this.isWrapped, t;
  }
  getTrimmedLength() {
    for (let t = this.length - 1; t >= 0; --t) if (this._data[t * B + 0] & 4194303) return t + (this._data[t * B + 0] >> 22);
    return 0;
  }
  getNoBgTrimmedLength() {
    for (let t = this.length - 1; t >= 0; --t) if (this._data[t * B + 0] & 4194303 || this._data[t * B + 2] & 50331648) return t + (this._data[t * B + 0] >> 22);
    return 0;
  }
  copyCellsFrom(t, e, i, r, n) {
    let o2 = t._data;
    if (n) for (let a = r - 1; a >= 0; a--) {
      for (let u = 0; u < B; u++) this._data[(i + a) * B + u] = o2[(e + a) * B + u];
      o2[(e + a) * B + 2] & 268435456 && (this._extendedAttrs[i + a] = t._extendedAttrs[e + a]);
    }
    else for (let a = 0; a < r; a++) {
      for (let u = 0; u < B; u++) this._data[(i + a) * B + u] = o2[(e + a) * B + u];
      o2[(e + a) * B + 2] & 268435456 && (this._extendedAttrs[i + a] = t._extendedAttrs[e + a]);
    }
    let l = Object.keys(t._combined);
    for (let a = 0; a < l.length; a++) {
      let u = parseInt(l[a], 10);
      u >= e && (this._combined[u - e + i] = t._combined[u]);
    }
  }
  translateToString(t, e, i, r) {
    e = e ?? 0, i = i ?? this.length, t && (i = Math.min(i, this.getTrimmedLength())), r && (r.length = 0);
    let n = "";
    for (; e < i; ) {
      let o2 = this._data[e * B + 0], l = o2 & 2097151, a = o2 & 2097152 ? this._combined[e] : l ? Ce(l) : we;
      if (n += a, r) for (let u = 0; u < a.length; ++u) r.push(e);
      e += o2 >> 22 || 1;
    }
    return r && r.push(e), n;
  }
};
function sl(s15, t, e, i, r, n) {
  let o2 = [];
  for (let l = 0; l < s15.length - 1; l++) {
    let a = l, u = s15.get(++a);
    if (!u.isWrapped) continue;
    let h3 = [s15.get(l)];
    for (; a < s15.length && u.isWrapped; ) h3.push(u), u = s15.get(++a);
    if (!n && i >= l && i < a) {
      l += h3.length - 1;
      continue;
    }
    let c = 0, d = ri(h3, c, t), _2 = 1, p = 0;
    for (; _2 < h3.length; ) {
      let f = ri(h3, _2, t), A = f - p, R = e - d, O = Math.min(A, R);
      h3[c].copyCellsFrom(h3[_2], p, d, O, false), d += O, d === e && (c++, d = 0), p += O, p === f && (_2++, p = 0), d === 0 && c !== 0 && h3[c - 1].getWidth(e - 1) === 2 && (h3[c].copyCellsFrom(h3[c - 1], e - 1, d++, 1, false), h3[c - 1].setCell(e - 1, r));
    }
    h3[c].replaceCells(d, e, r);
    let m = 0;
    for (let f = h3.length - 1; f > 0 && (f > c || h3[f].getTrimmedLength() === 0); f--) m++;
    m > 0 && (o2.push(l + h3.length - m), o2.push(m)), l += h3.length - 1;
  }
  return o2;
}
function ol(s15, t) {
  let e = [], i = 0, r = t[i], n = 0;
  for (let o2 = 0; o2 < s15.length; o2++) if (r === o2) {
    let l = t[++i];
    s15.onDeleteEmitter.fire({ index: o2 - n, amount: l }), o2 += l - 1, n += l, r = t[++i];
  } else e.push(o2);
  return { layout: e, countRemoved: n };
}
function ll(s15, t) {
  let e = [];
  for (let i = 0; i < t.length; i++) e.push(s15.get(t[i]));
  for (let i = 0; i < e.length; i++) s15.set(i, e[i]);
  s15.length = t.length;
}
function al(s15, t, e) {
  let i = [], r = s15.map((a, u) => ri(s15, u, t)).reduce((a, u) => a + u), n = 0, o2 = 0, l = 0;
  for (; l < r; ) {
    if (r - l < e) {
      i.push(r - l);
      break;
    }
    n += e;
    let a = ri(s15, o2, t);
    n > a && (n -= a, o2++);
    let u = s15[o2].getWidth(n - 1) === 2;
    u && n--;
    let h3 = u ? e - 1 : e;
    i.push(h3), l += h3;
  }
  return i;
}
function ri(s15, t, e) {
  if (t === s15.length - 1) return s15[t].getTrimmedLength();
  let i = !s15[t].hasContent(e - 1) && s15[t].getWidth(e - 1) === 1, r = s15[t + 1].getWidth(0) === 2;
  return i && r ? e - 1 : e;
}
var un = class un2 {
  constructor(t) {
    this.line = t;
    this.isDisposed = false;
    this._disposables = [];
    this._id = un2._nextId++;
    this._onDispose = this.register(new v());
    this.onDispose = this._onDispose.event;
  }
  get id() {
    return this._id;
  }
  dispose() {
    this.isDisposed || (this.isDisposed = true, this.line = -1, this._onDispose.fire(), Ne(this._disposables), this._disposables.length = 0);
  }
  register(t) {
    return this._disposables.push(t), t;
  }
};
un._nextId = 1;
var cn = un;
var ne = {};
var Je = ne.B;
ne[0] = { "`": "\u25C6", a: "\u2592", b: "\u2409", c: "\u240C", d: "\u240D", e: "\u240A", f: "\xB0", g: "\xB1", h: "\u2424", i: "\u240B", j: "\u2518", k: "\u2510", l: "\u250C", m: "\u2514", n: "\u253C", o: "\u23BA", p: "\u23BB", q: "\u2500", r: "\u23BC", s: "\u23BD", t: "\u251C", u: "\u2524", v: "\u2534", w: "\u252C", x: "\u2502", y: "\u2264", z: "\u2265", "{": "\u03C0", "|": "\u2260", "}": "\xA3", "~": "\xB7" };
ne.A = { "#": "\xA3" };
ne.B = void 0;
ne[4] = { "#": "\xA3", "@": "\xBE", "[": "ij", "\\": "\xBD", "]": "|", "{": "\xA8", "|": "f", "}": "\xBC", "~": "\xB4" };
ne.C = ne[5] = { "[": "\xC4", "\\": "\xD6", "]": "\xC5", "^": "\xDC", "`": "\xE9", "{": "\xE4", "|": "\xF6", "}": "\xE5", "~": "\xFC" };
ne.R = { "#": "\xA3", "@": "\xE0", "[": "\xB0", "\\": "\xE7", "]": "\xA7", "{": "\xE9", "|": "\xF9", "}": "\xE8", "~": "\xA8" };
ne.Q = { "@": "\xE0", "[": "\xE2", "\\": "\xE7", "]": "\xEA", "^": "\xEE", "`": "\xF4", "{": "\xE9", "|": "\xF9", "}": "\xE8", "~": "\xFB" };
ne.K = { "@": "\xA7", "[": "\xC4", "\\": "\xD6", "]": "\xDC", "{": "\xE4", "|": "\xF6", "}": "\xFC", "~": "\xDF" };
ne.Y = { "#": "\xA3", "@": "\xA7", "[": "\xB0", "\\": "\xE7", "]": "\xE9", "`": "\xF9", "{": "\xE0", "|": "\xF2", "}": "\xE8", "~": "\xEC" };
ne.E = ne[6] = { "@": "\xC4", "[": "\xC6", "\\": "\xD8", "]": "\xC5", "^": "\xDC", "`": "\xE4", "{": "\xE6", "|": "\xF8", "}": "\xE5", "~": "\xFC" };
ne.Z = { "#": "\xA3", "@": "\xA7", "[": "\xA1", "\\": "\xD1", "]": "\xBF", "{": "\xB0", "|": "\xF1", "}": "\xE7" };
ne.H = ne[7] = { "@": "\xC9", "[": "\xC4", "\\": "\xD6", "]": "\xC5", "^": "\xDC", "`": "\xE9", "{": "\xE4", "|": "\xF6", "}": "\xE5", "~": "\xFC" };
ne["="] = { "#": "\xF9", "@": "\xE0", "[": "\xE9", "\\": "\xE7", "]": "\xEA", "^": "\xEE", _: "\xE8", "`": "\xF4", "{": "\xE4", "|": "\xF6", "}": "\xFC", "~": "\xFB" };
var cl = 4294967295;
var $i = class {
  constructor(t, e, i) {
    this._hasScrollback = t;
    this._optionsService = e;
    this._bufferService = i;
    this.ydisp = 0;
    this.ybase = 0;
    this.y = 0;
    this.x = 0;
    this.tabs = {};
    this.savedY = 0;
    this.savedX = 0;
    this.savedCurAttrData = X.clone();
    this.savedCharset = Je;
    this.markers = [];
    this._nullCell = q.fromCharData([0, ir, 1, 0]);
    this._whitespaceCell = q.fromCharData([0, we, 1, 32]);
    this._isClearing = false;
    this._memoryCleanupQueue = new Jt();
    this._memoryCleanupPosition = 0;
    this._cols = this._bufferService.cols, this._rows = this._bufferService.rows, this.lines = new zi(this._getCorrectBufferLength(this._rows)), this.scrollTop = 0, this.scrollBottom = this._rows - 1, this.setupTabStops();
  }
  getNullCell(t) {
    return t ? (this._nullCell.fg = t.fg, this._nullCell.bg = t.bg, this._nullCell.extended = t.extended) : (this._nullCell.fg = 0, this._nullCell.bg = 0, this._nullCell.extended = new rt()), this._nullCell;
  }
  getWhitespaceCell(t) {
    return t ? (this._whitespaceCell.fg = t.fg, this._whitespaceCell.bg = t.bg, this._whitespaceCell.extended = t.extended) : (this._whitespaceCell.fg = 0, this._whitespaceCell.bg = 0, this._whitespaceCell.extended = new rt()), this._whitespaceCell;
  }
  getBlankLine(t, e) {
    return new Ze(this._bufferService.cols, this.getNullCell(t), e);
  }
  get hasScrollback() {
    return this._hasScrollback && this.lines.maxLength > this._rows;
  }
  get isCursorInViewport() {
    let e = this.ybase + this.y - this.ydisp;
    return e >= 0 && e < this._rows;
  }
  _getCorrectBufferLength(t) {
    if (!this._hasScrollback) return t;
    let e = t + this._optionsService.rawOptions.scrollback;
    return e > cl ? cl : e;
  }
  fillViewportRows(t) {
    if (this.lines.length === 0) {
      t === void 0 && (t = X);
      let e = this._rows;
      for (; e--; ) this.lines.push(this.getBlankLine(t));
    }
  }
  clear() {
    this.ydisp = 0, this.ybase = 0, this.y = 0, this.x = 0, this.lines = new zi(this._getCorrectBufferLength(this._rows)), this.scrollTop = 0, this.scrollBottom = this._rows - 1, this.setupTabStops();
  }
  resize(t, e) {
    let i = this.getNullCell(X), r = 0, n = this._getCorrectBufferLength(e);
    if (n > this.lines.maxLength && (this.lines.maxLength = n), this.lines.length > 0) {
      if (this._cols < t) for (let l = 0; l < this.lines.length; l++) r += +this.lines.get(l).resize(t, i);
      let o2 = 0;
      if (this._rows < e) for (let l = this._rows; l < e; l++) this.lines.length < e + this.ybase && (this._optionsService.rawOptions.windowsMode || this._optionsService.rawOptions.windowsPty.backend !== void 0 || this._optionsService.rawOptions.windowsPty.buildNumber !== void 0 ? this.lines.push(new Ze(t, i)) : this.ybase > 0 && this.lines.length <= this.ybase + this.y + o2 + 1 ? (this.ybase--, o2++, this.ydisp > 0 && this.ydisp--) : this.lines.push(new Ze(t, i)));
      else for (let l = this._rows; l > e; l--) this.lines.length > e + this.ybase && (this.lines.length > this.ybase + this.y + 1 ? this.lines.pop() : (this.ybase++, this.ydisp++));
      if (n < this.lines.maxLength) {
        let l = this.lines.length - n;
        l > 0 && (this.lines.trimStart(l), this.ybase = Math.max(this.ybase - l, 0), this.ydisp = Math.max(this.ydisp - l, 0), this.savedY = Math.max(this.savedY - l, 0)), this.lines.maxLength = n;
      }
      this.x = Math.min(this.x, t - 1), this.y = Math.min(this.y, e - 1), o2 && (this.y += o2), this.savedX = Math.min(this.savedX, t - 1), this.scrollTop = 0;
    }
    if (this.scrollBottom = e - 1, this._isReflowEnabled && (this._reflow(t, e), this._cols > t)) for (let o2 = 0; o2 < this.lines.length; o2++) r += +this.lines.get(o2).resize(t, i);
    this._cols = t, this._rows = e, this._memoryCleanupQueue.clear(), r > 0.1 * this.lines.length && (this._memoryCleanupPosition = 0, this._memoryCleanupQueue.enqueue(() => this._batchedMemoryCleanup()));
  }
  _batchedMemoryCleanup() {
    let t = true;
    this._memoryCleanupPosition >= this.lines.length && (this._memoryCleanupPosition = 0, t = false);
    let e = 0;
    for (; this._memoryCleanupPosition < this.lines.length; ) if (e += this.lines.get(this._memoryCleanupPosition++).cleanupMemory(), e > 100) return true;
    return t;
  }
  get _isReflowEnabled() {
    let t = this._optionsService.rawOptions.windowsPty;
    return t && t.buildNumber ? this._hasScrollback && t.backend === "conpty" && t.buildNumber >= 21376 : this._hasScrollback && !this._optionsService.rawOptions.windowsMode;
  }
  _reflow(t, e) {
    this._cols !== t && (t > this._cols ? this._reflowLarger(t, e) : this._reflowSmaller(t, e));
  }
  _reflowLarger(t, e) {
    let i = this._optionsService.rawOptions.reflowCursorLine, r = sl(this.lines, this._cols, t, this.ybase + this.y, this.getNullCell(X), i);
    if (r.length > 0) {
      let n = ol(this.lines, r);
      ll(this.lines, n.layout), this._reflowLargerAdjustViewport(t, e, n.countRemoved);
    }
  }
  _reflowLargerAdjustViewport(t, e, i) {
    let r = this.getNullCell(X), n = i;
    for (; n-- > 0; ) this.ybase === 0 ? (this.y > 0 && this.y--, this.lines.length < e && this.lines.push(new Ze(t, r))) : (this.ydisp === this.ybase && this.ydisp--, this.ybase--);
    this.savedY = Math.max(this.savedY - i, 0);
  }
  _reflowSmaller(t, e) {
    let i = this._optionsService.rawOptions.reflowCursorLine, r = this.getNullCell(X), n = [], o2 = 0;
    for (let l = this.lines.length - 1; l >= 0; l--) {
      let a = this.lines.get(l);
      if (!a || !a.isWrapped && a.getTrimmedLength() <= t) continue;
      let u = [a];
      for (; a.isWrapped && l > 0; ) a = this.lines.get(--l), u.unshift(a);
      if (!i) {
        let I = this.ybase + this.y;
        if (I >= l && I < l + u.length) continue;
      }
      let h3 = u[u.length - 1].getTrimmedLength(), c = al(u, this._cols, t), d = c.length - u.length, _2;
      this.ybase === 0 && this.y !== this.lines.length - 1 ? _2 = Math.max(0, this.y - this.lines.maxLength + d) : _2 = Math.max(0, this.lines.length - this.lines.maxLength + d);
      let p = [];
      for (let I = 0; I < d; I++) {
        let k = this.getBlankLine(X, true);
        p.push(k);
      }
      p.length > 0 && (n.push({ start: l + u.length + o2, newLines: p }), o2 += p.length), u.push(...p);
      let m = c.length - 1, f = c[m];
      f === 0 && (m--, f = c[m]);
      let A = u.length - d - 1, R = h3;
      for (; A >= 0; ) {
        let I = Math.min(R, f);
        if (u[m] === void 0) break;
        if (u[m].copyCellsFrom(u[A], R - I, f - I, I, true), f -= I, f === 0 && (m--, f = c[m]), R -= I, R === 0) {
          A--;
          let k = Math.max(A, 0);
          R = ri(u, k, this._cols);
        }
      }
      for (let I = 0; I < u.length; I++) c[I] < t && u[I].setCell(c[I], r);
      let O = d - _2;
      for (; O-- > 0; ) this.ybase === 0 ? this.y < e - 1 ? (this.y++, this.lines.pop()) : (this.ybase++, this.ydisp++) : this.ybase < Math.min(this.lines.maxLength, this.lines.length + o2) - e && (this.ybase === this.ydisp && this.ydisp++, this.ybase++);
      this.savedY = Math.min(this.savedY + d, this.ybase + e - 1);
    }
    if (n.length > 0) {
      let l = [], a = [];
      for (let f = 0; f < this.lines.length; f++) a.push(this.lines.get(f));
      let u = this.lines.length, h3 = u - 1, c = 0, d = n[c];
      this.lines.length = Math.min(this.lines.maxLength, this.lines.length + o2);
      let _2 = 0;
      for (let f = Math.min(this.lines.maxLength - 1, u + o2 - 1); f >= 0; f--) if (d && d.start > h3 + _2) {
        for (let A = d.newLines.length - 1; A >= 0; A--) this.lines.set(f--, d.newLines[A]);
        f++, l.push({ index: h3 + 1, amount: d.newLines.length }), _2 += d.newLines.length, d = n[++c];
      } else this.lines.set(f, a[h3--]);
      let p = 0;
      for (let f = l.length - 1; f >= 0; f--) l[f].index += p, this.lines.onInsertEmitter.fire(l[f]), p += l[f].amount;
      let m = Math.max(0, u + o2 - this.lines.maxLength);
      m > 0 && this.lines.onTrimEmitter.fire(m);
    }
  }
  translateBufferLineToString(t, e, i = 0, r) {
    let n = this.lines.get(t);
    return n ? n.translateToString(e, i, r) : "";
  }
  getWrappedRangeForLine(t) {
    let e = t, i = t;
    for (; e > 0 && this.lines.get(e).isWrapped; ) e--;
    for (; i + 1 < this.lines.length && this.lines.get(i + 1).isWrapped; ) i++;
    return { first: e, last: i };
  }
  setupTabStops(t) {
    for (t != null ? this.tabs[t] || (t = this.prevStop(t)) : (this.tabs = {}, t = 0); t < this._cols; t += this._optionsService.rawOptions.tabStopWidth) this.tabs[t] = true;
  }
  prevStop(t) {
    for (t == null && (t = this.x); !this.tabs[--t] && t > 0; ) ;
    return t >= this._cols ? this._cols - 1 : t < 0 ? 0 : t;
  }
  nextStop(t) {
    for (t == null && (t = this.x); !this.tabs[++t] && t < this._cols; ) ;
    return t >= this._cols ? this._cols - 1 : t < 0 ? 0 : t;
  }
  clearMarkers(t) {
    this._isClearing = true;
    for (let e = 0; e < this.markers.length; e++) this.markers[e].line === t && (this.markers[e].dispose(), this.markers.splice(e--, 1));
    this._isClearing = false;
  }
  clearAllMarkers() {
    this._isClearing = true;
    for (let t = 0; t < this.markers.length; t++) this.markers[t].dispose();
    this.markers.length = 0, this._isClearing = false;
  }
  addMarker(t) {
    let e = new cn(t);
    return this.markers.push(e), e.register(this.lines.onTrim((i) => {
      e.line -= i, e.line < 0 && e.dispose();
    })), e.register(this.lines.onInsert((i) => {
      e.line >= i.index && (e.line += i.amount);
    })), e.register(this.lines.onDelete((i) => {
      e.line >= i.index && e.line < i.index + i.amount && e.dispose(), e.line > i.index && (e.line -= i.amount);
    })), e.register(e.onDispose(() => this._removeMarker(e))), e;
  }
  _removeMarker(t) {
    this._isClearing || this.markers.splice(this.markers.indexOf(t), 1);
  }
};
var hn = class extends D {
  constructor(e, i) {
    super();
    this._optionsService = e;
    this._bufferService = i;
    this._onBufferActivate = this._register(new v());
    this.onBufferActivate = this._onBufferActivate.event;
    this.reset(), this._register(this._optionsService.onSpecificOptionChange("scrollback", () => this.resize(this._bufferService.cols, this._bufferService.rows))), this._register(this._optionsService.onSpecificOptionChange("tabStopWidth", () => this.setupTabStops()));
  }
  reset() {
    this._normal = new $i(true, this._optionsService, this._bufferService), this._normal.fillViewportRows(), this._alt = new $i(false, this._optionsService, this._bufferService), this._activeBuffer = this._normal, this._onBufferActivate.fire({ activeBuffer: this._normal, inactiveBuffer: this._alt }), this.setupTabStops();
  }
  get alt() {
    return this._alt;
  }
  get active() {
    return this._activeBuffer;
  }
  get normal() {
    return this._normal;
  }
  activateNormalBuffer() {
    this._activeBuffer !== this._normal && (this._normal.x = this._alt.x, this._normal.y = this._alt.y, this._alt.clearAllMarkers(), this._alt.clear(), this._activeBuffer = this._normal, this._onBufferActivate.fire({ activeBuffer: this._normal, inactiveBuffer: this._alt }));
  }
  activateAltBuffer(e) {
    this._activeBuffer !== this._alt && (this._alt.fillViewportRows(e), this._alt.x = this._normal.x, this._alt.y = this._normal.y, this._activeBuffer = this._alt, this._onBufferActivate.fire({ activeBuffer: this._alt, inactiveBuffer: this._normal }));
  }
  resize(e, i) {
    this._normal.resize(e, i), this._alt.resize(e, i), this.setupTabStops(e);
  }
  setupTabStops(e) {
    this._normal.setupTabStops(e), this._alt.setupTabStops(e);
  }
};
var ks = 2;
var Cs = 1;
var ni = class extends D {
  constructor(e) {
    super();
    this.isUserScrolling = false;
    this._onResize = this._register(new v());
    this.onResize = this._onResize.event;
    this._onScroll = this._register(new v());
    this.onScroll = this._onScroll.event;
    this.cols = Math.max(e.rawOptions.cols || 0, ks), this.rows = Math.max(e.rawOptions.rows || 0, Cs), this.buffers = this._register(new hn(e, this)), this._register(this.buffers.onBufferActivate((i) => {
      this._onScroll.fire(i.activeBuffer.ydisp);
    }));
  }
  get buffer() {
    return this.buffers.active;
  }
  resize(e, i) {
    let r = this.cols !== e, n = this.rows !== i;
    this.cols = e, this.rows = i, this.buffers.resize(e, i), this._onResize.fire({ cols: e, rows: i, colsChanged: r, rowsChanged: n });
  }
  reset() {
    this.buffers.reset(), this.isUserScrolling = false;
  }
  scroll(e, i = false) {
    let r = this.buffer, n;
    n = this._cachedBlankLine, (!n || n.length !== this.cols || n.getFg(0) !== e.fg || n.getBg(0) !== e.bg) && (n = r.getBlankLine(e, i), this._cachedBlankLine = n), n.isWrapped = i;
    let o2 = r.ybase + r.scrollTop, l = r.ybase + r.scrollBottom;
    if (r.scrollTop === 0) {
      let a = r.lines.isFull;
      l === r.lines.length - 1 ? a ? r.lines.recycle().copyFrom(n) : r.lines.push(n.clone()) : r.lines.splice(l + 1, 0, n.clone()), a ? this.isUserScrolling && (r.ydisp = Math.max(r.ydisp - 1, 0)) : (r.ybase++, this.isUserScrolling || r.ydisp++);
    } else {
      let a = l - o2 + 1;
      r.lines.shiftElements(o2 + 1, a - 1, -1), r.lines.set(l, n.clone());
    }
    this.isUserScrolling || (r.ydisp = r.ybase), this._onScroll.fire(r.ydisp);
  }
  scrollLines(e, i) {
    let r = this.buffer;
    if (e < 0) {
      if (r.ydisp === 0) return;
      this.isUserScrolling = true;
    } else e + r.ydisp >= r.ybase && (this.isUserScrolling = false);
    let n = r.ydisp;
    r.ydisp = Math.max(Math.min(r.ydisp + e, r.ybase), 0), n !== r.ydisp && (i || this._onScroll.fire(r.ydisp));
  }
};
ni = M([S(0, H)], ni);
var si = { cols: 80, rows: 24, cursorBlink: false, cursorStyle: "block", cursorWidth: 1, cursorInactiveStyle: "outline", customGlyphs: true, drawBoldTextInBrightColors: true, documentOverride: null, fastScrollModifier: "alt", fastScrollSensitivity: 5, fontFamily: "monospace", fontSize: 15, fontWeight: "normal", fontWeightBold: "bold", ignoreBracketedPasteMode: false, lineHeight: 1, letterSpacing: 0, linkHandler: null, logLevel: "info", logger: null, scrollback: 1e3, scrollOnEraseInDisplay: false, scrollOnUserInput: true, scrollSensitivity: 1, screenReaderMode: false, smoothScrollDuration: 0, macOptionIsMeta: false, macOptionClickForcesSelection: false, minimumContrastRatio: 1, disableStdin: false, allowProposedApi: false, allowTransparency: false, tabStopWidth: 8, theme: {}, reflowCursorLine: false, rescaleOverlappingGlyphs: false, rightClickSelectsWord: Zt, windowOptions: {}, windowsMode: false, windowsPty: {}, wordSeparator: " ()[]{}',\"`", altClickMovesCursor: true, convertEol: false, termName: "xterm", cancelEvents: false, overviewRuler: {} };
var nc = ["normal", "bold", "100", "200", "300", "400", "500", "600", "700", "800", "900"];
var dn = class extends D {
  constructor(e) {
    super();
    this._onOptionChange = this._register(new v());
    this.onOptionChange = this._onOptionChange.event;
    let i = { ...si };
    for (let r in e) if (r in i) try {
      let n = e[r];
      i[r] = this._sanitizeAndValidateOption(r, n);
    } catch (n) {
      console.error(n);
    }
    this.rawOptions = i, this.options = { ...i }, this._setupOptions(), this._register(C(() => {
      this.rawOptions.linkHandler = null, this.rawOptions.documentOverride = null;
    }));
  }
  onSpecificOptionChange(e, i) {
    return this.onOptionChange((r) => {
      r === e && i(this.rawOptions[e]);
    });
  }
  onMultipleOptionChange(e, i) {
    return this.onOptionChange((r) => {
      e.indexOf(r) !== -1 && i();
    });
  }
  _setupOptions() {
    let e = (r) => {
      if (!(r in si)) throw new Error(`No option with key "${r}"`);
      return this.rawOptions[r];
    }, i = (r, n) => {
      if (!(r in si)) throw new Error(`No option with key "${r}"`);
      n = this._sanitizeAndValidateOption(r, n), this.rawOptions[r] !== n && (this.rawOptions[r] = n, this._onOptionChange.fire(r));
    };
    for (let r in this.rawOptions) {
      let n = { get: e.bind(this, r), set: i.bind(this, r) };
      Object.defineProperty(this.options, r, n);
    }
  }
  _sanitizeAndValidateOption(e, i) {
    switch (e) {
      case "cursorStyle":
        if (i || (i = si[e]), !sc(i)) throw new Error(`"${i}" is not a valid value for ${e}`);
        break;
      case "wordSeparator":
        i || (i = si[e]);
        break;
      case "fontWeight":
      case "fontWeightBold":
        if (typeof i == "number" && 1 <= i && i <= 1e3) break;
        i = nc.includes(i) ? i : si[e];
        break;
      case "cursorWidth":
        i = Math.floor(i);
      case "lineHeight":
      case "tabStopWidth":
        if (i < 1) throw new Error(`${e} cannot be less than 1, value: ${i}`);
        break;
      case "minimumContrastRatio":
        i = Math.max(1, Math.min(21, Math.round(i * 10) / 10));
        break;
      case "scrollback":
        if (i = Math.min(i, 4294967295), i < 0) throw new Error(`${e} cannot be less than 0, value: ${i}`);
        break;
      case "fastScrollSensitivity":
      case "scrollSensitivity":
        if (i <= 0) throw new Error(`${e} cannot be less than or equal to 0, value: ${i}`);
        break;
      case "rows":
      case "cols":
        if (!i && i !== 0) throw new Error(`${e} must be numeric, value: ${i}`);
        break;
      case "windowsPty":
        i = i ?? {};
        break;
    }
    return i;
  }
};
function sc(s15) {
  return s15 === "block" || s15 === "underline" || s15 === "bar";
}
function oi(s15, t = 5) {
  if (typeof s15 != "object") return s15;
  let e = Array.isArray(s15) ? [] : {};
  for (let i in s15) e[i] = t <= 1 ? s15[i] : s15[i] && oi(s15[i], t - 1);
  return e;
}
var ul = Object.freeze({ insertMode: false });
var hl = Object.freeze({ applicationCursorKeys: false, applicationKeypad: false, bracketedPasteMode: false, cursorBlink: void 0, cursorStyle: void 0, origin: false, reverseWraparound: false, sendFocus: false, synchronizedOutput: false, wraparound: true });
var li = class extends D {
  constructor(e, i, r) {
    super();
    this._bufferService = e;
    this._logService = i;
    this._optionsService = r;
    this.isCursorInitialized = false;
    this.isCursorHidden = false;
    this._onData = this._register(new v());
    this.onData = this._onData.event;
    this._onUserInput = this._register(new v());
    this.onUserInput = this._onUserInput.event;
    this._onBinary = this._register(new v());
    this.onBinary = this._onBinary.event;
    this._onRequestScrollToBottom = this._register(new v());
    this.onRequestScrollToBottom = this._onRequestScrollToBottom.event;
    this.modes = oi(ul), this.decPrivateModes = oi(hl);
  }
  reset() {
    this.modes = oi(ul), this.decPrivateModes = oi(hl);
  }
  triggerDataEvent(e, i = false) {
    if (this._optionsService.rawOptions.disableStdin) return;
    let r = this._bufferService.buffer;
    i && this._optionsService.rawOptions.scrollOnUserInput && r.ybase !== r.ydisp && this._onRequestScrollToBottom.fire(), i && this._onUserInput.fire(), this._logService.debug(`sending data "${e}"`), this._logService.trace("sending data (codes)", () => e.split("").map((n) => n.charCodeAt(0))), this._onData.fire(e);
  }
  triggerBinaryEvent(e) {
    this._optionsService.rawOptions.disableStdin || (this._logService.debug(`sending binary "${e}"`), this._logService.trace("sending binary (codes)", () => e.split("").map((i) => i.charCodeAt(0))), this._onBinary.fire(e));
  }
};
li = M([S(0, F), S(1, nr), S(2, H)], li);
var dl = { NONE: { events: 0, restrict: () => false }, X10: { events: 1, restrict: (s15) => s15.button === 4 || s15.action !== 1 ? false : (s15.ctrl = false, s15.alt = false, s15.shift = false, true) }, VT200: { events: 19, restrict: (s15) => s15.action !== 32 }, DRAG: { events: 23, restrict: (s15) => !(s15.action === 32 && s15.button === 3) }, ANY: { events: 31, restrict: (s15) => true } };
function Ms(s15, t) {
  let e = (s15.ctrl ? 16 : 0) | (s15.shift ? 4 : 0) | (s15.alt ? 8 : 0);
  return s15.button === 4 ? (e |= 64, e |= s15.action) : (e |= s15.button & 3, s15.button & 4 && (e |= 64), s15.button & 8 && (e |= 128), s15.action === 32 ? e |= 32 : s15.action === 0 && !t && (e |= 3)), e;
}
var Ps = String.fromCharCode;
var fl = { DEFAULT: (s15) => {
  let t = [Ms(s15, false) + 32, s15.col + 32, s15.row + 32];
  return t[0] > 255 || t[1] > 255 || t[2] > 255 ? "" : `\x1B[M${Ps(t[0])}${Ps(t[1])}${Ps(t[2])}`;
}, SGR: (s15) => {
  let t = s15.action === 0 && s15.button !== 4 ? "m" : "M";
  return `\x1B[<${Ms(s15, true)};${s15.col};${s15.row}${t}`;
}, SGR_PIXELS: (s15) => {
  let t = s15.action === 0 && s15.button !== 4 ? "m" : "M";
  return `\x1B[<${Ms(s15, true)};${s15.x};${s15.y}${t}`;
} };
var ai = class extends D {
  constructor(e, i, r) {
    super();
    this._bufferService = e;
    this._coreService = i;
    this._optionsService = r;
    this._protocols = {};
    this._encodings = {};
    this._activeProtocol = "";
    this._activeEncoding = "";
    this._lastEvent = null;
    this._wheelPartialScroll = 0;
    this._onProtocolChange = this._register(new v());
    this.onProtocolChange = this._onProtocolChange.event;
    for (let n of Object.keys(dl)) this.addProtocol(n, dl[n]);
    for (let n of Object.keys(fl)) this.addEncoding(n, fl[n]);
    this.reset();
  }
  addProtocol(e, i) {
    this._protocols[e] = i;
  }
  addEncoding(e, i) {
    this._encodings[e] = i;
  }
  get activeProtocol() {
    return this._activeProtocol;
  }
  get areMouseEventsActive() {
    return this._protocols[this._activeProtocol].events !== 0;
  }
  set activeProtocol(e) {
    if (!this._protocols[e]) throw new Error(`unknown protocol "${e}"`);
    this._activeProtocol = e, this._onProtocolChange.fire(this._protocols[e].events);
  }
  get activeEncoding() {
    return this._activeEncoding;
  }
  set activeEncoding(e) {
    if (!this._encodings[e]) throw new Error(`unknown encoding "${e}"`);
    this._activeEncoding = e;
  }
  reset() {
    this.activeProtocol = "NONE", this.activeEncoding = "DEFAULT", this._lastEvent = null, this._wheelPartialScroll = 0;
  }
  consumeWheelEvent(e, i, r) {
    if (e.deltaY === 0 || e.shiftKey || i === void 0 || r === void 0) return 0;
    let n = i / r, o2 = this._applyScrollModifier(e.deltaY, e);
    return e.deltaMode === WheelEvent.DOM_DELTA_PIXEL ? (o2 /= n + 0, Math.abs(e.deltaY) < 50 && (o2 *= 0.3), this._wheelPartialScroll += o2, o2 = Math.floor(Math.abs(this._wheelPartialScroll)) * (this._wheelPartialScroll > 0 ? 1 : -1), this._wheelPartialScroll %= 1) : e.deltaMode === WheelEvent.DOM_DELTA_PAGE && (o2 *= this._bufferService.rows), o2;
  }
  _applyScrollModifier(e, i) {
    return i.altKey || i.ctrlKey || i.shiftKey ? e * this._optionsService.rawOptions.fastScrollSensitivity * this._optionsService.rawOptions.scrollSensitivity : e * this._optionsService.rawOptions.scrollSensitivity;
  }
  triggerMouseEvent(e) {
    if (e.col < 0 || e.col >= this._bufferService.cols || e.row < 0 || e.row >= this._bufferService.rows || e.button === 4 && e.action === 32 || e.button === 3 && e.action !== 32 || e.button !== 4 && (e.action === 2 || e.action === 3) || (e.col++, e.row++, e.action === 32 && this._lastEvent && this._equalEvents(this._lastEvent, e, this._activeEncoding === "SGR_PIXELS")) || !this._protocols[this._activeProtocol].restrict(e)) return false;
    let i = this._encodings[this._activeEncoding](e);
    return i && (this._activeEncoding === "DEFAULT" ? this._coreService.triggerBinaryEvent(i) : this._coreService.triggerDataEvent(i, true)), this._lastEvent = e, true;
  }
  explainEvents(e) {
    return { down: !!(e & 1), up: !!(e & 2), drag: !!(e & 4), move: !!(e & 8), wheel: !!(e & 16) };
  }
  _equalEvents(e, i, r) {
    if (r) {
      if (e.x !== i.x || e.y !== i.y) return false;
    } else if (e.col !== i.col || e.row !== i.row) return false;
    return !(e.button !== i.button || e.action !== i.action || e.ctrl !== i.ctrl || e.alt !== i.alt || e.shift !== i.shift);
  }
};
ai = M([S(0, F), S(1, ge), S(2, H)], ai);
var Os = [[768, 879], [1155, 1158], [1160, 1161], [1425, 1469], [1471, 1471], [1473, 1474], [1476, 1477], [1479, 1479], [1536, 1539], [1552, 1557], [1611, 1630], [1648, 1648], [1750, 1764], [1767, 1768], [1770, 1773], [1807, 1807], [1809, 1809], [1840, 1866], [1958, 1968], [2027, 2035], [2305, 2306], [2364, 2364], [2369, 2376], [2381, 2381], [2385, 2388], [2402, 2403], [2433, 2433], [2492, 2492], [2497, 2500], [2509, 2509], [2530, 2531], [2561, 2562], [2620, 2620], [2625, 2626], [2631, 2632], [2635, 2637], [2672, 2673], [2689, 2690], [2748, 2748], [2753, 2757], [2759, 2760], [2765, 2765], [2786, 2787], [2817, 2817], [2876, 2876], [2879, 2879], [2881, 2883], [2893, 2893], [2902, 2902], [2946, 2946], [3008, 3008], [3021, 3021], [3134, 3136], [3142, 3144], [3146, 3149], [3157, 3158], [3260, 3260], [3263, 3263], [3270, 3270], [3276, 3277], [3298, 3299], [3393, 3395], [3405, 3405], [3530, 3530], [3538, 3540], [3542, 3542], [3633, 3633], [3636, 3642], [3655, 3662], [3761, 3761], [3764, 3769], [3771, 3772], [3784, 3789], [3864, 3865], [3893, 3893], [3895, 3895], [3897, 3897], [3953, 3966], [3968, 3972], [3974, 3975], [3984, 3991], [3993, 4028], [4038, 4038], [4141, 4144], [4146, 4146], [4150, 4151], [4153, 4153], [4184, 4185], [4448, 4607], [4959, 4959], [5906, 5908], [5938, 5940], [5970, 5971], [6002, 6003], [6068, 6069], [6071, 6077], [6086, 6086], [6089, 6099], [6109, 6109], [6155, 6157], [6313, 6313], [6432, 6434], [6439, 6440], [6450, 6450], [6457, 6459], [6679, 6680], [6912, 6915], [6964, 6964], [6966, 6970], [6972, 6972], [6978, 6978], [7019, 7027], [7616, 7626], [7678, 7679], [8203, 8207], [8234, 8238], [8288, 8291], [8298, 8303], [8400, 8431], [12330, 12335], [12441, 12442], [43014, 43014], [43019, 43019], [43045, 43046], [64286, 64286], [65024, 65039], [65056, 65059], [65279, 65279], [65529, 65531]];
var ac = [[68097, 68099], [68101, 68102], [68108, 68111], [68152, 68154], [68159, 68159], [119143, 119145], [119155, 119170], [119173, 119179], [119210, 119213], [119362, 119364], [917505, 917505], [917536, 917631], [917760, 917999]];
var se;
function cc(s15, t) {
  let e = 0, i = t.length - 1, r;
  if (s15 < t[0][0] || s15 > t[i][1]) return false;
  for (; i >= e; ) if (r = e + i >> 1, s15 > t[r][1]) e = r + 1;
  else if (s15 < t[r][0]) i = r - 1;
  else return true;
  return false;
}
var fn = class {
  constructor() {
    this.version = "6";
    if (!se) {
      se = new Uint8Array(65536), se.fill(1), se[0] = 0, se.fill(0, 1, 32), se.fill(0, 127, 160), se.fill(2, 4352, 4448), se[9001] = 2, se[9002] = 2, se.fill(2, 11904, 42192), se[12351] = 1, se.fill(2, 44032, 55204), se.fill(2, 63744, 64256), se.fill(2, 65040, 65050), se.fill(2, 65072, 65136), se.fill(2, 65280, 65377), se.fill(2, 65504, 65511);
      for (let t = 0; t < Os.length; ++t) se.fill(0, Os[t][0], Os[t][1] + 1);
    }
  }
  wcwidth(t) {
    return t < 32 ? 0 : t < 127 ? 1 : t < 65536 ? se[t] : cc(t, ac) ? 0 : t >= 131072 && t <= 196605 || t >= 196608 && t <= 262141 ? 2 : 1;
  }
  charProperties(t, e) {
    let i = this.wcwidth(t), r = i === 0 && e !== 0;
    if (r) {
      let n = Ae.extractWidth(e);
      n === 0 ? r = false : n > i && (i = n);
    }
    return Ae.createPropertyValue(0, i, r);
  }
};
var Ae = class s13 {
  constructor() {
    this._providers = /* @__PURE__ */ Object.create(null);
    this._active = "";
    this._onChange = new v();
    this.onChange = this._onChange.event;
    let t = new fn();
    this.register(t), this._active = t.version, this._activeProvider = t;
  }
  static extractShouldJoin(t) {
    return (t & 1) !== 0;
  }
  static extractWidth(t) {
    return t >> 1 & 3;
  }
  static extractCharKind(t) {
    return t >> 3;
  }
  static createPropertyValue(t, e, i = false) {
    return (t & 16777215) << 3 | (e & 3) << 1 | (i ? 1 : 0);
  }
  dispose() {
    this._onChange.dispose();
  }
  get versions() {
    return Object.keys(this._providers);
  }
  get activeVersion() {
    return this._active;
  }
  set activeVersion(t) {
    if (!this._providers[t]) throw new Error(`unknown Unicode version "${t}"`);
    this._active = t, this._activeProvider = this._providers[t], this._onChange.fire(t);
  }
  register(t) {
    this._providers[t.version] = t;
  }
  wcwidth(t) {
    return this._activeProvider.wcwidth(t);
  }
  getStringCellWidth(t) {
    let e = 0, i = 0, r = t.length;
    for (let n = 0; n < r; ++n) {
      let o2 = t.charCodeAt(n);
      if (55296 <= o2 && o2 <= 56319) {
        if (++n >= r) return e + this.wcwidth(o2);
        let u = t.charCodeAt(n);
        56320 <= u && u <= 57343 ? o2 = (o2 - 55296) * 1024 + u - 56320 + 65536 : e += this.wcwidth(u);
      }
      let l = this.charProperties(o2, i), a = s13.extractWidth(l);
      s13.extractShouldJoin(l) && (a -= s13.extractWidth(i)), e += a, i = l;
    }
    return e;
  }
  charProperties(t, e) {
    return this._activeProvider.charProperties(t, e);
  }
};
var pn = class {
  constructor() {
    this.glevel = 0;
    this._charsets = [];
  }
  reset() {
    this.charset = void 0, this._charsets = [], this.glevel = 0;
  }
  setgLevel(t) {
    this.glevel = t, this.charset = this._charsets[t];
  }
  setgCharset(t, e) {
    this._charsets[t] = e, this.glevel === t && (this.charset = e);
  }
};
function Bs(s15) {
  let e = s15.buffer.lines.get(s15.buffer.ybase + s15.buffer.y - 1)?.get(s15.cols - 1), i = s15.buffer.lines.get(s15.buffer.ybase + s15.buffer.y);
  i && e && (i.isWrapped = e[3] !== 0 && e[3] !== 32);
}
var Vi = 2147483647;
var uc = 256;
var ci = class s14 {
  constructor(t = 32, e = 32) {
    this.maxLength = t;
    this.maxSubParamsLength = e;
    if (e > uc) throw new Error("maxSubParamsLength must not be greater than 256");
    this.params = new Int32Array(t), this.length = 0, this._subParams = new Int32Array(e), this._subParamsLength = 0, this._subParamsIdx = new Uint16Array(t), this._rejectDigits = false, this._rejectSubDigits = false, this._digitIsSub = false;
  }
  static fromArray(t) {
    let e = new s14();
    if (!t.length) return e;
    for (let i = Array.isArray(t[0]) ? 1 : 0; i < t.length; ++i) {
      let r = t[i];
      if (Array.isArray(r)) for (let n = 0; n < r.length; ++n) e.addSubParam(r[n]);
      else e.addParam(r);
    }
    return e;
  }
  clone() {
    let t = new s14(this.maxLength, this.maxSubParamsLength);
    return t.params.set(this.params), t.length = this.length, t._subParams.set(this._subParams), t._subParamsLength = this._subParamsLength, t._subParamsIdx.set(this._subParamsIdx), t._rejectDigits = this._rejectDigits, t._rejectSubDigits = this._rejectSubDigits, t._digitIsSub = this._digitIsSub, t;
  }
  toArray() {
    let t = [];
    for (let e = 0; e < this.length; ++e) {
      t.push(this.params[e]);
      let i = this._subParamsIdx[e] >> 8, r = this._subParamsIdx[e] & 255;
      r - i > 0 && t.push(Array.prototype.slice.call(this._subParams, i, r));
    }
    return t;
  }
  reset() {
    this.length = 0, this._subParamsLength = 0, this._rejectDigits = false, this._rejectSubDigits = false, this._digitIsSub = false;
  }
  addParam(t) {
    if (this._digitIsSub = false, this.length >= this.maxLength) {
      this._rejectDigits = true;
      return;
    }
    if (t < -1) throw new Error("values lesser than -1 are not allowed");
    this._subParamsIdx[this.length] = this._subParamsLength << 8 | this._subParamsLength, this.params[this.length++] = t > Vi ? Vi : t;
  }
  addSubParam(t) {
    if (this._digitIsSub = true, !!this.length) {
      if (this._rejectDigits || this._subParamsLength >= this.maxSubParamsLength) {
        this._rejectSubDigits = true;
        return;
      }
      if (t < -1) throw new Error("values lesser than -1 are not allowed");
      this._subParams[this._subParamsLength++] = t > Vi ? Vi : t, this._subParamsIdx[this.length - 1]++;
    }
  }
  hasSubParams(t) {
    return (this._subParamsIdx[t] & 255) - (this._subParamsIdx[t] >> 8) > 0;
  }
  getSubParams(t) {
    let e = this._subParamsIdx[t] >> 8, i = this._subParamsIdx[t] & 255;
    return i - e > 0 ? this._subParams.subarray(e, i) : null;
  }
  getSubParamsAll() {
    let t = {};
    for (let e = 0; e < this.length; ++e) {
      let i = this._subParamsIdx[e] >> 8, r = this._subParamsIdx[e] & 255;
      r - i > 0 && (t[e] = this._subParams.slice(i, r));
    }
    return t;
  }
  addDigit(t) {
    let e;
    if (this._rejectDigits || !(e = this._digitIsSub ? this._subParamsLength : this.length) || this._digitIsSub && this._rejectSubDigits) return;
    let i = this._digitIsSub ? this._subParams : this.params, r = i[e - 1];
    i[e - 1] = ~r ? Math.min(r * 10 + t, Vi) : t;
  }
};
var qi = [];
var mn = class {
  constructor() {
    this._state = 0;
    this._active = qi;
    this._id = -1;
    this._handlers = /* @__PURE__ */ Object.create(null);
    this._handlerFb = () => {
    };
    this._stack = { paused: false, loopPosition: 0, fallThrough: false };
  }
  registerHandler(t, e) {
    this._handlers[t] === void 0 && (this._handlers[t] = []);
    let i = this._handlers[t];
    return i.push(e), { dispose: () => {
      let r = i.indexOf(e);
      r !== -1 && i.splice(r, 1);
    } };
  }
  clearHandler(t) {
    this._handlers[t] && delete this._handlers[t];
  }
  setHandlerFallback(t) {
    this._handlerFb = t;
  }
  dispose() {
    this._handlers = /* @__PURE__ */ Object.create(null), this._handlerFb = () => {
    }, this._active = qi;
  }
  reset() {
    if (this._state === 2) for (let t = this._stack.paused ? this._stack.loopPosition - 1 : this._active.length - 1; t >= 0; --t) this._active[t].end(false);
    this._stack.paused = false, this._active = qi, this._id = -1, this._state = 0;
  }
  _start() {
    if (this._active = this._handlers[this._id] || qi, !this._active.length) this._handlerFb(this._id, "START");
    else for (let t = this._active.length - 1; t >= 0; t--) this._active[t].start();
  }
  _put(t, e, i) {
    if (!this._active.length) this._handlerFb(this._id, "PUT", It(t, e, i));
    else for (let r = this._active.length - 1; r >= 0; r--) this._active[r].put(t, e, i);
  }
  start() {
    this.reset(), this._state = 1;
  }
  put(t, e, i) {
    if (this._state !== 3) {
      if (this._state === 1) for (; e < i; ) {
        let r = t[e++];
        if (r === 59) {
          this._state = 2, this._start();
          break;
        }
        if (r < 48 || 57 < r) {
          this._state = 3;
          return;
        }
        this._id === -1 && (this._id = 0), this._id = this._id * 10 + r - 48;
      }
      this._state === 2 && i - e > 0 && this._put(t, e, i);
    }
  }
  end(t, e = true) {
    if (this._state !== 0) {
      if (this._state !== 3) if (this._state === 1 && this._start(), !this._active.length) this._handlerFb(this._id, "END", t);
      else {
        let i = false, r = this._active.length - 1, n = false;
        if (this._stack.paused && (r = this._stack.loopPosition - 1, i = e, n = this._stack.fallThrough, this._stack.paused = false), !n && i === false) {
          for (; r >= 0 && (i = this._active[r].end(t), i !== true); r--) if (i instanceof Promise) return this._stack.paused = true, this._stack.loopPosition = r, this._stack.fallThrough = false, i;
          r--;
        }
        for (; r >= 0; r--) if (i = this._active[r].end(false), i instanceof Promise) return this._stack.paused = true, this._stack.loopPosition = r, this._stack.fallThrough = true, i;
      }
      this._active = qi, this._id = -1, this._state = 0;
    }
  }
};
var pe = class {
  constructor(t) {
    this._handler = t;
    this._data = "";
    this._hitLimit = false;
  }
  start() {
    this._data = "", this._hitLimit = false;
  }
  put(t, e, i) {
    this._hitLimit || (this._data += It(t, e, i), this._data.length > 1e7 && (this._data = "", this._hitLimit = true));
  }
  end(t) {
    let e = false;
    if (this._hitLimit) e = false;
    else if (t && (e = this._handler(this._data), e instanceof Promise)) return e.then((i) => (this._data = "", this._hitLimit = false, i));
    return this._data = "", this._hitLimit = false, e;
  }
};
var Yi = [];
var _n = class {
  constructor() {
    this._handlers = /* @__PURE__ */ Object.create(null);
    this._active = Yi;
    this._ident = 0;
    this._handlerFb = () => {
    };
    this._stack = { paused: false, loopPosition: 0, fallThrough: false };
  }
  dispose() {
    this._handlers = /* @__PURE__ */ Object.create(null), this._handlerFb = () => {
    }, this._active = Yi;
  }
  registerHandler(t, e) {
    this._handlers[t] === void 0 && (this._handlers[t] = []);
    let i = this._handlers[t];
    return i.push(e), { dispose: () => {
      let r = i.indexOf(e);
      r !== -1 && i.splice(r, 1);
    } };
  }
  clearHandler(t) {
    this._handlers[t] && delete this._handlers[t];
  }
  setHandlerFallback(t) {
    this._handlerFb = t;
  }
  reset() {
    if (this._active.length) for (let t = this._stack.paused ? this._stack.loopPosition - 1 : this._active.length - 1; t >= 0; --t) this._active[t].unhook(false);
    this._stack.paused = false, this._active = Yi, this._ident = 0;
  }
  hook(t, e) {
    if (this.reset(), this._ident = t, this._active = this._handlers[t] || Yi, !this._active.length) this._handlerFb(this._ident, "HOOK", e);
    else for (let i = this._active.length - 1; i >= 0; i--) this._active[i].hook(e);
  }
  put(t, e, i) {
    if (!this._active.length) this._handlerFb(this._ident, "PUT", It(t, e, i));
    else for (let r = this._active.length - 1; r >= 0; r--) this._active[r].put(t, e, i);
  }
  unhook(t, e = true) {
    if (!this._active.length) this._handlerFb(this._ident, "UNHOOK", t);
    else {
      let i = false, r = this._active.length - 1, n = false;
      if (this._stack.paused && (r = this._stack.loopPosition - 1, i = e, n = this._stack.fallThrough, this._stack.paused = false), !n && i === false) {
        for (; r >= 0 && (i = this._active[r].unhook(t), i !== true); r--) if (i instanceof Promise) return this._stack.paused = true, this._stack.loopPosition = r, this._stack.fallThrough = false, i;
        r--;
      }
      for (; r >= 0; r--) if (i = this._active[r].unhook(false), i instanceof Promise) return this._stack.paused = true, this._stack.loopPosition = r, this._stack.fallThrough = true, i;
    }
    this._active = Yi, this._ident = 0;
  }
};
var ji = new ci();
ji.addParam(0);
var Xi = class {
  constructor(t) {
    this._handler = t;
    this._data = "";
    this._params = ji;
    this._hitLimit = false;
  }
  hook(t) {
    this._params = t.length > 1 || t.params[0] ? t.clone() : ji, this._data = "", this._hitLimit = false;
  }
  put(t, e, i) {
    this._hitLimit || (this._data += It(t, e, i), this._data.length > 1e7 && (this._data = "", this._hitLimit = true));
  }
  unhook(t) {
    let e = false;
    if (this._hitLimit) e = false;
    else if (t && (e = this._handler(this._data, this._params), e instanceof Promise)) return e.then((i) => (this._params = ji, this._data = "", this._hitLimit = false, i));
    return this._params = ji, this._data = "", this._hitLimit = false, e;
  }
};
var Fs = class {
  constructor(t) {
    this.table = new Uint8Array(t);
  }
  setDefault(t, e) {
    this.table.fill(t << 4 | e);
  }
  add(t, e, i, r) {
    this.table[e << 8 | t] = i << 4 | r;
  }
  addMany(t, e, i, r) {
    for (let n = 0; n < t.length; n++) this.table[e << 8 | t[n]] = i << 4 | r;
  }
};
var ke = 160;
var hc = (function() {
  let s15 = new Fs(4095), e = Array.apply(null, Array(256)).map((a, u) => u), i = (a, u) => e.slice(a, u), r = i(32, 127), n = i(0, 24);
  n.push(25), n.push.apply(n, i(28, 32));
  let o2 = i(0, 14), l;
  s15.setDefault(1, 0), s15.addMany(r, 0, 2, 0);
  for (l in o2) s15.addMany([24, 26, 153, 154], l, 3, 0), s15.addMany(i(128, 144), l, 3, 0), s15.addMany(i(144, 152), l, 3, 0), s15.add(156, l, 0, 0), s15.add(27, l, 11, 1), s15.add(157, l, 4, 8), s15.addMany([152, 158, 159], l, 0, 7), s15.add(155, l, 11, 3), s15.add(144, l, 11, 9);
  return s15.addMany(n, 0, 3, 0), s15.addMany(n, 1, 3, 1), s15.add(127, 1, 0, 1), s15.addMany(n, 8, 0, 8), s15.addMany(n, 3, 3, 3), s15.add(127, 3, 0, 3), s15.addMany(n, 4, 3, 4), s15.add(127, 4, 0, 4), s15.addMany(n, 6, 3, 6), s15.addMany(n, 5, 3, 5), s15.add(127, 5, 0, 5), s15.addMany(n, 2, 3, 2), s15.add(127, 2, 0, 2), s15.add(93, 1, 4, 8), s15.addMany(r, 8, 5, 8), s15.add(127, 8, 5, 8), s15.addMany([156, 27, 24, 26, 7], 8, 6, 0), s15.addMany(i(28, 32), 8, 0, 8), s15.addMany([88, 94, 95], 1, 0, 7), s15.addMany(r, 7, 0, 7), s15.addMany(n, 7, 0, 7), s15.add(156, 7, 0, 0), s15.add(127, 7, 0, 7), s15.add(91, 1, 11, 3), s15.addMany(i(64, 127), 3, 7, 0), s15.addMany(i(48, 60), 3, 8, 4), s15.addMany([60, 61, 62, 63], 3, 9, 4), s15.addMany(i(48, 60), 4, 8, 4), s15.addMany(i(64, 127), 4, 7, 0), s15.addMany([60, 61, 62, 63], 4, 0, 6), s15.addMany(i(32, 64), 6, 0, 6), s15.add(127, 6, 0, 6), s15.addMany(i(64, 127), 6, 0, 0), s15.addMany(i(32, 48), 3, 9, 5), s15.addMany(i(32, 48), 5, 9, 5), s15.addMany(i(48, 64), 5, 0, 6), s15.addMany(i(64, 127), 5, 7, 0), s15.addMany(i(32, 48), 4, 9, 5), s15.addMany(i(32, 48), 1, 9, 2), s15.addMany(i(32, 48), 2, 9, 2), s15.addMany(i(48, 127), 2, 10, 0), s15.addMany(i(48, 80), 1, 10, 0), s15.addMany(i(81, 88), 1, 10, 0), s15.addMany([89, 90, 92], 1, 10, 0), s15.addMany(i(96, 127), 1, 10, 0), s15.add(80, 1, 11, 9), s15.addMany(n, 9, 0, 9), s15.add(127, 9, 0, 9), s15.addMany(i(28, 32), 9, 0, 9), s15.addMany(i(32, 48), 9, 9, 12), s15.addMany(i(48, 60), 9, 8, 10), s15.addMany([60, 61, 62, 63], 9, 9, 10), s15.addMany(n, 11, 0, 11), s15.addMany(i(32, 128), 11, 0, 11), s15.addMany(i(28, 32), 11, 0, 11), s15.addMany(n, 10, 0, 10), s15.add(127, 10, 0, 10), s15.addMany(i(28, 32), 10, 0, 10), s15.addMany(i(48, 60), 10, 8, 10), s15.addMany([60, 61, 62, 63], 10, 0, 11), s15.addMany(i(32, 48), 10, 9, 12), s15.addMany(n, 12, 0, 12), s15.add(127, 12, 0, 12), s15.addMany(i(28, 32), 12, 0, 12), s15.addMany(i(32, 48), 12, 9, 12), s15.addMany(i(48, 64), 12, 0, 11), s15.addMany(i(64, 127), 12, 12, 13), s15.addMany(i(64, 127), 10, 12, 13), s15.addMany(i(64, 127), 9, 12, 13), s15.addMany(n, 13, 13, 13), s15.addMany(r, 13, 13, 13), s15.add(127, 13, 0, 13), s15.addMany([27, 156, 24, 26], 13, 14, 0), s15.add(ke, 0, 2, 0), s15.add(ke, 8, 5, 8), s15.add(ke, 6, 0, 6), s15.add(ke, 11, 0, 11), s15.add(ke, 13, 13, 13), s15;
})();
var bn = class extends D {
  constructor(e = hc) {
    super();
    this._transitions = e;
    this._parseStack = { state: 0, handlers: [], handlerPos: 0, transition: 0, chunkPos: 0 };
    this.initialState = 0, this.currentState = this.initialState, this._params = new ci(), this._params.addParam(0), this._collect = 0, this.precedingJoinState = 0, this._printHandlerFb = (i, r, n) => {
    }, this._executeHandlerFb = (i) => {
    }, this._csiHandlerFb = (i, r) => {
    }, this._escHandlerFb = (i) => {
    }, this._errorHandlerFb = (i) => i, this._printHandler = this._printHandlerFb, this._executeHandlers = /* @__PURE__ */ Object.create(null), this._csiHandlers = /* @__PURE__ */ Object.create(null), this._escHandlers = /* @__PURE__ */ Object.create(null), this._register(C(() => {
      this._csiHandlers = /* @__PURE__ */ Object.create(null), this._executeHandlers = /* @__PURE__ */ Object.create(null), this._escHandlers = /* @__PURE__ */ Object.create(null);
    })), this._oscParser = this._register(new mn()), this._dcsParser = this._register(new _n()), this._errorHandler = this._errorHandlerFb, this.registerEscHandler({ final: "\\" }, () => true);
  }
  _identifier(e, i = [64, 126]) {
    let r = 0;
    if (e.prefix) {
      if (e.prefix.length > 1) throw new Error("only one byte as prefix supported");
      if (r = e.prefix.charCodeAt(0), r && 60 > r || r > 63) throw new Error("prefix must be in range 0x3c .. 0x3f");
    }
    if (e.intermediates) {
      if (e.intermediates.length > 2) throw new Error("only two bytes as intermediates are supported");
      for (let o2 = 0; o2 < e.intermediates.length; ++o2) {
        let l = e.intermediates.charCodeAt(o2);
        if (32 > l || l > 47) throw new Error("intermediate must be in range 0x20 .. 0x2f");
        r <<= 8, r |= l;
      }
    }
    if (e.final.length !== 1) throw new Error("final must be a single byte");
    let n = e.final.charCodeAt(0);
    if (i[0] > n || n > i[1]) throw new Error(`final must be in range ${i[0]} .. ${i[1]}`);
    return r <<= 8, r |= n, r;
  }
  identToString(e) {
    let i = [];
    for (; e; ) i.push(String.fromCharCode(e & 255)), e >>= 8;
    return i.reverse().join("");
  }
  setPrintHandler(e) {
    this._printHandler = e;
  }
  clearPrintHandler() {
    this._printHandler = this._printHandlerFb;
  }
  registerEscHandler(e, i) {
    let r = this._identifier(e, [48, 126]);
    this._escHandlers[r] === void 0 && (this._escHandlers[r] = []);
    let n = this._escHandlers[r];
    return n.push(i), { dispose: () => {
      let o2 = n.indexOf(i);
      o2 !== -1 && n.splice(o2, 1);
    } };
  }
  clearEscHandler(e) {
    this._escHandlers[this._identifier(e, [48, 126])] && delete this._escHandlers[this._identifier(e, [48, 126])];
  }
  setEscHandlerFallback(e) {
    this._escHandlerFb = e;
  }
  setExecuteHandler(e, i) {
    this._executeHandlers[e.charCodeAt(0)] = i;
  }
  clearExecuteHandler(e) {
    this._executeHandlers[e.charCodeAt(0)] && delete this._executeHandlers[e.charCodeAt(0)];
  }
  setExecuteHandlerFallback(e) {
    this._executeHandlerFb = e;
  }
  registerCsiHandler(e, i) {
    let r = this._identifier(e);
    this._csiHandlers[r] === void 0 && (this._csiHandlers[r] = []);
    let n = this._csiHandlers[r];
    return n.push(i), { dispose: () => {
      let o2 = n.indexOf(i);
      o2 !== -1 && n.splice(o2, 1);
    } };
  }
  clearCsiHandler(e) {
    this._csiHandlers[this._identifier(e)] && delete this._csiHandlers[this._identifier(e)];
  }
  setCsiHandlerFallback(e) {
    this._csiHandlerFb = e;
  }
  registerDcsHandler(e, i) {
    return this._dcsParser.registerHandler(this._identifier(e), i);
  }
  clearDcsHandler(e) {
    this._dcsParser.clearHandler(this._identifier(e));
  }
  setDcsHandlerFallback(e) {
    this._dcsParser.setHandlerFallback(e);
  }
  registerOscHandler(e, i) {
    return this._oscParser.registerHandler(e, i);
  }
  clearOscHandler(e) {
    this._oscParser.clearHandler(e);
  }
  setOscHandlerFallback(e) {
    this._oscParser.setHandlerFallback(e);
  }
  setErrorHandler(e) {
    this._errorHandler = e;
  }
  clearErrorHandler() {
    this._errorHandler = this._errorHandlerFb;
  }
  reset() {
    this.currentState = this.initialState, this._oscParser.reset(), this._dcsParser.reset(), this._params.reset(), this._params.addParam(0), this._collect = 0, this.precedingJoinState = 0, this._parseStack.state !== 0 && (this._parseStack.state = 2, this._parseStack.handlers = []);
  }
  _preserveStack(e, i, r, n, o2) {
    this._parseStack.state = e, this._parseStack.handlers = i, this._parseStack.handlerPos = r, this._parseStack.transition = n, this._parseStack.chunkPos = o2;
  }
  parse(e, i, r) {
    let n = 0, o2 = 0, l = 0, a;
    if (this._parseStack.state) if (this._parseStack.state === 2) this._parseStack.state = 0, l = this._parseStack.chunkPos + 1;
    else {
      if (r === void 0 || this._parseStack.state === 1) throw this._parseStack.state = 1, new Error("improper continuation due to previous async handler, giving up parsing");
      let u = this._parseStack.handlers, h3 = this._parseStack.handlerPos - 1;
      switch (this._parseStack.state) {
        case 3:
          if (r === false && h3 > -1) {
            for (; h3 >= 0 && (a = u[h3](this._params), a !== true); h3--) if (a instanceof Promise) return this._parseStack.handlerPos = h3, a;
          }
          this._parseStack.handlers = [];
          break;
        case 4:
          if (r === false && h3 > -1) {
            for (; h3 >= 0 && (a = u[h3](), a !== true); h3--) if (a instanceof Promise) return this._parseStack.handlerPos = h3, a;
          }
          this._parseStack.handlers = [];
          break;
        case 6:
          if (n = e[this._parseStack.chunkPos], a = this._dcsParser.unhook(n !== 24 && n !== 26, r), a) return a;
          n === 27 && (this._parseStack.transition |= 1), this._params.reset(), this._params.addParam(0), this._collect = 0;
          break;
        case 5:
          if (n = e[this._parseStack.chunkPos], a = this._oscParser.end(n !== 24 && n !== 26, r), a) return a;
          n === 27 && (this._parseStack.transition |= 1), this._params.reset(), this._params.addParam(0), this._collect = 0;
          break;
      }
      this._parseStack.state = 0, l = this._parseStack.chunkPos + 1, this.precedingJoinState = 0, this.currentState = this._parseStack.transition & 15;
    }
    for (let u = l; u < i; ++u) {
      switch (n = e[u], o2 = this._transitions.table[this.currentState << 8 | (n < 160 ? n : ke)], o2 >> 4) {
        case 2:
          for (let m = u + 1; ; ++m) {
            if (m >= i || (n = e[m]) < 32 || n > 126 && n < ke) {
              this._printHandler(e, u, m), u = m - 1;
              break;
            }
            if (++m >= i || (n = e[m]) < 32 || n > 126 && n < ke) {
              this._printHandler(e, u, m), u = m - 1;
              break;
            }
            if (++m >= i || (n = e[m]) < 32 || n > 126 && n < ke) {
              this._printHandler(e, u, m), u = m - 1;
              break;
            }
            if (++m >= i || (n = e[m]) < 32 || n > 126 && n < ke) {
              this._printHandler(e, u, m), u = m - 1;
              break;
            }
          }
          break;
        case 3:
          this._executeHandlers[n] ? this._executeHandlers[n]() : this._executeHandlerFb(n), this.precedingJoinState = 0;
          break;
        case 0:
          break;
        case 1:
          if (this._errorHandler({ position: u, code: n, currentState: this.currentState, collect: this._collect, params: this._params, abort: false }).abort) return;
          break;
        case 7:
          let c = this._csiHandlers[this._collect << 8 | n], d = c ? c.length - 1 : -1;
          for (; d >= 0 && (a = c[d](this._params), a !== true); d--) if (a instanceof Promise) return this._preserveStack(3, c, d, o2, u), a;
          d < 0 && this._csiHandlerFb(this._collect << 8 | n, this._params), this.precedingJoinState = 0;
          break;
        case 8:
          do
            switch (n) {
              case 59:
                this._params.addParam(0);
                break;
              case 58:
                this._params.addSubParam(-1);
                break;
              default:
                this._params.addDigit(n - 48);
            }
          while (++u < i && (n = e[u]) > 47 && n < 60);
          u--;
          break;
        case 9:
          this._collect <<= 8, this._collect |= n;
          break;
        case 10:
          let _2 = this._escHandlers[this._collect << 8 | n], p = _2 ? _2.length - 1 : -1;
          for (; p >= 0 && (a = _2[p](), a !== true); p--) if (a instanceof Promise) return this._preserveStack(4, _2, p, o2, u), a;
          p < 0 && this._escHandlerFb(this._collect << 8 | n), this.precedingJoinState = 0;
          break;
        case 11:
          this._params.reset(), this._params.addParam(0), this._collect = 0;
          break;
        case 12:
          this._dcsParser.hook(this._collect << 8 | n, this._params);
          break;
        case 13:
          for (let m = u + 1; ; ++m) if (m >= i || (n = e[m]) === 24 || n === 26 || n === 27 || n > 127 && n < ke) {
            this._dcsParser.put(e, u, m), u = m - 1;
            break;
          }
          break;
        case 14:
          if (a = this._dcsParser.unhook(n !== 24 && n !== 26), a) return this._preserveStack(6, [], 0, o2, u), a;
          n === 27 && (o2 |= 1), this._params.reset(), this._params.addParam(0), this._collect = 0, this.precedingJoinState = 0;
          break;
        case 4:
          this._oscParser.start();
          break;
        case 5:
          for (let m = u + 1; ; m++) if (m >= i || (n = e[m]) < 32 || n > 127 && n < ke) {
            this._oscParser.put(e, u, m), u = m - 1;
            break;
          }
          break;
        case 6:
          if (a = this._oscParser.end(n !== 24 && n !== 26), a) return this._preserveStack(5, [], 0, o2, u), a;
          n === 27 && (o2 |= 1), this._params.reset(), this._params.addParam(0), this._collect = 0, this.precedingJoinState = 0;
          break;
      }
      this.currentState = o2 & 15;
    }
  }
};
var dc = /^([\da-f])\/([\da-f])\/([\da-f])$|^([\da-f]{2})\/([\da-f]{2})\/([\da-f]{2})$|^([\da-f]{3})\/([\da-f]{3})\/([\da-f]{3})$|^([\da-f]{4})\/([\da-f]{4})\/([\da-f]{4})$/;
var fc = /^[\da-f]+$/;
function Ws(s15) {
  if (!s15) return;
  let t = s15.toLowerCase();
  if (t.indexOf("rgb:") === 0) {
    t = t.slice(4);
    let e = dc.exec(t);
    if (e) {
      let i = e[1] ? 15 : e[4] ? 255 : e[7] ? 4095 : 65535;
      return [Math.round(parseInt(e[1] || e[4] || e[7] || e[10], 16) / i * 255), Math.round(parseInt(e[2] || e[5] || e[8] || e[11], 16) / i * 255), Math.round(parseInt(e[3] || e[6] || e[9] || e[12], 16) / i * 255)];
    }
  } else if (t.indexOf("#") === 0 && (t = t.slice(1), fc.exec(t) && [3, 6, 9, 12].includes(t.length))) {
    let e = t.length / 3, i = [0, 0, 0];
    for (let r = 0; r < 3; ++r) {
      let n = parseInt(t.slice(e * r, e * r + e), 16);
      i[r] = e === 1 ? n << 4 : e === 2 ? n : e === 3 ? n >> 4 : n >> 8;
    }
    return i;
  }
}
function Hs(s15, t) {
  let e = s15.toString(16), i = e.length < 2 ? "0" + e : e;
  switch (t) {
    case 4:
      return e[0];
    case 8:
      return i;
    case 12:
      return (i + i).slice(0, 3);
    default:
      return i + i;
  }
}
function ml(s15, t = 16) {
  let [e, i, r] = s15;
  return `rgb:${Hs(e, t)}/${Hs(i, t)}/${Hs(r, t)}`;
}
var mc = { "(": 0, ")": 1, "*": 2, "+": 3, "-": 1, ".": 2 };
var ut = 131072;
var _l = 10;
function bl(s15, t) {
  if (s15 > 24) return t.setWinLines || false;
  switch (s15) {
    case 1:
      return !!t.restoreWin;
    case 2:
      return !!t.minimizeWin;
    case 3:
      return !!t.setWinPosition;
    case 4:
      return !!t.setWinSizePixels;
    case 5:
      return !!t.raiseWin;
    case 6:
      return !!t.lowerWin;
    case 7:
      return !!t.refreshWin;
    case 8:
      return !!t.setWinSizeChars;
    case 9:
      return !!t.maximizeWin;
    case 10:
      return !!t.fullscreenWin;
    case 11:
      return !!t.getWinState;
    case 13:
      return !!t.getWinPosition;
    case 14:
      return !!t.getWinSizePixels;
    case 15:
      return !!t.getScreenSizePixels;
    case 16:
      return !!t.getCellSizePixels;
    case 18:
      return !!t.getWinSizeChars;
    case 19:
      return !!t.getScreenSizeChars;
    case 20:
      return !!t.getIconTitle;
    case 21:
      return !!t.getWinTitle;
    case 22:
      return !!t.pushTitle;
    case 23:
      return !!t.popTitle;
    case 24:
      return !!t.setWinLines;
  }
  return false;
}
var vl = 5e3;
var gl = 0;
var vn = class extends D {
  constructor(e, i, r, n, o2, l, a, u, h3 = new bn()) {
    super();
    this._bufferService = e;
    this._charsetService = i;
    this._coreService = r;
    this._logService = n;
    this._optionsService = o2;
    this._oscLinkService = l;
    this._coreMouseService = a;
    this._unicodeService = u;
    this._parser = h3;
    this._parseBuffer = new Uint32Array(4096);
    this._stringDecoder = new er();
    this._utf8Decoder = new tr();
    this._windowTitle = "";
    this._iconName = "";
    this._windowTitleStack = [];
    this._iconNameStack = [];
    this._curAttrData = X.clone();
    this._eraseAttrDataInternal = X.clone();
    this._onRequestBell = this._register(new v());
    this.onRequestBell = this._onRequestBell.event;
    this._onRequestRefreshRows = this._register(new v());
    this.onRequestRefreshRows = this._onRequestRefreshRows.event;
    this._onRequestReset = this._register(new v());
    this.onRequestReset = this._onRequestReset.event;
    this._onRequestSendFocus = this._register(new v());
    this.onRequestSendFocus = this._onRequestSendFocus.event;
    this._onRequestSyncScrollBar = this._register(new v());
    this.onRequestSyncScrollBar = this._onRequestSyncScrollBar.event;
    this._onRequestWindowsOptionsReport = this._register(new v());
    this.onRequestWindowsOptionsReport = this._onRequestWindowsOptionsReport.event;
    this._onA11yChar = this._register(new v());
    this.onA11yChar = this._onA11yChar.event;
    this._onA11yTab = this._register(new v());
    this.onA11yTab = this._onA11yTab.event;
    this._onCursorMove = this._register(new v());
    this.onCursorMove = this._onCursorMove.event;
    this._onLineFeed = this._register(new v());
    this.onLineFeed = this._onLineFeed.event;
    this._onScroll = this._register(new v());
    this.onScroll = this._onScroll.event;
    this._onTitleChange = this._register(new v());
    this.onTitleChange = this._onTitleChange.event;
    this._onColor = this._register(new v());
    this.onColor = this._onColor.event;
    this._parseStack = { paused: false, cursorStartX: 0, cursorStartY: 0, decodedLength: 0, position: 0 };
    this._specialColors = [256, 257, 258];
    this._register(this._parser), this._dirtyRowTracker = new Zi(this._bufferService), this._activeBuffer = this._bufferService.buffer, this._register(this._bufferService.buffers.onBufferActivate((c) => this._activeBuffer = c.activeBuffer)), this._parser.setCsiHandlerFallback((c, d) => {
      this._logService.debug("Unknown CSI code: ", { identifier: this._parser.identToString(c), params: d.toArray() });
    }), this._parser.setEscHandlerFallback((c) => {
      this._logService.debug("Unknown ESC code: ", { identifier: this._parser.identToString(c) });
    }), this._parser.setExecuteHandlerFallback((c) => {
      this._logService.debug("Unknown EXECUTE code: ", { code: c });
    }), this._parser.setOscHandlerFallback((c, d, _2) => {
      this._logService.debug("Unknown OSC code: ", { identifier: c, action: d, data: _2 });
    }), this._parser.setDcsHandlerFallback((c, d, _2) => {
      d === "HOOK" && (_2 = _2.toArray()), this._logService.debug("Unknown DCS code: ", { identifier: this._parser.identToString(c), action: d, payload: _2 });
    }), this._parser.setPrintHandler((c, d, _2) => this.print(c, d, _2)), this._parser.registerCsiHandler({ final: "@" }, (c) => this.insertChars(c)), this._parser.registerCsiHandler({ intermediates: " ", final: "@" }, (c) => this.scrollLeft(c)), this._parser.registerCsiHandler({ final: "A" }, (c) => this.cursorUp(c)), this._parser.registerCsiHandler({ intermediates: " ", final: "A" }, (c) => this.scrollRight(c)), this._parser.registerCsiHandler({ final: "B" }, (c) => this.cursorDown(c)), this._parser.registerCsiHandler({ final: "C" }, (c) => this.cursorForward(c)), this._parser.registerCsiHandler({ final: "D" }, (c) => this.cursorBackward(c)), this._parser.registerCsiHandler({ final: "E" }, (c) => this.cursorNextLine(c)), this._parser.registerCsiHandler({ final: "F" }, (c) => this.cursorPrecedingLine(c)), this._parser.registerCsiHandler({ final: "G" }, (c) => this.cursorCharAbsolute(c)), this._parser.registerCsiHandler({ final: "H" }, (c) => this.cursorPosition(c)), this._parser.registerCsiHandler({ final: "I" }, (c) => this.cursorForwardTab(c)), this._parser.registerCsiHandler({ final: "J" }, (c) => this.eraseInDisplay(c, false)), this._parser.registerCsiHandler({ prefix: "?", final: "J" }, (c) => this.eraseInDisplay(c, true)), this._parser.registerCsiHandler({ final: "K" }, (c) => this.eraseInLine(c, false)), this._parser.registerCsiHandler({ prefix: "?", final: "K" }, (c) => this.eraseInLine(c, true)), this._parser.registerCsiHandler({ final: "L" }, (c) => this.insertLines(c)), this._parser.registerCsiHandler({ final: "M" }, (c) => this.deleteLines(c)), this._parser.registerCsiHandler({ final: "P" }, (c) => this.deleteChars(c)), this._parser.registerCsiHandler({ final: "S" }, (c) => this.scrollUp(c)), this._parser.registerCsiHandler({ final: "T" }, (c) => this.scrollDown(c)), this._parser.registerCsiHandler({ final: "X" }, (c) => this.eraseChars(c)), this._parser.registerCsiHandler({ final: "Z" }, (c) => this.cursorBackwardTab(c)), this._parser.registerCsiHandler({ final: "`" }, (c) => this.charPosAbsolute(c)), this._parser.registerCsiHandler({ final: "a" }, (c) => this.hPositionRelative(c)), this._parser.registerCsiHandler({ final: "b" }, (c) => this.repeatPrecedingCharacter(c)), this._parser.registerCsiHandler({ final: "c" }, (c) => this.sendDeviceAttributesPrimary(c)), this._parser.registerCsiHandler({ prefix: ">", final: "c" }, (c) => this.sendDeviceAttributesSecondary(c)), this._parser.registerCsiHandler({ final: "d" }, (c) => this.linePosAbsolute(c)), this._parser.registerCsiHandler({ final: "e" }, (c) => this.vPositionRelative(c)), this._parser.registerCsiHandler({ final: "f" }, (c) => this.hVPosition(c)), this._parser.registerCsiHandler({ final: "g" }, (c) => this.tabClear(c)), this._parser.registerCsiHandler({ final: "h" }, (c) => this.setMode(c)), this._parser.registerCsiHandler({ prefix: "?", final: "h" }, (c) => this.setModePrivate(c)), this._parser.registerCsiHandler({ final: "l" }, (c) => this.resetMode(c)), this._parser.registerCsiHandler({ prefix: "?", final: "l" }, (c) => this.resetModePrivate(c)), this._parser.registerCsiHandler({ final: "m" }, (c) => this.charAttributes(c)), this._parser.registerCsiHandler({ final: "n" }, (c) => this.deviceStatus(c)), this._parser.registerCsiHandler({ prefix: "?", final: "n" }, (c) => this.deviceStatusPrivate(c)), this._parser.registerCsiHandler({ intermediates: "!", final: "p" }, (c) => this.softReset(c)), this._parser.registerCsiHandler({ intermediates: " ", final: "q" }, (c) => this.setCursorStyle(c)), this._parser.registerCsiHandler({ final: "r" }, (c) => this.setScrollRegion(c)), this._parser.registerCsiHandler({ final: "s" }, (c) => this.saveCursor(c)), this._parser.registerCsiHandler({ final: "t" }, (c) => this.windowOptions(c)), this._parser.registerCsiHandler({ final: "u" }, (c) => this.restoreCursor(c)), this._parser.registerCsiHandler({ intermediates: "'", final: "}" }, (c) => this.insertColumns(c)), this._parser.registerCsiHandler({ intermediates: "'", final: "~" }, (c) => this.deleteColumns(c)), this._parser.registerCsiHandler({ intermediates: '"', final: "q" }, (c) => this.selectProtected(c)), this._parser.registerCsiHandler({ intermediates: "$", final: "p" }, (c) => this.requestMode(c, true)), this._parser.registerCsiHandler({ prefix: "?", intermediates: "$", final: "p" }, (c) => this.requestMode(c, false)), this._parser.setExecuteHandler(b.BEL, () => this.bell()), this._parser.setExecuteHandler(b.LF, () => this.lineFeed()), this._parser.setExecuteHandler(b.VT, () => this.lineFeed()), this._parser.setExecuteHandler(b.FF, () => this.lineFeed()), this._parser.setExecuteHandler(b.CR, () => this.carriageReturn()), this._parser.setExecuteHandler(b.BS, () => this.backspace()), this._parser.setExecuteHandler(b.HT, () => this.tab()), this._parser.setExecuteHandler(b.SO, () => this.shiftOut()), this._parser.setExecuteHandler(b.SI, () => this.shiftIn()), this._parser.setExecuteHandler(Ai.IND, () => this.index()), this._parser.setExecuteHandler(Ai.NEL, () => this.nextLine()), this._parser.setExecuteHandler(Ai.HTS, () => this.tabSet()), this._parser.registerOscHandler(0, new pe((c) => (this.setTitle(c), this.setIconName(c), true))), this._parser.registerOscHandler(1, new pe((c) => this.setIconName(c))), this._parser.registerOscHandler(2, new pe((c) => this.setTitle(c))), this._parser.registerOscHandler(4, new pe((c) => this.setOrReportIndexedColor(c))), this._parser.registerOscHandler(8, new pe((c) => this.setHyperlink(c))), this._parser.registerOscHandler(10, new pe((c) => this.setOrReportFgColor(c))), this._parser.registerOscHandler(11, new pe((c) => this.setOrReportBgColor(c))), this._parser.registerOscHandler(12, new pe((c) => this.setOrReportCursorColor(c))), this._parser.registerOscHandler(104, new pe((c) => this.restoreIndexedColor(c))), this._parser.registerOscHandler(110, new pe((c) => this.restoreFgColor(c))), this._parser.registerOscHandler(111, new pe((c) => this.restoreBgColor(c))), this._parser.registerOscHandler(112, new pe((c) => this.restoreCursorColor(c))), this._parser.registerEscHandler({ final: "7" }, () => this.saveCursor()), this._parser.registerEscHandler({ final: "8" }, () => this.restoreCursor()), this._parser.registerEscHandler({ final: "D" }, () => this.index()), this._parser.registerEscHandler({ final: "E" }, () => this.nextLine()), this._parser.registerEscHandler({ final: "H" }, () => this.tabSet()), this._parser.registerEscHandler({ final: "M" }, () => this.reverseIndex()), this._parser.registerEscHandler({ final: "=" }, () => this.keypadApplicationMode()), this._parser.registerEscHandler({ final: ">" }, () => this.keypadNumericMode()), this._parser.registerEscHandler({ final: "c" }, () => this.fullReset()), this._parser.registerEscHandler({ final: "n" }, () => this.setgLevel(2)), this._parser.registerEscHandler({ final: "o" }, () => this.setgLevel(3)), this._parser.registerEscHandler({ final: "|" }, () => this.setgLevel(3)), this._parser.registerEscHandler({ final: "}" }, () => this.setgLevel(2)), this._parser.registerEscHandler({ final: "~" }, () => this.setgLevel(1)), this._parser.registerEscHandler({ intermediates: "%", final: "@" }, () => this.selectDefaultCharset()), this._parser.registerEscHandler({ intermediates: "%", final: "G" }, () => this.selectDefaultCharset());
    for (let c in ne) this._parser.registerEscHandler({ intermediates: "(", final: c }, () => this.selectCharset("(" + c)), this._parser.registerEscHandler({ intermediates: ")", final: c }, () => this.selectCharset(")" + c)), this._parser.registerEscHandler({ intermediates: "*", final: c }, () => this.selectCharset("*" + c)), this._parser.registerEscHandler({ intermediates: "+", final: c }, () => this.selectCharset("+" + c)), this._parser.registerEscHandler({ intermediates: "-", final: c }, () => this.selectCharset("-" + c)), this._parser.registerEscHandler({ intermediates: ".", final: c }, () => this.selectCharset("." + c)), this._parser.registerEscHandler({ intermediates: "/", final: c }, () => this.selectCharset("/" + c));
    this._parser.registerEscHandler({ intermediates: "#", final: "8" }, () => this.screenAlignmentPattern()), this._parser.setErrorHandler((c) => (this._logService.error("Parsing error: ", c), c)), this._parser.registerDcsHandler({ intermediates: "$", final: "q" }, new Xi((c, d) => this.requestStatusString(c, d)));
  }
  getAttrData() {
    return this._curAttrData;
  }
  _preserveStack(e, i, r, n) {
    this._parseStack.paused = true, this._parseStack.cursorStartX = e, this._parseStack.cursorStartY = i, this._parseStack.decodedLength = r, this._parseStack.position = n;
  }
  _logSlowResolvingAsync(e) {
    this._logService.logLevel <= 3 && Promise.race([e, new Promise((i, r) => setTimeout(() => r("#SLOW_TIMEOUT"), vl))]).catch((i) => {
      if (i !== "#SLOW_TIMEOUT") throw i;
      console.warn(`async parser handler taking longer than ${vl} ms`);
    });
  }
  _getCurrentLinkId() {
    return this._curAttrData.extended.urlId;
  }
  parse(e, i) {
    let r, n = this._activeBuffer.x, o2 = this._activeBuffer.y, l = 0, a = this._parseStack.paused;
    if (a) {
      if (r = this._parser.parse(this._parseBuffer, this._parseStack.decodedLength, i)) return this._logSlowResolvingAsync(r), r;
      n = this._parseStack.cursorStartX, o2 = this._parseStack.cursorStartY, this._parseStack.paused = false, e.length > ut && (l = this._parseStack.position + ut);
    }
    if (this._logService.logLevel <= 1 && this._logService.debug(`parsing data ${typeof e == "string" ? ` "${e}"` : ` "${Array.prototype.map.call(e, (c) => String.fromCharCode(c)).join("")}"`}`), this._logService.logLevel === 0 && this._logService.trace("parsing data (codes)", typeof e == "string" ? e.split("").map((c) => c.charCodeAt(0)) : e), this._parseBuffer.length < e.length && this._parseBuffer.length < ut && (this._parseBuffer = new Uint32Array(Math.min(e.length, ut))), a || this._dirtyRowTracker.clearRange(), e.length > ut) for (let c = l; c < e.length; c += ut) {
      let d = c + ut < e.length ? c + ut : e.length, _2 = typeof e == "string" ? this._stringDecoder.decode(e.substring(c, d), this._parseBuffer) : this._utf8Decoder.decode(e.subarray(c, d), this._parseBuffer);
      if (r = this._parser.parse(this._parseBuffer, _2)) return this._preserveStack(n, o2, _2, c), this._logSlowResolvingAsync(r), r;
    }
    else if (!a) {
      let c = typeof e == "string" ? this._stringDecoder.decode(e, this._parseBuffer) : this._utf8Decoder.decode(e, this._parseBuffer);
      if (r = this._parser.parse(this._parseBuffer, c)) return this._preserveStack(n, o2, c, 0), this._logSlowResolvingAsync(r), r;
    }
    (this._activeBuffer.x !== n || this._activeBuffer.y !== o2) && this._onCursorMove.fire();
    let u = this._dirtyRowTracker.end + (this._bufferService.buffer.ybase - this._bufferService.buffer.ydisp), h3 = this._dirtyRowTracker.start + (this._bufferService.buffer.ybase - this._bufferService.buffer.ydisp);
    h3 < this._bufferService.rows && this._onRequestRefreshRows.fire({ start: Math.min(h3, this._bufferService.rows - 1), end: Math.min(u, this._bufferService.rows - 1) });
  }
  print(e, i, r) {
    let n, o2, l = this._charsetService.charset, a = this._optionsService.rawOptions.screenReaderMode, u = this._bufferService.cols, h3 = this._coreService.decPrivateModes.wraparound, c = this._coreService.modes.insertMode, d = this._curAttrData, _2 = this._activeBuffer.lines.get(this._activeBuffer.ybase + this._activeBuffer.y);
    this._dirtyRowTracker.markDirty(this._activeBuffer.y), this._activeBuffer.x && r - i > 0 && _2.getWidth(this._activeBuffer.x - 1) === 2 && _2.setCellFromCodepoint(this._activeBuffer.x - 1, 0, 1, d);
    let p = this._parser.precedingJoinState;
    for (let m = i; m < r; ++m) {
      if (n = e[m], n < 127 && l) {
        let O = l[String.fromCharCode(n)];
        O && (n = O.charCodeAt(0));
      }
      let f = this._unicodeService.charProperties(n, p);
      o2 = Ae.extractWidth(f);
      let A = Ae.extractShouldJoin(f), R = A ? Ae.extractWidth(p) : 0;
      if (p = f, a && this._onA11yChar.fire(Ce(n)), this._getCurrentLinkId() && this._oscLinkService.addLineToLink(this._getCurrentLinkId(), this._activeBuffer.ybase + this._activeBuffer.y), this._activeBuffer.x + o2 - R > u) {
        if (h3) {
          let O = _2, I = this._activeBuffer.x - R;
          for (this._activeBuffer.x = R, this._activeBuffer.y++, this._activeBuffer.y === this._activeBuffer.scrollBottom + 1 ? (this._activeBuffer.y--, this._bufferService.scroll(this._eraseAttrData(), true)) : (this._activeBuffer.y >= this._bufferService.rows && (this._activeBuffer.y = this._bufferService.rows - 1), this._activeBuffer.lines.get(this._activeBuffer.ybase + this._activeBuffer.y).isWrapped = true), _2 = this._activeBuffer.lines.get(this._activeBuffer.ybase + this._activeBuffer.y), R > 0 && _2 instanceof Ze && _2.copyCellsFrom(O, I, 0, R, false); I < u; ) O.setCellFromCodepoint(I++, 0, 1, d);
        } else if (this._activeBuffer.x = u - 1, o2 === 2) continue;
      }
      if (A && this._activeBuffer.x) {
        let O = _2.getWidth(this._activeBuffer.x - 1) ? 1 : 2;
        _2.addCodepointToCell(this._activeBuffer.x - O, n, o2);
        for (let I = o2 - R; --I >= 0; ) _2.setCellFromCodepoint(this._activeBuffer.x++, 0, 0, d);
        continue;
      }
      if (c && (_2.insertCells(this._activeBuffer.x, o2 - R, this._activeBuffer.getNullCell(d)), _2.getWidth(u - 1) === 2 && _2.setCellFromCodepoint(u - 1, 0, 1, d)), _2.setCellFromCodepoint(this._activeBuffer.x++, n, o2, d), o2 > 0) for (; --o2; ) _2.setCellFromCodepoint(this._activeBuffer.x++, 0, 0, d);
    }
    this._parser.precedingJoinState = p, this._activeBuffer.x < u && r - i > 0 && _2.getWidth(this._activeBuffer.x) === 0 && !_2.hasContent(this._activeBuffer.x) && _2.setCellFromCodepoint(this._activeBuffer.x, 0, 1, d), this._dirtyRowTracker.markDirty(this._activeBuffer.y);
  }
  registerCsiHandler(e, i) {
    return e.final === "t" && !e.prefix && !e.intermediates ? this._parser.registerCsiHandler(e, (r) => bl(r.params[0], this._optionsService.rawOptions.windowOptions) ? i(r) : true) : this._parser.registerCsiHandler(e, i);
  }
  registerDcsHandler(e, i) {
    return this._parser.registerDcsHandler(e, new Xi(i));
  }
  registerEscHandler(e, i) {
    return this._parser.registerEscHandler(e, i);
  }
  registerOscHandler(e, i) {
    return this._parser.registerOscHandler(e, new pe(i));
  }
  bell() {
    return this._onRequestBell.fire(), true;
  }
  lineFeed() {
    return this._dirtyRowTracker.markDirty(this._activeBuffer.y), this._optionsService.rawOptions.convertEol && (this._activeBuffer.x = 0), this._activeBuffer.y++, this._activeBuffer.y === this._activeBuffer.scrollBottom + 1 ? (this._activeBuffer.y--, this._bufferService.scroll(this._eraseAttrData())) : this._activeBuffer.y >= this._bufferService.rows ? this._activeBuffer.y = this._bufferService.rows - 1 : this._activeBuffer.lines.get(this._activeBuffer.ybase + this._activeBuffer.y).isWrapped = false, this._activeBuffer.x >= this._bufferService.cols && this._activeBuffer.x--, this._dirtyRowTracker.markDirty(this._activeBuffer.y), this._onLineFeed.fire(), true;
  }
  carriageReturn() {
    return this._activeBuffer.x = 0, true;
  }
  backspace() {
    if (!this._coreService.decPrivateModes.reverseWraparound) return this._restrictCursor(), this._activeBuffer.x > 0 && this._activeBuffer.x--, true;
    if (this._restrictCursor(this._bufferService.cols), this._activeBuffer.x > 0) this._activeBuffer.x--;
    else if (this._activeBuffer.x === 0 && this._activeBuffer.y > this._activeBuffer.scrollTop && this._activeBuffer.y <= this._activeBuffer.scrollBottom && this._activeBuffer.lines.get(this._activeBuffer.ybase + this._activeBuffer.y)?.isWrapped) {
      this._activeBuffer.lines.get(this._activeBuffer.ybase + this._activeBuffer.y).isWrapped = false, this._activeBuffer.y--, this._activeBuffer.x = this._bufferService.cols - 1;
      let e = this._activeBuffer.lines.get(this._activeBuffer.ybase + this._activeBuffer.y);
      e.hasWidth(this._activeBuffer.x) && !e.hasContent(this._activeBuffer.x) && this._activeBuffer.x--;
    }
    return this._restrictCursor(), true;
  }
  tab() {
    if (this._activeBuffer.x >= this._bufferService.cols) return true;
    let e = this._activeBuffer.x;
    return this._activeBuffer.x = this._activeBuffer.nextStop(), this._optionsService.rawOptions.screenReaderMode && this._onA11yTab.fire(this._activeBuffer.x - e), true;
  }
  shiftOut() {
    return this._charsetService.setgLevel(1), true;
  }
  shiftIn() {
    return this._charsetService.setgLevel(0), true;
  }
  _restrictCursor(e = this._bufferService.cols - 1) {
    this._activeBuffer.x = Math.min(e, Math.max(0, this._activeBuffer.x)), this._activeBuffer.y = this._coreService.decPrivateModes.origin ? Math.min(this._activeBuffer.scrollBottom, Math.max(this._activeBuffer.scrollTop, this._activeBuffer.y)) : Math.min(this._bufferService.rows - 1, Math.max(0, this._activeBuffer.y)), this._dirtyRowTracker.markDirty(this._activeBuffer.y);
  }
  _setCursor(e, i) {
    this._dirtyRowTracker.markDirty(this._activeBuffer.y), this._coreService.decPrivateModes.origin ? (this._activeBuffer.x = e, this._activeBuffer.y = this._activeBuffer.scrollTop + i) : (this._activeBuffer.x = e, this._activeBuffer.y = i), this._restrictCursor(), this._dirtyRowTracker.markDirty(this._activeBuffer.y);
  }
  _moveCursor(e, i) {
    this._restrictCursor(), this._setCursor(this._activeBuffer.x + e, this._activeBuffer.y + i);
  }
  cursorUp(e) {
    let i = this._activeBuffer.y - this._activeBuffer.scrollTop;
    return i >= 0 ? this._moveCursor(0, -Math.min(i, e.params[0] || 1)) : this._moveCursor(0, -(e.params[0] || 1)), true;
  }
  cursorDown(e) {
    let i = this._activeBuffer.scrollBottom - this._activeBuffer.y;
    return i >= 0 ? this._moveCursor(0, Math.min(i, e.params[0] || 1)) : this._moveCursor(0, e.params[0] || 1), true;
  }
  cursorForward(e) {
    return this._moveCursor(e.params[0] || 1, 0), true;
  }
  cursorBackward(e) {
    return this._moveCursor(-(e.params[0] || 1), 0), true;
  }
  cursorNextLine(e) {
    return this.cursorDown(e), this._activeBuffer.x = 0, true;
  }
  cursorPrecedingLine(e) {
    return this.cursorUp(e), this._activeBuffer.x = 0, true;
  }
  cursorCharAbsolute(e) {
    return this._setCursor((e.params[0] || 1) - 1, this._activeBuffer.y), true;
  }
  cursorPosition(e) {
    return this._setCursor(e.length >= 2 ? (e.params[1] || 1) - 1 : 0, (e.params[0] || 1) - 1), true;
  }
  charPosAbsolute(e) {
    return this._setCursor((e.params[0] || 1) - 1, this._activeBuffer.y), true;
  }
  hPositionRelative(e) {
    return this._moveCursor(e.params[0] || 1, 0), true;
  }
  linePosAbsolute(e) {
    return this._setCursor(this._activeBuffer.x, (e.params[0] || 1) - 1), true;
  }
  vPositionRelative(e) {
    return this._moveCursor(0, e.params[0] || 1), true;
  }
  hVPosition(e) {
    return this.cursorPosition(e), true;
  }
  tabClear(e) {
    let i = e.params[0];
    return i === 0 ? delete this._activeBuffer.tabs[this._activeBuffer.x] : i === 3 && (this._activeBuffer.tabs = {}), true;
  }
  cursorForwardTab(e) {
    if (this._activeBuffer.x >= this._bufferService.cols) return true;
    let i = e.params[0] || 1;
    for (; i--; ) this._activeBuffer.x = this._activeBuffer.nextStop();
    return true;
  }
  cursorBackwardTab(e) {
    if (this._activeBuffer.x >= this._bufferService.cols) return true;
    let i = e.params[0] || 1;
    for (; i--; ) this._activeBuffer.x = this._activeBuffer.prevStop();
    return true;
  }
  selectProtected(e) {
    let i = e.params[0];
    return i === 1 && (this._curAttrData.bg |= 536870912), (i === 2 || i === 0) && (this._curAttrData.bg &= -536870913), true;
  }
  _eraseInBufferLine(e, i, r, n = false, o2 = false) {
    let l = this._activeBuffer.lines.get(this._activeBuffer.ybase + e);
    l.replaceCells(i, r, this._activeBuffer.getNullCell(this._eraseAttrData()), o2), n && (l.isWrapped = false);
  }
  _resetBufferLine(e, i = false) {
    let r = this._activeBuffer.lines.get(this._activeBuffer.ybase + e);
    r && (r.fill(this._activeBuffer.getNullCell(this._eraseAttrData()), i), this._bufferService.buffer.clearMarkers(this._activeBuffer.ybase + e), r.isWrapped = false);
  }
  eraseInDisplay(e, i = false) {
    this._restrictCursor(this._bufferService.cols);
    let r;
    switch (e.params[0]) {
      case 0:
        for (r = this._activeBuffer.y, this._dirtyRowTracker.markDirty(r), this._eraseInBufferLine(r++, this._activeBuffer.x, this._bufferService.cols, this._activeBuffer.x === 0, i); r < this._bufferService.rows; r++) this._resetBufferLine(r, i);
        this._dirtyRowTracker.markDirty(r);
        break;
      case 1:
        for (r = this._activeBuffer.y, this._dirtyRowTracker.markDirty(r), this._eraseInBufferLine(r, 0, this._activeBuffer.x + 1, true, i), this._activeBuffer.x + 1 >= this._bufferService.cols && (this._activeBuffer.lines.get(r + 1).isWrapped = false); r--; ) this._resetBufferLine(r, i);
        this._dirtyRowTracker.markDirty(0);
        break;
      case 2:
        if (this._optionsService.rawOptions.scrollOnEraseInDisplay) {
          for (r = this._bufferService.rows, this._dirtyRowTracker.markRangeDirty(0, r - 1); r-- && !this._activeBuffer.lines.get(this._activeBuffer.ybase + r)?.getTrimmedLength(); ) ;
          for (; r >= 0; r--) this._bufferService.scroll(this._eraseAttrData());
        } else {
          for (r = this._bufferService.rows, this._dirtyRowTracker.markDirty(r - 1); r--; ) this._resetBufferLine(r, i);
          this._dirtyRowTracker.markDirty(0);
        }
        break;
      case 3:
        let n = this._activeBuffer.lines.length - this._bufferService.rows;
        n > 0 && (this._activeBuffer.lines.trimStart(n), this._activeBuffer.ybase = Math.max(this._activeBuffer.ybase - n, 0), this._activeBuffer.ydisp = Math.max(this._activeBuffer.ydisp - n, 0), this._onScroll.fire(0));
        break;
    }
    return true;
  }
  eraseInLine(e, i = false) {
    switch (this._restrictCursor(this._bufferService.cols), e.params[0]) {
      case 0:
        this._eraseInBufferLine(this._activeBuffer.y, this._activeBuffer.x, this._bufferService.cols, this._activeBuffer.x === 0, i);
        break;
      case 1:
        this._eraseInBufferLine(this._activeBuffer.y, 0, this._activeBuffer.x + 1, false, i);
        break;
      case 2:
        this._eraseInBufferLine(this._activeBuffer.y, 0, this._bufferService.cols, true, i);
        break;
    }
    return this._dirtyRowTracker.markDirty(this._activeBuffer.y), true;
  }
  insertLines(e) {
    this._restrictCursor();
    let i = e.params[0] || 1;
    if (this._activeBuffer.y > this._activeBuffer.scrollBottom || this._activeBuffer.y < this._activeBuffer.scrollTop) return true;
    let r = this._activeBuffer.ybase + this._activeBuffer.y, n = this._bufferService.rows - 1 - this._activeBuffer.scrollBottom, o2 = this._bufferService.rows - 1 + this._activeBuffer.ybase - n + 1;
    for (; i--; ) this._activeBuffer.lines.splice(o2 - 1, 1), this._activeBuffer.lines.splice(r, 0, this._activeBuffer.getBlankLine(this._eraseAttrData()));
    return this._dirtyRowTracker.markRangeDirty(this._activeBuffer.y, this._activeBuffer.scrollBottom), this._activeBuffer.x = 0, true;
  }
  deleteLines(e) {
    this._restrictCursor();
    let i = e.params[0] || 1;
    if (this._activeBuffer.y > this._activeBuffer.scrollBottom || this._activeBuffer.y < this._activeBuffer.scrollTop) return true;
    let r = this._activeBuffer.ybase + this._activeBuffer.y, n;
    for (n = this._bufferService.rows - 1 - this._activeBuffer.scrollBottom, n = this._bufferService.rows - 1 + this._activeBuffer.ybase - n; i--; ) this._activeBuffer.lines.splice(r, 1), this._activeBuffer.lines.splice(n, 0, this._activeBuffer.getBlankLine(this._eraseAttrData()));
    return this._dirtyRowTracker.markRangeDirty(this._activeBuffer.y, this._activeBuffer.scrollBottom), this._activeBuffer.x = 0, true;
  }
  insertChars(e) {
    this._restrictCursor();
    let i = this._activeBuffer.lines.get(this._activeBuffer.ybase + this._activeBuffer.y);
    return i && (i.insertCells(this._activeBuffer.x, e.params[0] || 1, this._activeBuffer.getNullCell(this._eraseAttrData())), this._dirtyRowTracker.markDirty(this._activeBuffer.y)), true;
  }
  deleteChars(e) {
    this._restrictCursor();
    let i = this._activeBuffer.lines.get(this._activeBuffer.ybase + this._activeBuffer.y);
    return i && (i.deleteCells(this._activeBuffer.x, e.params[0] || 1, this._activeBuffer.getNullCell(this._eraseAttrData())), this._dirtyRowTracker.markDirty(this._activeBuffer.y)), true;
  }
  scrollUp(e) {
    let i = e.params[0] || 1;
    for (; i--; ) this._activeBuffer.lines.splice(this._activeBuffer.ybase + this._activeBuffer.scrollTop, 1), this._activeBuffer.lines.splice(this._activeBuffer.ybase + this._activeBuffer.scrollBottom, 0, this._activeBuffer.getBlankLine(this._eraseAttrData()));
    return this._dirtyRowTracker.markRangeDirty(this._activeBuffer.scrollTop, this._activeBuffer.scrollBottom), true;
  }
  scrollDown(e) {
    let i = e.params[0] || 1;
    for (; i--; ) this._activeBuffer.lines.splice(this._activeBuffer.ybase + this._activeBuffer.scrollBottom, 1), this._activeBuffer.lines.splice(this._activeBuffer.ybase + this._activeBuffer.scrollTop, 0, this._activeBuffer.getBlankLine(X));
    return this._dirtyRowTracker.markRangeDirty(this._activeBuffer.scrollTop, this._activeBuffer.scrollBottom), true;
  }
  scrollLeft(e) {
    if (this._activeBuffer.y > this._activeBuffer.scrollBottom || this._activeBuffer.y < this._activeBuffer.scrollTop) return true;
    let i = e.params[0] || 1;
    for (let r = this._activeBuffer.scrollTop; r <= this._activeBuffer.scrollBottom; ++r) {
      let n = this._activeBuffer.lines.get(this._activeBuffer.ybase + r);
      n.deleteCells(0, i, this._activeBuffer.getNullCell(this._eraseAttrData())), n.isWrapped = false;
    }
    return this._dirtyRowTracker.markRangeDirty(this._activeBuffer.scrollTop, this._activeBuffer.scrollBottom), true;
  }
  scrollRight(e) {
    if (this._activeBuffer.y > this._activeBuffer.scrollBottom || this._activeBuffer.y < this._activeBuffer.scrollTop) return true;
    let i = e.params[0] || 1;
    for (let r = this._activeBuffer.scrollTop; r <= this._activeBuffer.scrollBottom; ++r) {
      let n = this._activeBuffer.lines.get(this._activeBuffer.ybase + r);
      n.insertCells(0, i, this._activeBuffer.getNullCell(this._eraseAttrData())), n.isWrapped = false;
    }
    return this._dirtyRowTracker.markRangeDirty(this._activeBuffer.scrollTop, this._activeBuffer.scrollBottom), true;
  }
  insertColumns(e) {
    if (this._activeBuffer.y > this._activeBuffer.scrollBottom || this._activeBuffer.y < this._activeBuffer.scrollTop) return true;
    let i = e.params[0] || 1;
    for (let r = this._activeBuffer.scrollTop; r <= this._activeBuffer.scrollBottom; ++r) {
      let n = this._activeBuffer.lines.get(this._activeBuffer.ybase + r);
      n.insertCells(this._activeBuffer.x, i, this._activeBuffer.getNullCell(this._eraseAttrData())), n.isWrapped = false;
    }
    return this._dirtyRowTracker.markRangeDirty(this._activeBuffer.scrollTop, this._activeBuffer.scrollBottom), true;
  }
  deleteColumns(e) {
    if (this._activeBuffer.y > this._activeBuffer.scrollBottom || this._activeBuffer.y < this._activeBuffer.scrollTop) return true;
    let i = e.params[0] || 1;
    for (let r = this._activeBuffer.scrollTop; r <= this._activeBuffer.scrollBottom; ++r) {
      let n = this._activeBuffer.lines.get(this._activeBuffer.ybase + r);
      n.deleteCells(this._activeBuffer.x, i, this._activeBuffer.getNullCell(this._eraseAttrData())), n.isWrapped = false;
    }
    return this._dirtyRowTracker.markRangeDirty(this._activeBuffer.scrollTop, this._activeBuffer.scrollBottom), true;
  }
  eraseChars(e) {
    this._restrictCursor();
    let i = this._activeBuffer.lines.get(this._activeBuffer.ybase + this._activeBuffer.y);
    return i && (i.replaceCells(this._activeBuffer.x, this._activeBuffer.x + (e.params[0] || 1), this._activeBuffer.getNullCell(this._eraseAttrData())), this._dirtyRowTracker.markDirty(this._activeBuffer.y)), true;
  }
  repeatPrecedingCharacter(e) {
    let i = this._parser.precedingJoinState;
    if (!i) return true;
    let r = e.params[0] || 1, n = Ae.extractWidth(i), o2 = this._activeBuffer.x - n, a = this._activeBuffer.lines.get(this._activeBuffer.ybase + this._activeBuffer.y).getString(o2), u = new Uint32Array(a.length * r), h3 = 0;
    for (let d = 0; d < a.length; ) {
      let _2 = a.codePointAt(d) || 0;
      u[h3++] = _2, d += _2 > 65535 ? 2 : 1;
    }
    let c = h3;
    for (let d = 1; d < r; ++d) u.copyWithin(c, 0, h3), c += h3;
    return this.print(u, 0, c), true;
  }
  sendDeviceAttributesPrimary(e) {
    return e.params[0] > 0 || (this._is("xterm") || this._is("rxvt-unicode") || this._is("screen") ? this._coreService.triggerDataEvent(b.ESC + "[?1;2c") : this._is("linux") && this._coreService.triggerDataEvent(b.ESC + "[?6c")), true;
  }
  sendDeviceAttributesSecondary(e) {
    return e.params[0] > 0 || (this._is("xterm") ? this._coreService.triggerDataEvent(b.ESC + "[>0;276;0c") : this._is("rxvt-unicode") ? this._coreService.triggerDataEvent(b.ESC + "[>85;95;0c") : this._is("linux") ? this._coreService.triggerDataEvent(e.params[0] + "c") : this._is("screen") && this._coreService.triggerDataEvent(b.ESC + "[>83;40003;0c")), true;
  }
  _is(e) {
    return (this._optionsService.rawOptions.termName + "").indexOf(e) === 0;
  }
  setMode(e) {
    for (let i = 0; i < e.length; i++) switch (e.params[i]) {
      case 4:
        this._coreService.modes.insertMode = true;
        break;
      case 20:
        this._optionsService.options.convertEol = true;
        break;
    }
    return true;
  }
  setModePrivate(e) {
    for (let i = 0; i < e.length; i++) switch (e.params[i]) {
      case 1:
        this._coreService.decPrivateModes.applicationCursorKeys = true;
        break;
      case 2:
        this._charsetService.setgCharset(0, Je), this._charsetService.setgCharset(1, Je), this._charsetService.setgCharset(2, Je), this._charsetService.setgCharset(3, Je);
        break;
      case 3:
        this._optionsService.rawOptions.windowOptions.setWinLines && (this._bufferService.resize(132, this._bufferService.rows), this._onRequestReset.fire());
        break;
      case 6:
        this._coreService.decPrivateModes.origin = true, this._setCursor(0, 0);
        break;
      case 7:
        this._coreService.decPrivateModes.wraparound = true;
        break;
      case 12:
        this._optionsService.options.cursorBlink = true;
        break;
      case 45:
        this._coreService.decPrivateModes.reverseWraparound = true;
        break;
      case 66:
        this._logService.debug("Serial port requested application keypad."), this._coreService.decPrivateModes.applicationKeypad = true, this._onRequestSyncScrollBar.fire();
        break;
      case 9:
        this._coreMouseService.activeProtocol = "X10";
        break;
      case 1e3:
        this._coreMouseService.activeProtocol = "VT200";
        break;
      case 1002:
        this._coreMouseService.activeProtocol = "DRAG";
        break;
      case 1003:
        this._coreMouseService.activeProtocol = "ANY";
        break;
      case 1004:
        this._coreService.decPrivateModes.sendFocus = true, this._onRequestSendFocus.fire();
        break;
      case 1005:
        this._logService.debug("DECSET 1005 not supported (see #2507)");
        break;
      case 1006:
        this._coreMouseService.activeEncoding = "SGR";
        break;
      case 1015:
        this._logService.debug("DECSET 1015 not supported (see #2507)");
        break;
      case 1016:
        this._coreMouseService.activeEncoding = "SGR_PIXELS";
        break;
      case 25:
        this._coreService.isCursorHidden = false;
        break;
      case 1048:
        this.saveCursor();
        break;
      case 1049:
        this.saveCursor();
      case 47:
      case 1047:
        this._bufferService.buffers.activateAltBuffer(this._eraseAttrData()), this._coreService.isCursorInitialized = true, this._onRequestRefreshRows.fire(void 0), this._onRequestSyncScrollBar.fire();
        break;
      case 2004:
        this._coreService.decPrivateModes.bracketedPasteMode = true;
        break;
      case 2026:
        this._coreService.decPrivateModes.synchronizedOutput = true;
        break;
    }
    return true;
  }
  resetMode(e) {
    for (let i = 0; i < e.length; i++) switch (e.params[i]) {
      case 4:
        this._coreService.modes.insertMode = false;
        break;
      case 20:
        this._optionsService.options.convertEol = false;
        break;
    }
    return true;
  }
  resetModePrivate(e) {
    for (let i = 0; i < e.length; i++) switch (e.params[i]) {
      case 1:
        this._coreService.decPrivateModes.applicationCursorKeys = false;
        break;
      case 3:
        this._optionsService.rawOptions.windowOptions.setWinLines && (this._bufferService.resize(80, this._bufferService.rows), this._onRequestReset.fire());
        break;
      case 6:
        this._coreService.decPrivateModes.origin = false, this._setCursor(0, 0);
        break;
      case 7:
        this._coreService.decPrivateModes.wraparound = false;
        break;
      case 12:
        this._optionsService.options.cursorBlink = false;
        break;
      case 45:
        this._coreService.decPrivateModes.reverseWraparound = false;
        break;
      case 66:
        this._logService.debug("Switching back to normal keypad."), this._coreService.decPrivateModes.applicationKeypad = false, this._onRequestSyncScrollBar.fire();
        break;
      case 9:
      case 1e3:
      case 1002:
      case 1003:
        this._coreMouseService.activeProtocol = "NONE";
        break;
      case 1004:
        this._coreService.decPrivateModes.sendFocus = false;
        break;
      case 1005:
        this._logService.debug("DECRST 1005 not supported (see #2507)");
        break;
      case 1006:
        this._coreMouseService.activeEncoding = "DEFAULT";
        break;
      case 1015:
        this._logService.debug("DECRST 1015 not supported (see #2507)");
        break;
      case 1016:
        this._coreMouseService.activeEncoding = "DEFAULT";
        break;
      case 25:
        this._coreService.isCursorHidden = true;
        break;
      case 1048:
        this.restoreCursor();
        break;
      case 1049:
      case 47:
      case 1047:
        this._bufferService.buffers.activateNormalBuffer(), e.params[i] === 1049 && this.restoreCursor(), this._coreService.isCursorInitialized = true, this._onRequestRefreshRows.fire(void 0), this._onRequestSyncScrollBar.fire();
        break;
      case 2004:
        this._coreService.decPrivateModes.bracketedPasteMode = false;
        break;
      case 2026:
        this._coreService.decPrivateModes.synchronizedOutput = false, this._onRequestRefreshRows.fire(void 0);
        break;
    }
    return true;
  }
  requestMode(e, i) {
    let r;
    ((P) => (P[P.NOT_RECOGNIZED = 0] = "NOT_RECOGNIZED", P[P.SET = 1] = "SET", P[P.RESET = 2] = "RESET", P[P.PERMANENTLY_SET = 3] = "PERMANENTLY_SET", P[P.PERMANENTLY_RESET = 4] = "PERMANENTLY_RESET"))(r || (r = {}));
    let n = this._coreService.decPrivateModes, { activeProtocol: o2, activeEncoding: l } = this._coreMouseService, a = this._coreService, { buffers: u, cols: h3 } = this._bufferService, { active: c, alt: d } = u, _2 = this._optionsService.rawOptions, p = (A, R) => (a.triggerDataEvent(`${b.ESC}[${i ? "" : "?"}${A};${R}$y`), true), m = (A) => A ? 1 : 2, f = e.params[0];
    return i ? f === 2 ? p(f, 4) : f === 4 ? p(f, m(a.modes.insertMode)) : f === 12 ? p(f, 3) : f === 20 ? p(f, m(_2.convertEol)) : p(f, 0) : f === 1 ? p(f, m(n.applicationCursorKeys)) : f === 3 ? p(f, _2.windowOptions.setWinLines ? h3 === 80 ? 2 : h3 === 132 ? 1 : 0 : 0) : f === 6 ? p(f, m(n.origin)) : f === 7 ? p(f, m(n.wraparound)) : f === 8 ? p(f, 3) : f === 9 ? p(f, m(o2 === "X10")) : f === 12 ? p(f, m(_2.cursorBlink)) : f === 25 ? p(f, m(!a.isCursorHidden)) : f === 45 ? p(f, m(n.reverseWraparound)) : f === 66 ? p(f, m(n.applicationKeypad)) : f === 67 ? p(f, 4) : f === 1e3 ? p(f, m(o2 === "VT200")) : f === 1002 ? p(f, m(o2 === "DRAG")) : f === 1003 ? p(f, m(o2 === "ANY")) : f === 1004 ? p(f, m(n.sendFocus)) : f === 1005 ? p(f, 4) : f === 1006 ? p(f, m(l === "SGR")) : f === 1015 ? p(f, 4) : f === 1016 ? p(f, m(l === "SGR_PIXELS")) : f === 1048 ? p(f, 1) : f === 47 || f === 1047 || f === 1049 ? p(f, m(c === d)) : f === 2004 ? p(f, m(n.bracketedPasteMode)) : f === 2026 ? p(f, m(n.synchronizedOutput)) : p(f, 0);
  }
  _updateAttrColor(e, i, r, n, o2) {
    return i === 2 ? (e |= 50331648, e &= -16777216, e |= De.fromColorRGB([r, n, o2])) : i === 5 && (e &= -50331904, e |= 33554432 | r & 255), e;
  }
  _extractColor(e, i, r) {
    let n = [0, 0, -1, 0, 0, 0], o2 = 0, l = 0;
    do {
      if (n[l + o2] = e.params[i + l], e.hasSubParams(i + l)) {
        let a = e.getSubParams(i + l), u = 0;
        do
          n[1] === 5 && (o2 = 1), n[l + u + 1 + o2] = a[u];
        while (++u < a.length && u + l + 1 + o2 < n.length);
        break;
      }
      if (n[1] === 5 && l + o2 >= 2 || n[1] === 2 && l + o2 >= 5) break;
      n[1] && (o2 = 1);
    } while (++l + i < e.length && l + o2 < n.length);
    for (let a = 2; a < n.length; ++a) n[a] === -1 && (n[a] = 0);
    switch (n[0]) {
      case 38:
        r.fg = this._updateAttrColor(r.fg, n[1], n[3], n[4], n[5]);
        break;
      case 48:
        r.bg = this._updateAttrColor(r.bg, n[1], n[3], n[4], n[5]);
        break;
      case 58:
        r.extended = r.extended.clone(), r.extended.underlineColor = this._updateAttrColor(r.extended.underlineColor, n[1], n[3], n[4], n[5]);
    }
    return l;
  }
  _processUnderline(e, i) {
    i.extended = i.extended.clone(), (!~e || e > 5) && (e = 1), i.extended.underlineStyle = e, i.fg |= 268435456, e === 0 && (i.fg &= -268435457), i.updateExtended();
  }
  _processSGR0(e) {
    e.fg = X.fg, e.bg = X.bg, e.extended = e.extended.clone(), e.extended.underlineStyle = 0, e.extended.underlineColor &= -67108864, e.updateExtended();
  }
  charAttributes(e) {
    if (e.length === 1 && e.params[0] === 0) return this._processSGR0(this._curAttrData), true;
    let i = e.length, r, n = this._curAttrData;
    for (let o2 = 0; o2 < i; o2++) r = e.params[o2], r >= 30 && r <= 37 ? (n.fg &= -50331904, n.fg |= 16777216 | r - 30) : r >= 40 && r <= 47 ? (n.bg &= -50331904, n.bg |= 16777216 | r - 40) : r >= 90 && r <= 97 ? (n.fg &= -50331904, n.fg |= 16777216 | r - 90 | 8) : r >= 100 && r <= 107 ? (n.bg &= -50331904, n.bg |= 16777216 | r - 100 | 8) : r === 0 ? this._processSGR0(n) : r === 1 ? n.fg |= 134217728 : r === 3 ? n.bg |= 67108864 : r === 4 ? (n.fg |= 268435456, this._processUnderline(e.hasSubParams(o2) ? e.getSubParams(o2)[0] : 1, n)) : r === 5 ? n.fg |= 536870912 : r === 7 ? n.fg |= 67108864 : r === 8 ? n.fg |= 1073741824 : r === 9 ? n.fg |= 2147483648 : r === 2 ? n.bg |= 134217728 : r === 21 ? this._processUnderline(2, n) : r === 22 ? (n.fg &= -134217729, n.bg &= -134217729) : r === 23 ? n.bg &= -67108865 : r === 24 ? (n.fg &= -268435457, this._processUnderline(0, n)) : r === 25 ? n.fg &= -536870913 : r === 27 ? n.fg &= -67108865 : r === 28 ? n.fg &= -1073741825 : r === 29 ? n.fg &= 2147483647 : r === 39 ? (n.fg &= -67108864, n.fg |= X.fg & 16777215) : r === 49 ? (n.bg &= -67108864, n.bg |= X.bg & 16777215) : r === 38 || r === 48 || r === 58 ? o2 += this._extractColor(e, o2, n) : r === 53 ? n.bg |= 1073741824 : r === 55 ? n.bg &= -1073741825 : r === 59 ? (n.extended = n.extended.clone(), n.extended.underlineColor = -1, n.updateExtended()) : r === 100 ? (n.fg &= -67108864, n.fg |= X.fg & 16777215, n.bg &= -67108864, n.bg |= X.bg & 16777215) : this._logService.debug("Unknown SGR attribute: %d.", r);
    return true;
  }
  deviceStatus(e) {
    switch (e.params[0]) {
      case 5:
        this._coreService.triggerDataEvent(`${b.ESC}[0n`);
        break;
      case 6:
        let i = this._activeBuffer.y + 1, r = this._activeBuffer.x + 1;
        this._coreService.triggerDataEvent(`${b.ESC}[${i};${r}R`);
        break;
    }
    return true;
  }
  deviceStatusPrivate(e) {
    switch (e.params[0]) {
      case 6:
        let i = this._activeBuffer.y + 1, r = this._activeBuffer.x + 1;
        this._coreService.triggerDataEvent(`${b.ESC}[?${i};${r}R`);
        break;
      case 15:
        break;
      case 25:
        break;
      case 26:
        break;
      case 53:
        break;
    }
    return true;
  }
  softReset(e) {
    return this._coreService.isCursorHidden = false, this._onRequestSyncScrollBar.fire(), this._activeBuffer.scrollTop = 0, this._activeBuffer.scrollBottom = this._bufferService.rows - 1, this._curAttrData = X.clone(), this._coreService.reset(), this._charsetService.reset(), this._activeBuffer.savedX = 0, this._activeBuffer.savedY = this._activeBuffer.ybase, this._activeBuffer.savedCurAttrData.fg = this._curAttrData.fg, this._activeBuffer.savedCurAttrData.bg = this._curAttrData.bg, this._activeBuffer.savedCharset = this._charsetService.charset, this._coreService.decPrivateModes.origin = false, true;
  }
  setCursorStyle(e) {
    let i = e.length === 0 ? 1 : e.params[0];
    if (i === 0) this._coreService.decPrivateModes.cursorStyle = void 0, this._coreService.decPrivateModes.cursorBlink = void 0;
    else {
      switch (i) {
        case 1:
        case 2:
          this._coreService.decPrivateModes.cursorStyle = "block";
          break;
        case 3:
        case 4:
          this._coreService.decPrivateModes.cursorStyle = "underline";
          break;
        case 5:
        case 6:
          this._coreService.decPrivateModes.cursorStyle = "bar";
          break;
      }
      let r = i % 2 === 1;
      this._coreService.decPrivateModes.cursorBlink = r;
    }
    return true;
  }
  setScrollRegion(e) {
    let i = e.params[0] || 1, r;
    return (e.length < 2 || (r = e.params[1]) > this._bufferService.rows || r === 0) && (r = this._bufferService.rows), r > i && (this._activeBuffer.scrollTop = i - 1, this._activeBuffer.scrollBottom = r - 1, this._setCursor(0, 0)), true;
  }
  windowOptions(e) {
    if (!bl(e.params[0], this._optionsService.rawOptions.windowOptions)) return true;
    let i = e.length > 1 ? e.params[1] : 0;
    switch (e.params[0]) {
      case 14:
        i !== 2 && this._onRequestWindowsOptionsReport.fire(0);
        break;
      case 16:
        this._onRequestWindowsOptionsReport.fire(1);
        break;
      case 18:
        this._bufferService && this._coreService.triggerDataEvent(`${b.ESC}[8;${this._bufferService.rows};${this._bufferService.cols}t`);
        break;
      case 22:
        (i === 0 || i === 2) && (this._windowTitleStack.push(this._windowTitle), this._windowTitleStack.length > _l && this._windowTitleStack.shift()), (i === 0 || i === 1) && (this._iconNameStack.push(this._iconName), this._iconNameStack.length > _l && this._iconNameStack.shift());
        break;
      case 23:
        (i === 0 || i === 2) && this._windowTitleStack.length && this.setTitle(this._windowTitleStack.pop()), (i === 0 || i === 1) && this._iconNameStack.length && this.setIconName(this._iconNameStack.pop());
        break;
    }
    return true;
  }
  saveCursor(e) {
    return this._activeBuffer.savedX = this._activeBuffer.x, this._activeBuffer.savedY = this._activeBuffer.ybase + this._activeBuffer.y, this._activeBuffer.savedCurAttrData.fg = this._curAttrData.fg, this._activeBuffer.savedCurAttrData.bg = this._curAttrData.bg, this._activeBuffer.savedCharset = this._charsetService.charset, true;
  }
  restoreCursor(e) {
    return this._activeBuffer.x = this._activeBuffer.savedX || 0, this._activeBuffer.y = Math.max(this._activeBuffer.savedY - this._activeBuffer.ybase, 0), this._curAttrData.fg = this._activeBuffer.savedCurAttrData.fg, this._curAttrData.bg = this._activeBuffer.savedCurAttrData.bg, this._charsetService.charset = this._savedCharset, this._activeBuffer.savedCharset && (this._charsetService.charset = this._activeBuffer.savedCharset), this._restrictCursor(), true;
  }
  setTitle(e) {
    return this._windowTitle = e, this._onTitleChange.fire(e), true;
  }
  setIconName(e) {
    return this._iconName = e, true;
  }
  setOrReportIndexedColor(e) {
    let i = [], r = e.split(";");
    for (; r.length > 1; ) {
      let n = r.shift(), o2 = r.shift();
      if (/^\d+$/.exec(n)) {
        let l = parseInt(n);
        if (Sl(l)) if (o2 === "?") i.push({ type: 0, index: l });
        else {
          let a = Ws(o2);
          a && i.push({ type: 1, index: l, color: a });
        }
      }
    }
    return i.length && this._onColor.fire(i), true;
  }
  setHyperlink(e) {
    let i = e.indexOf(";");
    if (i === -1) return true;
    let r = e.slice(0, i).trim(), n = e.slice(i + 1);
    return n ? this._createHyperlink(r, n) : r.trim() ? false : this._finishHyperlink();
  }
  _createHyperlink(e, i) {
    this._getCurrentLinkId() && this._finishHyperlink();
    let r = e.split(":"), n, o2 = r.findIndex((l) => l.startsWith("id="));
    return o2 !== -1 && (n = r[o2].slice(3) || void 0), this._curAttrData.extended = this._curAttrData.extended.clone(), this._curAttrData.extended.urlId = this._oscLinkService.registerLink({ id: n, uri: i }), this._curAttrData.updateExtended(), true;
  }
  _finishHyperlink() {
    return this._curAttrData.extended = this._curAttrData.extended.clone(), this._curAttrData.extended.urlId = 0, this._curAttrData.updateExtended(), true;
  }
  _setOrReportSpecialColor(e, i) {
    let r = e.split(";");
    for (let n = 0; n < r.length && !(i >= this._specialColors.length); ++n, ++i) if (r[n] === "?") this._onColor.fire([{ type: 0, index: this._specialColors[i] }]);
    else {
      let o2 = Ws(r[n]);
      o2 && this._onColor.fire([{ type: 1, index: this._specialColors[i], color: o2 }]);
    }
    return true;
  }
  setOrReportFgColor(e) {
    return this._setOrReportSpecialColor(e, 0);
  }
  setOrReportBgColor(e) {
    return this._setOrReportSpecialColor(e, 1);
  }
  setOrReportCursorColor(e) {
    return this._setOrReportSpecialColor(e, 2);
  }
  restoreIndexedColor(e) {
    if (!e) return this._onColor.fire([{ type: 2 }]), true;
    let i = [], r = e.split(";");
    for (let n = 0; n < r.length; ++n) if (/^\d+$/.exec(r[n])) {
      let o2 = parseInt(r[n]);
      Sl(o2) && i.push({ type: 2, index: o2 });
    }
    return i.length && this._onColor.fire(i), true;
  }
  restoreFgColor(e) {
    return this._onColor.fire([{ type: 2, index: 256 }]), true;
  }
  restoreBgColor(e) {
    return this._onColor.fire([{ type: 2, index: 257 }]), true;
  }
  restoreCursorColor(e) {
    return this._onColor.fire([{ type: 2, index: 258 }]), true;
  }
  nextLine() {
    return this._activeBuffer.x = 0, this.index(), true;
  }
  keypadApplicationMode() {
    return this._logService.debug("Serial port requested application keypad."), this._coreService.decPrivateModes.applicationKeypad = true, this._onRequestSyncScrollBar.fire(), true;
  }
  keypadNumericMode() {
    return this._logService.debug("Switching back to normal keypad."), this._coreService.decPrivateModes.applicationKeypad = false, this._onRequestSyncScrollBar.fire(), true;
  }
  selectDefaultCharset() {
    return this._charsetService.setgLevel(0), this._charsetService.setgCharset(0, Je), true;
  }
  selectCharset(e) {
    return e.length !== 2 ? (this.selectDefaultCharset(), true) : (e[0] === "/" || this._charsetService.setgCharset(mc[e[0]], ne[e[1]] || Je), true);
  }
  index() {
    return this._restrictCursor(), this._activeBuffer.y++, this._activeBuffer.y === this._activeBuffer.scrollBottom + 1 ? (this._activeBuffer.y--, this._bufferService.scroll(this._eraseAttrData())) : this._activeBuffer.y >= this._bufferService.rows && (this._activeBuffer.y = this._bufferService.rows - 1), this._restrictCursor(), true;
  }
  tabSet() {
    return this._activeBuffer.tabs[this._activeBuffer.x] = true, true;
  }
  reverseIndex() {
    if (this._restrictCursor(), this._activeBuffer.y === this._activeBuffer.scrollTop) {
      let e = this._activeBuffer.scrollBottom - this._activeBuffer.scrollTop;
      this._activeBuffer.lines.shiftElements(this._activeBuffer.ybase + this._activeBuffer.y, e, 1), this._activeBuffer.lines.set(this._activeBuffer.ybase + this._activeBuffer.y, this._activeBuffer.getBlankLine(this._eraseAttrData())), this._dirtyRowTracker.markRangeDirty(this._activeBuffer.scrollTop, this._activeBuffer.scrollBottom);
    } else this._activeBuffer.y--, this._restrictCursor();
    return true;
  }
  fullReset() {
    return this._parser.reset(), this._onRequestReset.fire(), true;
  }
  reset() {
    this._curAttrData = X.clone(), this._eraseAttrDataInternal = X.clone();
  }
  _eraseAttrData() {
    return this._eraseAttrDataInternal.bg &= -67108864, this._eraseAttrDataInternal.bg |= this._curAttrData.bg & 67108863, this._eraseAttrDataInternal;
  }
  setgLevel(e) {
    return this._charsetService.setgLevel(e), true;
  }
  screenAlignmentPattern() {
    let e = new q();
    e.content = 1 << 22 | 69, e.fg = this._curAttrData.fg, e.bg = this._curAttrData.bg, this._setCursor(0, 0);
    for (let i = 0; i < this._bufferService.rows; ++i) {
      let r = this._activeBuffer.ybase + this._activeBuffer.y + i, n = this._activeBuffer.lines.get(r);
      n && (n.fill(e), n.isWrapped = false);
    }
    return this._dirtyRowTracker.markAllDirty(), this._setCursor(0, 0), true;
  }
  requestStatusString(e, i) {
    let r = (a) => (this._coreService.triggerDataEvent(`${b.ESC}${a}${b.ESC}\\`), true), n = this._bufferService.buffer, o2 = this._optionsService.rawOptions, l = { block: 2, underline: 4, bar: 6 };
    return r(e === '"q' ? `P1$r${this._curAttrData.isProtected() ? 1 : 0}"q` : e === '"p' ? 'P1$r61;1"p' : e === "r" ? `P1$r${n.scrollTop + 1};${n.scrollBottom + 1}r` : e === "m" ? "P1$r0m" : e === " q" ? `P1$r${l[o2.cursorStyle] - (o2.cursorBlink ? 1 : 0)} q` : "P0$r");
  }
  markRangeDirty(e, i) {
    this._dirtyRowTracker.markRangeDirty(e, i);
  }
};
var Zi = class {
  constructor(t) {
    this._bufferService = t;
    this.clearRange();
  }
  clearRange() {
    this.start = this._bufferService.buffer.y, this.end = this._bufferService.buffer.y;
  }
  markDirty(t) {
    t < this.start ? this.start = t : t > this.end && (this.end = t);
  }
  markRangeDirty(t, e) {
    t > e && (gl = t, t = e, e = gl), t < this.start && (this.start = t), e > this.end && (this.end = e);
  }
  markAllDirty() {
    this.markRangeDirty(0, this._bufferService.rows - 1);
  }
};
Zi = M([S(0, F)], Zi);
function Sl(s15) {
  return 0 <= s15 && s15 < 256;
}
var _c = 5e7;
var El = 12;
var bc = 50;
var gn = class extends D {
  constructor(e) {
    super();
    this._action = e;
    this._writeBuffer = [];
    this._callbacks = [];
    this._pendingData = 0;
    this._bufferOffset = 0;
    this._isSyncWriting = false;
    this._syncCalls = 0;
    this._didUserInput = false;
    this._onWriteParsed = this._register(new v());
    this.onWriteParsed = this._onWriteParsed.event;
  }
  handleUserInput() {
    this._didUserInput = true;
  }
  writeSync(e, i) {
    if (i !== void 0 && this._syncCalls > i) {
      this._syncCalls = 0;
      return;
    }
    if (this._pendingData += e.length, this._writeBuffer.push(e), this._callbacks.push(void 0), this._syncCalls++, this._isSyncWriting) return;
    this._isSyncWriting = true;
    let r;
    for (; r = this._writeBuffer.shift(); ) {
      this._action(r);
      let n = this._callbacks.shift();
      n && n();
    }
    this._pendingData = 0, this._bufferOffset = 2147483647, this._isSyncWriting = false, this._syncCalls = 0;
  }
  write(e, i) {
    if (this._pendingData > _c) throw new Error("write data discarded, use flow control to avoid losing data");
    if (!this._writeBuffer.length) {
      if (this._bufferOffset = 0, this._didUserInput) {
        this._didUserInput = false, this._pendingData += e.length, this._writeBuffer.push(e), this._callbacks.push(i), this._innerWrite();
        return;
      }
      setTimeout(() => this._innerWrite());
    }
    this._pendingData += e.length, this._writeBuffer.push(e), this._callbacks.push(i);
  }
  _innerWrite(e = 0, i = true) {
    let r = e || performance.now();
    for (; this._writeBuffer.length > this._bufferOffset; ) {
      let n = this._writeBuffer[this._bufferOffset], o2 = this._action(n, i);
      if (o2) {
        let a = (u) => performance.now() - r >= El ? setTimeout(() => this._innerWrite(0, u)) : this._innerWrite(r, u);
        o2.catch((u) => (queueMicrotask(() => {
          throw u;
        }), Promise.resolve(false))).then(a);
        return;
      }
      let l = this._callbacks[this._bufferOffset];
      if (l && l(), this._bufferOffset++, this._pendingData -= n.length, performance.now() - r >= El) break;
    }
    this._writeBuffer.length > this._bufferOffset ? (this._bufferOffset > bc && (this._writeBuffer = this._writeBuffer.slice(this._bufferOffset), this._callbacks = this._callbacks.slice(this._bufferOffset), this._bufferOffset = 0), setTimeout(() => this._innerWrite())) : (this._writeBuffer.length = 0, this._callbacks.length = 0, this._pendingData = 0, this._bufferOffset = 0), this._onWriteParsed.fire();
  }
};
var ui = class {
  constructor(t) {
    this._bufferService = t;
    this._nextId = 1;
    this._entriesWithId = /* @__PURE__ */ new Map();
    this._dataByLinkId = /* @__PURE__ */ new Map();
  }
  registerLink(t) {
    let e = this._bufferService.buffer;
    if (t.id === void 0) {
      let a = e.addMarker(e.ybase + e.y), u = { data: t, id: this._nextId++, lines: [a] };
      return a.onDispose(() => this._removeMarkerFromLink(u, a)), this._dataByLinkId.set(u.id, u), u.id;
    }
    let i = t, r = this._getEntryIdKey(i), n = this._entriesWithId.get(r);
    if (n) return this.addLineToLink(n.id, e.ybase + e.y), n.id;
    let o2 = e.addMarker(e.ybase + e.y), l = { id: this._nextId++, key: this._getEntryIdKey(i), data: i, lines: [o2] };
    return o2.onDispose(() => this._removeMarkerFromLink(l, o2)), this._entriesWithId.set(l.key, l), this._dataByLinkId.set(l.id, l), l.id;
  }
  addLineToLink(t, e) {
    let i = this._dataByLinkId.get(t);
    if (i && i.lines.every((r) => r.line !== e)) {
      let r = this._bufferService.buffer.addMarker(e);
      i.lines.push(r), r.onDispose(() => this._removeMarkerFromLink(i, r));
    }
  }
  getLinkData(t) {
    return this._dataByLinkId.get(t)?.data;
  }
  _getEntryIdKey(t) {
    return `${t.id};;${t.uri}`;
  }
  _removeMarkerFromLink(t, e) {
    let i = t.lines.indexOf(e);
    i !== -1 && (t.lines.splice(i, 1), t.lines.length === 0 && (t.data.id !== void 0 && this._entriesWithId.delete(t.key), this._dataByLinkId.delete(t.id)));
  }
};
ui = M([S(0, F)], ui);
var Tl = false;
var Sn = class extends D {
  constructor(e) {
    super();
    this._windowsWrappingHeuristics = this._register(new ye());
    this._onBinary = this._register(new v());
    this.onBinary = this._onBinary.event;
    this._onData = this._register(new v());
    this.onData = this._onData.event;
    this._onLineFeed = this._register(new v());
    this.onLineFeed = this._onLineFeed.event;
    this._onResize = this._register(new v());
    this.onResize = this._onResize.event;
    this._onWriteParsed = this._register(new v());
    this.onWriteParsed = this._onWriteParsed.event;
    this._onScroll = this._register(new v());
    this._instantiationService = new ln(), this.optionsService = this._register(new dn(e)), this._instantiationService.setService(H, this.optionsService), this._bufferService = this._register(this._instantiationService.createInstance(ni)), this._instantiationService.setService(F, this._bufferService), this._logService = this._register(this._instantiationService.createInstance(ii)), this._instantiationService.setService(nr, this._logService), this.coreService = this._register(this._instantiationService.createInstance(li)), this._instantiationService.setService(ge, this.coreService), this.coreMouseService = this._register(this._instantiationService.createInstance(ai)), this._instantiationService.setService(rr, this.coreMouseService), this.unicodeService = this._register(this._instantiationService.createInstance(Ae)), this._instantiationService.setService(Js, this.unicodeService), this._charsetService = this._instantiationService.createInstance(pn), this._instantiationService.setService(Zs, this._charsetService), this._oscLinkService = this._instantiationService.createInstance(ui), this._instantiationService.setService(sr, this._oscLinkService), this._inputHandler = this._register(new vn(this._bufferService, this._charsetService, this.coreService, this._logService, this.optionsService, this._oscLinkService, this.coreMouseService, this.unicodeService)), this._register($.forward(this._inputHandler.onLineFeed, this._onLineFeed)), this._register(this._inputHandler), this._register($.forward(this._bufferService.onResize, this._onResize)), this._register($.forward(this.coreService.onData, this._onData)), this._register($.forward(this.coreService.onBinary, this._onBinary)), this._register(this.coreService.onRequestScrollToBottom(() => this.scrollToBottom(true))), this._register(this.coreService.onUserInput(() => this._writeBuffer.handleUserInput())), this._register(this.optionsService.onMultipleOptionChange(["windowsMode", "windowsPty"], () => this._handleWindowsPtyOptionChange())), this._register(this._bufferService.onScroll(() => {
      this._onScroll.fire({ position: this._bufferService.buffer.ydisp }), this._inputHandler.markRangeDirty(this._bufferService.buffer.scrollTop, this._bufferService.buffer.scrollBottom);
    })), this._writeBuffer = this._register(new gn((i, r) => this._inputHandler.parse(i, r))), this._register($.forward(this._writeBuffer.onWriteParsed, this._onWriteParsed));
  }
  get onScroll() {
    return this._onScrollApi || (this._onScrollApi = this._register(new v()), this._onScroll.event((e) => {
      this._onScrollApi?.fire(e.position);
    })), this._onScrollApi.event;
  }
  get cols() {
    return this._bufferService.cols;
  }
  get rows() {
    return this._bufferService.rows;
  }
  get buffers() {
    return this._bufferService.buffers;
  }
  get options() {
    return this.optionsService.options;
  }
  set options(e) {
    for (let i in e) this.optionsService.options[i] = e[i];
  }
  write(e, i) {
    this._writeBuffer.write(e, i);
  }
  writeSync(e, i) {
    this._logService.logLevel <= 3 && !Tl && (this._logService.warn("writeSync is unreliable and will be removed soon."), Tl = true), this._writeBuffer.writeSync(e, i);
  }
  input(e, i = true) {
    this.coreService.triggerDataEvent(e, i);
  }
  resize(e, i) {
    isNaN(e) || isNaN(i) || (e = Math.max(e, ks), i = Math.max(i, Cs), this._bufferService.resize(e, i));
  }
  scroll(e, i = false) {
    this._bufferService.scroll(e, i);
  }
  scrollLines(e, i) {
    this._bufferService.scrollLines(e, i);
  }
  scrollPages(e) {
    this.scrollLines(e * (this.rows - 1));
  }
  scrollToTop() {
    this.scrollLines(-this._bufferService.buffer.ydisp);
  }
  scrollToBottom(e) {
    this.scrollLines(this._bufferService.buffer.ybase - this._bufferService.buffer.ydisp);
  }
  scrollToLine(e) {
    let i = e - this._bufferService.buffer.ydisp;
    i !== 0 && this.scrollLines(i);
  }
  registerEscHandler(e, i) {
    return this._inputHandler.registerEscHandler(e, i);
  }
  registerDcsHandler(e, i) {
    return this._inputHandler.registerDcsHandler(e, i);
  }
  registerCsiHandler(e, i) {
    return this._inputHandler.registerCsiHandler(e, i);
  }
  registerOscHandler(e, i) {
    return this._inputHandler.registerOscHandler(e, i);
  }
  _setup() {
    this._handleWindowsPtyOptionChange();
  }
  reset() {
    this._inputHandler.reset(), this._bufferService.reset(), this._charsetService.reset(), this.coreService.reset(), this.coreMouseService.reset();
  }
  _handleWindowsPtyOptionChange() {
    let e = false, i = this.optionsService.rawOptions.windowsPty;
    i && i.buildNumber !== void 0 && i.buildNumber !== void 0 ? e = i.backend === "conpty" && i.buildNumber < 21376 : this.optionsService.rawOptions.windowsMode && (e = true), e ? this._enableWindowsWrappingHeuristics() : this._windowsWrappingHeuristics.clear();
  }
  _enableWindowsWrappingHeuristics() {
    if (!this._windowsWrappingHeuristics.value) {
      let e = [];
      e.push(this.onLineFeed(Bs.bind(null, this._bufferService))), e.push(this.registerCsiHandler({ final: "H" }, () => (Bs(this._bufferService), false))), this._windowsWrappingHeuristics.value = C(() => {
        for (let i of e) i.dispose();
      });
    }
  }
};
var gc = { 48: ["0", ")"], 49: ["1", "!"], 50: ["2", "@"], 51: ["3", "#"], 52: ["4", "$"], 53: ["5", "%"], 54: ["6", "^"], 55: ["7", "&"], 56: ["8", "*"], 57: ["9", "("], 186: [";", ":"], 187: ["=", "+"], 188: [",", "<"], 189: ["-", "_"], 190: [".", ">"], 191: ["/", "?"], 192: ["`", "~"], 219: ["[", "{"], 220: ["\\", "|"], 221: ["]", "}"], 222: ["'", '"'] };
function Il(s15, t, e, i) {
  let r = { type: 0, cancel: false, key: void 0 }, n = (s15.shiftKey ? 1 : 0) | (s15.altKey ? 2 : 0) | (s15.ctrlKey ? 4 : 0) | (s15.metaKey ? 8 : 0);
  switch (s15.keyCode) {
    case 0:
      s15.key === "UIKeyInputUpArrow" ? t ? r.key = b.ESC + "OA" : r.key = b.ESC + "[A" : s15.key === "UIKeyInputLeftArrow" ? t ? r.key = b.ESC + "OD" : r.key = b.ESC + "[D" : s15.key === "UIKeyInputRightArrow" ? t ? r.key = b.ESC + "OC" : r.key = b.ESC + "[C" : s15.key === "UIKeyInputDownArrow" && (t ? r.key = b.ESC + "OB" : r.key = b.ESC + "[B");
      break;
    case 8:
      r.key = s15.ctrlKey ? "\b" : b.DEL, s15.altKey && (r.key = b.ESC + r.key);
      break;
    case 9:
      if (s15.shiftKey) {
        r.key = b.ESC + "[Z";
        break;
      }
      r.key = b.HT, r.cancel = true;
      break;
    case 13:
      r.key = s15.altKey ? b.ESC + b.CR : b.CR, r.cancel = true;
      break;
    case 27:
      r.key = b.ESC, s15.altKey && (r.key = b.ESC + b.ESC), r.cancel = true;
      break;
    case 37:
      if (s15.metaKey) break;
      n ? r.key = b.ESC + "[1;" + (n + 1) + "D" : t ? r.key = b.ESC + "OD" : r.key = b.ESC + "[D";
      break;
    case 39:
      if (s15.metaKey) break;
      n ? r.key = b.ESC + "[1;" + (n + 1) + "C" : t ? r.key = b.ESC + "OC" : r.key = b.ESC + "[C";
      break;
    case 38:
      if (s15.metaKey) break;
      n ? r.key = b.ESC + "[1;" + (n + 1) + "A" : t ? r.key = b.ESC + "OA" : r.key = b.ESC + "[A";
      break;
    case 40:
      if (s15.metaKey) break;
      n ? r.key = b.ESC + "[1;" + (n + 1) + "B" : t ? r.key = b.ESC + "OB" : r.key = b.ESC + "[B";
      break;
    case 45:
      !s15.shiftKey && !s15.ctrlKey && (r.key = b.ESC + "[2~");
      break;
    case 46:
      n ? r.key = b.ESC + "[3;" + (n + 1) + "~" : r.key = b.ESC + "[3~";
      break;
    case 36:
      n ? r.key = b.ESC + "[1;" + (n + 1) + "H" : t ? r.key = b.ESC + "OH" : r.key = b.ESC + "[H";
      break;
    case 35:
      n ? r.key = b.ESC + "[1;" + (n + 1) + "F" : t ? r.key = b.ESC + "OF" : r.key = b.ESC + "[F";
      break;
    case 33:
      s15.shiftKey ? r.type = 2 : s15.ctrlKey ? r.key = b.ESC + "[5;" + (n + 1) + "~" : r.key = b.ESC + "[5~";
      break;
    case 34:
      s15.shiftKey ? r.type = 3 : s15.ctrlKey ? r.key = b.ESC + "[6;" + (n + 1) + "~" : r.key = b.ESC + "[6~";
      break;
    case 112:
      n ? r.key = b.ESC + "[1;" + (n + 1) + "P" : r.key = b.ESC + "OP";
      break;
    case 113:
      n ? r.key = b.ESC + "[1;" + (n + 1) + "Q" : r.key = b.ESC + "OQ";
      break;
    case 114:
      n ? r.key = b.ESC + "[1;" + (n + 1) + "R" : r.key = b.ESC + "OR";
      break;
    case 115:
      n ? r.key = b.ESC + "[1;" + (n + 1) + "S" : r.key = b.ESC + "OS";
      break;
    case 116:
      n ? r.key = b.ESC + "[15;" + (n + 1) + "~" : r.key = b.ESC + "[15~";
      break;
    case 117:
      n ? r.key = b.ESC + "[17;" + (n + 1) + "~" : r.key = b.ESC + "[17~";
      break;
    case 118:
      n ? r.key = b.ESC + "[18;" + (n + 1) + "~" : r.key = b.ESC + "[18~";
      break;
    case 119:
      n ? r.key = b.ESC + "[19;" + (n + 1) + "~" : r.key = b.ESC + "[19~";
      break;
    case 120:
      n ? r.key = b.ESC + "[20;" + (n + 1) + "~" : r.key = b.ESC + "[20~";
      break;
    case 121:
      n ? r.key = b.ESC + "[21;" + (n + 1) + "~" : r.key = b.ESC + "[21~";
      break;
    case 122:
      n ? r.key = b.ESC + "[23;" + (n + 1) + "~" : r.key = b.ESC + "[23~";
      break;
    case 123:
      n ? r.key = b.ESC + "[24;" + (n + 1) + "~" : r.key = b.ESC + "[24~";
      break;
    default:
      if (s15.ctrlKey && !s15.shiftKey && !s15.altKey && !s15.metaKey) s15.keyCode >= 65 && s15.keyCode <= 90 ? r.key = String.fromCharCode(s15.keyCode - 64) : s15.keyCode === 32 ? r.key = b.NUL : s15.keyCode >= 51 && s15.keyCode <= 55 ? r.key = String.fromCharCode(s15.keyCode - 51 + 27) : s15.keyCode === 56 ? r.key = b.DEL : s15.keyCode === 219 ? r.key = b.ESC : s15.keyCode === 220 ? r.key = b.FS : s15.keyCode === 221 && (r.key = b.GS);
      else if ((!e || i) && s15.altKey && !s15.metaKey) {
        let l = gc[s15.keyCode]?.[s15.shiftKey ? 1 : 0];
        if (l) r.key = b.ESC + l;
        else if (s15.keyCode >= 65 && s15.keyCode <= 90) {
          let a = s15.ctrlKey ? s15.keyCode - 64 : s15.keyCode + 32, u = String.fromCharCode(a);
          s15.shiftKey && (u = u.toUpperCase()), r.key = b.ESC + u;
        } else if (s15.keyCode === 32) r.key = b.ESC + (s15.ctrlKey ? b.NUL : " ");
        else if (s15.key === "Dead" && s15.code.startsWith("Key")) {
          let a = s15.code.slice(3, 4);
          s15.shiftKey || (a = a.toLowerCase()), r.key = b.ESC + a, r.cancel = true;
        }
      } else e && !s15.altKey && !s15.ctrlKey && !s15.shiftKey && s15.metaKey ? s15.keyCode === 65 && (r.type = 1) : s15.key && !s15.ctrlKey && !s15.altKey && !s15.metaKey && s15.keyCode >= 48 && s15.key.length === 1 ? r.key = s15.key : s15.key && s15.ctrlKey && (s15.key === "_" && (r.key = b.US), s15.key === "@" && (r.key = b.NUL));
      break;
  }
  return r;
}
var ee = 0;
var En = class {
  constructor(t) {
    this._getKey = t;
    this._array = [];
    this._insertedValues = [];
    this._flushInsertedTask = new Jt();
    this._isFlushingInserted = false;
    this._deletedIndices = [];
    this._flushDeletedTask = new Jt();
    this._isFlushingDeleted = false;
  }
  clear() {
    this._array.length = 0, this._insertedValues.length = 0, this._flushInsertedTask.clear(), this._isFlushingInserted = false, this._deletedIndices.length = 0, this._flushDeletedTask.clear(), this._isFlushingDeleted = false;
  }
  insert(t) {
    this._flushCleanupDeleted(), this._insertedValues.length === 0 && this._flushInsertedTask.enqueue(() => this._flushInserted()), this._insertedValues.push(t);
  }
  _flushInserted() {
    let t = this._insertedValues.sort((n, o2) => this._getKey(n) - this._getKey(o2)), e = 0, i = 0, r = new Array(this._array.length + this._insertedValues.length);
    for (let n = 0; n < r.length; n++) i >= this._array.length || this._getKey(t[e]) <= this._getKey(this._array[i]) ? (r[n] = t[e], e++) : r[n] = this._array[i++];
    this._array = r, this._insertedValues.length = 0;
  }
  _flushCleanupInserted() {
    !this._isFlushingInserted && this._insertedValues.length > 0 && this._flushInsertedTask.flush();
  }
  delete(t) {
    if (this._flushCleanupInserted(), this._array.length === 0) return false;
    let e = this._getKey(t);
    if (e === void 0 || (ee = this._search(e), ee === -1) || this._getKey(this._array[ee]) !== e) return false;
    do
      if (this._array[ee] === t) return this._deletedIndices.length === 0 && this._flushDeletedTask.enqueue(() => this._flushDeleted()), this._deletedIndices.push(ee), true;
    while (++ee < this._array.length && this._getKey(this._array[ee]) === e);
    return false;
  }
  _flushDeleted() {
    this._isFlushingDeleted = true;
    let t = this._deletedIndices.sort((n, o2) => n - o2), e = 0, i = new Array(this._array.length - t.length), r = 0;
    for (let n = 0; n < this._array.length; n++) t[e] === n ? e++ : i[r++] = this._array[n];
    this._array = i, this._deletedIndices.length = 0, this._isFlushingDeleted = false;
  }
  _flushCleanupDeleted() {
    !this._isFlushingDeleted && this._deletedIndices.length > 0 && this._flushDeletedTask.flush();
  }
  *getKeyIterator(t) {
    if (this._flushCleanupInserted(), this._flushCleanupDeleted(), this._array.length !== 0 && (ee = this._search(t), !(ee < 0 || ee >= this._array.length) && this._getKey(this._array[ee]) === t)) do
      yield this._array[ee];
    while (++ee < this._array.length && this._getKey(this._array[ee]) === t);
  }
  forEachByKey(t, e) {
    if (this._flushCleanupInserted(), this._flushCleanupDeleted(), this._array.length !== 0 && (ee = this._search(t), !(ee < 0 || ee >= this._array.length) && this._getKey(this._array[ee]) === t)) do
      e(this._array[ee]);
    while (++ee < this._array.length && this._getKey(this._array[ee]) === t);
  }
  values() {
    return this._flushCleanupInserted(), this._flushCleanupDeleted(), [...this._array].values();
  }
  _search(t) {
    let e = 0, i = this._array.length - 1;
    for (; i >= e; ) {
      let r = e + i >> 1, n = this._getKey(this._array[r]);
      if (n > t) i = r - 1;
      else if (n < t) e = r + 1;
      else {
        for (; r > 0 && this._getKey(this._array[r - 1]) === t; ) r--;
        return r;
      }
    }
    return e;
  }
};
var Us = 0;
var yl = 0;
var Tn = class extends D {
  constructor() {
    super();
    this._decorations = new En((e) => e?.marker.line);
    this._onDecorationRegistered = this._register(new v());
    this.onDecorationRegistered = this._onDecorationRegistered.event;
    this._onDecorationRemoved = this._register(new v());
    this.onDecorationRemoved = this._onDecorationRemoved.event;
    this._register(C(() => this.reset()));
  }
  get decorations() {
    return this._decorations.values();
  }
  registerDecoration(e) {
    if (e.marker.isDisposed) return;
    let i = new Ks(e);
    if (i) {
      let r = i.marker.onDispose(() => i.dispose()), n = i.onDispose(() => {
        n.dispose(), i && (this._decorations.delete(i) && this._onDecorationRemoved.fire(i), r.dispose());
      });
      this._decorations.insert(i), this._onDecorationRegistered.fire(i);
    }
    return i;
  }
  reset() {
    for (let e of this._decorations.values()) e.dispose();
    this._decorations.clear();
  }
  *getDecorationsAtCell(e, i, r) {
    let n = 0, o2 = 0;
    for (let l of this._decorations.getKeyIterator(i)) n = l.options.x ?? 0, o2 = n + (l.options.width ?? 1), e >= n && e < o2 && (!r || (l.options.layer ?? "bottom") === r) && (yield l);
  }
  forEachDecorationAtCell(e, i, r, n) {
    this._decorations.forEachByKey(i, (o2) => {
      Us = o2.options.x ?? 0, yl = Us + (o2.options.width ?? 1), e >= Us && e < yl && (!r || (o2.options.layer ?? "bottom") === r) && n(o2);
    });
  }
};
var Ks = class extends Ee {
  constructor(e) {
    super();
    this.options = e;
    this.onRenderEmitter = this.add(new v());
    this.onRender = this.onRenderEmitter.event;
    this._onDispose = this.add(new v());
    this.onDispose = this._onDispose.event;
    this._cachedBg = null;
    this._cachedFg = null;
    this.marker = e.marker, this.options.overviewRulerOptions && !this.options.overviewRulerOptions.position && (this.options.overviewRulerOptions.position = "full");
  }
  get backgroundColorRGB() {
    return this._cachedBg === null && (this.options.backgroundColor ? this._cachedBg = z.toColor(this.options.backgroundColor) : this._cachedBg = void 0), this._cachedBg;
  }
  get foregroundColorRGB() {
    return this._cachedFg === null && (this.options.foregroundColor ? this._cachedFg = z.toColor(this.options.foregroundColor) : this._cachedFg = void 0), this._cachedFg;
  }
  dispose() {
    this._onDispose.fire(), super.dispose();
  }
};
var Sc = 1e3;
var In = class {
  constructor(t, e = Sc) {
    this._renderCallback = t;
    this._debounceThresholdMS = e;
    this._lastRefreshMs = 0;
    this._additionalRefreshRequested = false;
  }
  dispose() {
    this._refreshTimeoutID && clearTimeout(this._refreshTimeoutID);
  }
  refresh(t, e, i) {
    this._rowCount = i, t = t !== void 0 ? t : 0, e = e !== void 0 ? e : this._rowCount - 1, this._rowStart = this._rowStart !== void 0 ? Math.min(this._rowStart, t) : t, this._rowEnd = this._rowEnd !== void 0 ? Math.max(this._rowEnd, e) : e;
    let r = performance.now();
    if (r - this._lastRefreshMs >= this._debounceThresholdMS) this._lastRefreshMs = r, this._innerRefresh();
    else if (!this._additionalRefreshRequested) {
      let n = r - this._lastRefreshMs, o2 = this._debounceThresholdMS - n;
      this._additionalRefreshRequested = true, this._refreshTimeoutID = window.setTimeout(() => {
        this._lastRefreshMs = performance.now(), this._innerRefresh(), this._additionalRefreshRequested = false, this._refreshTimeoutID = void 0;
      }, o2);
    }
  }
  _innerRefresh() {
    if (this._rowStart === void 0 || this._rowEnd === void 0 || this._rowCount === void 0) return;
    let t = Math.max(this._rowStart, 0), e = Math.min(this._rowEnd, this._rowCount - 1);
    this._rowStart = void 0, this._rowEnd = void 0, this._renderCallback(t, e);
  }
};
var xl = 20;
var wl = false;
var Tt = class extends D {
  constructor(e, i, r, n) {
    super();
    this._terminal = e;
    this._coreBrowserService = r;
    this._renderService = n;
    this._rowColumns = /* @__PURE__ */ new WeakMap();
    this._liveRegionLineCount = 0;
    this._charsToConsume = [];
    this._charsToAnnounce = "";
    let o2 = this._coreBrowserService.mainDocument;
    this._accessibilityContainer = o2.createElement("div"), this._accessibilityContainer.classList.add("xterm-accessibility"), this._rowContainer = o2.createElement("div"), this._rowContainer.setAttribute("role", "list"), this._rowContainer.classList.add("xterm-accessibility-tree"), this._rowElements = [];
    for (let l = 0; l < this._terminal.rows; l++) this._rowElements[l] = this._createAccessibilityTreeNode(), this._rowContainer.appendChild(this._rowElements[l]);
    if (this._topBoundaryFocusListener = (l) => this._handleBoundaryFocus(l, 0), this._bottomBoundaryFocusListener = (l) => this._handleBoundaryFocus(l, 1), this._rowElements[0].addEventListener("focus", this._topBoundaryFocusListener), this._rowElements[this._rowElements.length - 1].addEventListener("focus", this._bottomBoundaryFocusListener), this._accessibilityContainer.appendChild(this._rowContainer), this._liveRegion = o2.createElement("div"), this._liveRegion.classList.add("live-region"), this._liveRegion.setAttribute("aria-live", "assertive"), this._accessibilityContainer.appendChild(this._liveRegion), this._liveRegionDebouncer = this._register(new In(this._renderRows.bind(this))), !this._terminal.element) throw new Error("Cannot enable accessibility before Terminal.open");
    wl ? (this._accessibilityContainer.classList.add("debug"), this._rowContainer.classList.add("debug"), this._debugRootContainer = o2.createElement("div"), this._debugRootContainer.classList.add("xterm"), this._debugRootContainer.appendChild(o2.createTextNode("------start a11y------")), this._debugRootContainer.appendChild(this._accessibilityContainer), this._debugRootContainer.appendChild(o2.createTextNode("------end a11y------")), this._terminal.element.insertAdjacentElement("afterend", this._debugRootContainer)) : this._terminal.element.insertAdjacentElement("afterbegin", this._accessibilityContainer), this._register(this._terminal.onResize((l) => this._handleResize(l.rows))), this._register(this._terminal.onRender((l) => this._refreshRows(l.start, l.end))), this._register(this._terminal.onScroll(() => this._refreshRows())), this._register(this._terminal.onA11yChar((l) => this._handleChar(l))), this._register(this._terminal.onLineFeed(() => this._handleChar(`
`))), this._register(this._terminal.onA11yTab((l) => this._handleTab(l))), this._register(this._terminal.onKey((l) => this._handleKey(l.key))), this._register(this._terminal.onBlur(() => this._clearLiveRegion())), this._register(this._renderService.onDimensionsChange(() => this._refreshRowsDimensions())), this._register(L(o2, "selectionchange", () => this._handleSelectionChange())), this._register(this._coreBrowserService.onDprChange(() => this._refreshRowsDimensions())), this._refreshRowsDimensions(), this._refreshRows(), this._register(C(() => {
      wl ? this._debugRootContainer.remove() : this._accessibilityContainer.remove(), this._rowElements.length = 0;
    }));
  }
  _handleTab(e) {
    for (let i = 0; i < e; i++) this._handleChar(" ");
  }
  _handleChar(e) {
    this._liveRegionLineCount < xl + 1 && (this._charsToConsume.length > 0 ? this._charsToConsume.shift() !== e && (this._charsToAnnounce += e) : this._charsToAnnounce += e, e === `
` && (this._liveRegionLineCount++, this._liveRegionLineCount === xl + 1 && (this._liveRegion.textContent += _i.get())));
  }
  _clearLiveRegion() {
    this._liveRegion.textContent = "", this._liveRegionLineCount = 0;
  }
  _handleKey(e) {
    this._clearLiveRegion(), /\p{Control}/u.test(e) || this._charsToConsume.push(e);
  }
  _refreshRows(e, i) {
    this._liveRegionDebouncer.refresh(e, i, this._terminal.rows);
  }
  _renderRows(e, i) {
    let r = this._terminal.buffer, n = r.lines.length.toString();
    for (let o2 = e; o2 <= i; o2++) {
      let l = r.lines.get(r.ydisp + o2), a = [], u = l?.translateToString(true, void 0, void 0, a) || "", h3 = (r.ydisp + o2 + 1).toString(), c = this._rowElements[o2];
      c && (u.length === 0 ? (c.textContent = "\xA0", this._rowColumns.set(c, [0, 1])) : (c.textContent = u, this._rowColumns.set(c, a)), c.setAttribute("aria-posinset", h3), c.setAttribute("aria-setsize", n), this._alignRowWidth(c));
    }
    this._announceCharacters();
  }
  _announceCharacters() {
    this._charsToAnnounce.length !== 0 && (this._liveRegion.textContent += this._charsToAnnounce, this._charsToAnnounce = "");
  }
  _handleBoundaryFocus(e, i) {
    let r = e.target, n = this._rowElements[i === 0 ? 1 : this._rowElements.length - 2], o2 = r.getAttribute("aria-posinset"), l = i === 0 ? "1" : `${this._terminal.buffer.lines.length}`;
    if (o2 === l || e.relatedTarget !== n) return;
    let a, u;
    if (i === 0 ? (a = r, u = this._rowElements.pop(), this._rowContainer.removeChild(u)) : (a = this._rowElements.shift(), u = r, this._rowContainer.removeChild(a)), a.removeEventListener("focus", this._topBoundaryFocusListener), u.removeEventListener("focus", this._bottomBoundaryFocusListener), i === 0) {
      let h3 = this._createAccessibilityTreeNode();
      this._rowElements.unshift(h3), this._rowContainer.insertAdjacentElement("afterbegin", h3);
    } else {
      let h3 = this._createAccessibilityTreeNode();
      this._rowElements.push(h3), this._rowContainer.appendChild(h3);
    }
    this._rowElements[0].addEventListener("focus", this._topBoundaryFocusListener), this._rowElements[this._rowElements.length - 1].addEventListener("focus", this._bottomBoundaryFocusListener), this._terminal.scrollLines(i === 0 ? -1 : 1), this._rowElements[i === 0 ? 1 : this._rowElements.length - 2].focus(), e.preventDefault(), e.stopImmediatePropagation();
  }
  _handleSelectionChange() {
    if (this._rowElements.length === 0) return;
    let e = this._coreBrowserService.mainDocument.getSelection();
    if (!e) return;
    if (e.isCollapsed) {
      this._rowContainer.contains(e.anchorNode) && this._terminal.clearSelection();
      return;
    }
    if (!e.anchorNode || !e.focusNode) {
      console.error("anchorNode and/or focusNode are null");
      return;
    }
    let i = { node: e.anchorNode, offset: e.anchorOffset }, r = { node: e.focusNode, offset: e.focusOffset };
    if ((i.node.compareDocumentPosition(r.node) & Node.DOCUMENT_POSITION_PRECEDING || i.node === r.node && i.offset > r.offset) && ([i, r] = [r, i]), i.node.compareDocumentPosition(this._rowElements[0]) & (Node.DOCUMENT_POSITION_CONTAINED_BY | Node.DOCUMENT_POSITION_FOLLOWING) && (i = { node: this._rowElements[0].childNodes[0], offset: 0 }), !this._rowContainer.contains(i.node)) return;
    let n = this._rowElements.slice(-1)[0];
    if (r.node.compareDocumentPosition(n) & (Node.DOCUMENT_POSITION_CONTAINED_BY | Node.DOCUMENT_POSITION_PRECEDING) && (r = { node: n, offset: n.textContent?.length ?? 0 }), !this._rowContainer.contains(r.node)) return;
    let o2 = ({ node: u, offset: h3 }) => {
      let c = u instanceof Text ? u.parentNode : u, d = parseInt(c?.getAttribute("aria-posinset"), 10) - 1;
      if (isNaN(d)) return console.warn("row is invalid. Race condition?"), null;
      let _2 = this._rowColumns.get(c);
      if (!_2) return console.warn("columns is null. Race condition?"), null;
      let p = h3 < _2.length ? _2[h3] : _2.slice(-1)[0] + 1;
      return p >= this._terminal.cols && (++d, p = 0), { row: d, column: p };
    }, l = o2(i), a = o2(r);
    if (!(!l || !a)) {
      if (l.row > a.row || l.row === a.row && l.column >= a.column) throw new Error("invalid range");
      this._terminal.select(l.column, l.row, (a.row - l.row) * this._terminal.cols - l.column + a.column);
    }
  }
  _handleResize(e) {
    this._rowElements[this._rowElements.length - 1].removeEventListener("focus", this._bottomBoundaryFocusListener);
    for (let i = this._rowContainer.children.length; i < this._terminal.rows; i++) this._rowElements[i] = this._createAccessibilityTreeNode(), this._rowContainer.appendChild(this._rowElements[i]);
    for (; this._rowElements.length > e; ) this._rowContainer.removeChild(this._rowElements.pop());
    this._rowElements[this._rowElements.length - 1].addEventListener("focus", this._bottomBoundaryFocusListener), this._refreshRowsDimensions();
  }
  _createAccessibilityTreeNode() {
    let e = this._coreBrowserService.mainDocument.createElement("div");
    return e.setAttribute("role", "listitem"), e.tabIndex = -1, this._refreshRowDimensions(e), e;
  }
  _refreshRowsDimensions() {
    if (this._renderService.dimensions.css.cell.height) {
      Object.assign(this._accessibilityContainer.style, { width: `${this._renderService.dimensions.css.canvas.width}px`, fontSize: `${this._terminal.options.fontSize}px` }), this._rowElements.length !== this._terminal.rows && this._handleResize(this._terminal.rows);
      for (let e = 0; e < this._terminal.rows; e++) this._refreshRowDimensions(this._rowElements[e]), this._alignRowWidth(this._rowElements[e]);
    }
  }
  _refreshRowDimensions(e) {
    e.style.height = `${this._renderService.dimensions.css.cell.height}px`;
  }
  _alignRowWidth(e) {
    e.style.transform = "";
    let i = e.getBoundingClientRect().width, r = this._rowColumns.get(e)?.slice(-1)?.[0];
    if (!r) return;
    let n = r * this._renderService.dimensions.css.cell.width;
    e.style.transform = `scaleX(${n / i})`;
  }
};
Tt = M([S(1, xt), S(2, ae), S(3, ce)], Tt);
var hi = class extends D {
  constructor(e, i, r, n, o2) {
    super();
    this._element = e;
    this._mouseService = i;
    this._renderService = r;
    this._bufferService = n;
    this._linkProviderService = o2;
    this._linkCacheDisposables = [];
    this._isMouseOut = true;
    this._wasResized = false;
    this._activeLine = -1;
    this._onShowLinkUnderline = this._register(new v());
    this.onShowLinkUnderline = this._onShowLinkUnderline.event;
    this._onHideLinkUnderline = this._register(new v());
    this.onHideLinkUnderline = this._onHideLinkUnderline.event;
    this._register(C(() => {
      Ne(this._linkCacheDisposables), this._linkCacheDisposables.length = 0, this._lastMouseEvent = void 0, this._activeProviderReplies?.clear();
    })), this._register(this._bufferService.onResize(() => {
      this._clearCurrentLink(), this._wasResized = true;
    })), this._register(L(this._element, "mouseleave", () => {
      this._isMouseOut = true, this._clearCurrentLink();
    })), this._register(L(this._element, "mousemove", this._handleMouseMove.bind(this))), this._register(L(this._element, "mousedown", this._handleMouseDown.bind(this))), this._register(L(this._element, "mouseup", this._handleMouseUp.bind(this)));
  }
  get currentLink() {
    return this._currentLink;
  }
  _handleMouseMove(e) {
    this._lastMouseEvent = e;
    let i = this._positionFromMouseEvent(e, this._element, this._mouseService);
    if (!i) return;
    this._isMouseOut = false;
    let r = e.composedPath();
    for (let n = 0; n < r.length; n++) {
      let o2 = r[n];
      if (o2.classList.contains("xterm")) break;
      if (o2.classList.contains("xterm-hover")) return;
    }
    (!this._lastBufferCell || i.x !== this._lastBufferCell.x || i.y !== this._lastBufferCell.y) && (this._handleHover(i), this._lastBufferCell = i);
  }
  _handleHover(e) {
    if (this._activeLine !== e.y || this._wasResized) {
      this._clearCurrentLink(), this._askForLink(e, false), this._wasResized = false;
      return;
    }
    this._currentLink && this._linkAtPosition(this._currentLink.link, e) || (this._clearCurrentLink(), this._askForLink(e, true));
  }
  _askForLink(e, i) {
    (!this._activeProviderReplies || !i) && (this._activeProviderReplies?.forEach((n) => {
      n?.forEach((o2) => {
        o2.link.dispose && o2.link.dispose();
      });
    }), this._activeProviderReplies = /* @__PURE__ */ new Map(), this._activeLine = e.y);
    let r = false;
    for (let [n, o2] of this._linkProviderService.linkProviders.entries()) i ? this._activeProviderReplies?.get(n) && (r = this._checkLinkProviderResult(n, e, r)) : o2.provideLinks(e.y, (l) => {
      if (this._isMouseOut) return;
      let a = l?.map((u) => ({ link: u }));
      this._activeProviderReplies?.set(n, a), r = this._checkLinkProviderResult(n, e, r), this._activeProviderReplies?.size === this._linkProviderService.linkProviders.length && this._removeIntersectingLinks(e.y, this._activeProviderReplies);
    });
  }
  _removeIntersectingLinks(e, i) {
    let r = /* @__PURE__ */ new Set();
    for (let n = 0; n < i.size; n++) {
      let o2 = i.get(n);
      if (o2) for (let l = 0; l < o2.length; l++) {
        let a = o2[l], u = a.link.range.start.y < e ? 0 : a.link.range.start.x, h3 = a.link.range.end.y > e ? this._bufferService.cols : a.link.range.end.x;
        for (let c = u; c <= h3; c++) {
          if (r.has(c)) {
            o2.splice(l--, 1);
            break;
          }
          r.add(c);
        }
      }
    }
  }
  _checkLinkProviderResult(e, i, r) {
    if (!this._activeProviderReplies) return r;
    let n = this._activeProviderReplies.get(e), o2 = false;
    for (let l = 0; l < e; l++) (!this._activeProviderReplies.has(l) || this._activeProviderReplies.get(l)) && (o2 = true);
    if (!o2 && n) {
      let l = n.find((a) => this._linkAtPosition(a.link, i));
      l && (r = true, this._handleNewLink(l));
    }
    if (this._activeProviderReplies.size === this._linkProviderService.linkProviders.length && !r) for (let l = 0; l < this._activeProviderReplies.size; l++) {
      let a = this._activeProviderReplies.get(l)?.find((u) => this._linkAtPosition(u.link, i));
      if (a) {
        r = true, this._handleNewLink(a);
        break;
      }
    }
    return r;
  }
  _handleMouseDown() {
    this._mouseDownLink = this._currentLink;
  }
  _handleMouseUp(e) {
    if (!this._currentLink) return;
    let i = this._positionFromMouseEvent(e, this._element, this._mouseService);
    i && this._mouseDownLink && Ec(this._mouseDownLink.link, this._currentLink.link) && this._linkAtPosition(this._currentLink.link, i) && this._currentLink.link.activate(e, this._currentLink.link.text);
  }
  _clearCurrentLink(e, i) {
    !this._currentLink || !this._lastMouseEvent || (!e || !i || this._currentLink.link.range.start.y >= e && this._currentLink.link.range.end.y <= i) && (this._linkLeave(this._element, this._currentLink.link, this._lastMouseEvent), this._currentLink = void 0, Ne(this._linkCacheDisposables), this._linkCacheDisposables.length = 0);
  }
  _handleNewLink(e) {
    if (!this._lastMouseEvent) return;
    let i = this._positionFromMouseEvent(this._lastMouseEvent, this._element, this._mouseService);
    i && this._linkAtPosition(e.link, i) && (this._currentLink = e, this._currentLink.state = { decorations: { underline: e.link.decorations === void 0 ? true : e.link.decorations.underline, pointerCursor: e.link.decorations === void 0 ? true : e.link.decorations.pointerCursor }, isHovered: true }, this._linkHover(this._element, e.link, this._lastMouseEvent), e.link.decorations = {}, Object.defineProperties(e.link.decorations, { pointerCursor: { get: () => this._currentLink?.state?.decorations.pointerCursor, set: (r) => {
      this._currentLink?.state && this._currentLink.state.decorations.pointerCursor !== r && (this._currentLink.state.decorations.pointerCursor = r, this._currentLink.state.isHovered && this._element.classList.toggle("xterm-cursor-pointer", r));
    } }, underline: { get: () => this._currentLink?.state?.decorations.underline, set: (r) => {
      this._currentLink?.state && this._currentLink?.state?.decorations.underline !== r && (this._currentLink.state.decorations.underline = r, this._currentLink.state.isHovered && this._fireUnderlineEvent(e.link, r));
    } } }), this._linkCacheDisposables.push(this._renderService.onRenderedViewportChange((r) => {
      if (!this._currentLink) return;
      let n = r.start === 0 ? 0 : r.start + 1 + this._bufferService.buffer.ydisp, o2 = this._bufferService.buffer.ydisp + 1 + r.end;
      if (this._currentLink.link.range.start.y >= n && this._currentLink.link.range.end.y <= o2 && (this._clearCurrentLink(n, o2), this._lastMouseEvent)) {
        let l = this._positionFromMouseEvent(this._lastMouseEvent, this._element, this._mouseService);
        l && this._askForLink(l, false);
      }
    })));
  }
  _linkHover(e, i, r) {
    this._currentLink?.state && (this._currentLink.state.isHovered = true, this._currentLink.state.decorations.underline && this._fireUnderlineEvent(i, true), this._currentLink.state.decorations.pointerCursor && e.classList.add("xterm-cursor-pointer")), i.hover && i.hover(r, i.text);
  }
  _fireUnderlineEvent(e, i) {
    let r = e.range, n = this._bufferService.buffer.ydisp, o2 = this._createLinkUnderlineEvent(r.start.x - 1, r.start.y - n - 1, r.end.x, r.end.y - n - 1, void 0);
    (i ? this._onShowLinkUnderline : this._onHideLinkUnderline).fire(o2);
  }
  _linkLeave(e, i, r) {
    this._currentLink?.state && (this._currentLink.state.isHovered = false, this._currentLink.state.decorations.underline && this._fireUnderlineEvent(i, false), this._currentLink.state.decorations.pointerCursor && e.classList.remove("xterm-cursor-pointer")), i.leave && i.leave(r, i.text);
  }
  _linkAtPosition(e, i) {
    let r = e.range.start.y * this._bufferService.cols + e.range.start.x, n = e.range.end.y * this._bufferService.cols + e.range.end.x, o2 = i.y * this._bufferService.cols + i.x;
    return r <= o2 && o2 <= n;
  }
  _positionFromMouseEvent(e, i, r) {
    let n = r.getCoords(e, i, this._bufferService.cols, this._bufferService.rows);
    if (n) return { x: n[0], y: n[1] + this._bufferService.buffer.ydisp };
  }
  _createLinkUnderlineEvent(e, i, r, n, o2) {
    return { x1: e, y1: i, x2: r, y2: n, cols: this._bufferService.cols, fg: o2 };
  }
};
hi = M([S(1, Dt), S(2, ce), S(3, F), S(4, lr)], hi);
function Ec(s15, t) {
  return s15.text === t.text && s15.range.start.x === t.range.start.x && s15.range.start.y === t.range.start.y && s15.range.end.x === t.range.end.x && s15.range.end.y === t.range.end.y;
}
var yn = class extends Sn {
  constructor(e = {}) {
    super(e);
    this._linkifier = this._register(new ye());
    this.browser = tn;
    this._keyDownHandled = false;
    this._keyDownSeen = false;
    this._keyPressHandled = false;
    this._unprocessedDeadKey = false;
    this._accessibilityManager = this._register(new ye());
    this._onCursorMove = this._register(new v());
    this.onCursorMove = this._onCursorMove.event;
    this._onKey = this._register(new v());
    this.onKey = this._onKey.event;
    this._onRender = this._register(new v());
    this.onRender = this._onRender.event;
    this._onSelectionChange = this._register(new v());
    this.onSelectionChange = this._onSelectionChange.event;
    this._onTitleChange = this._register(new v());
    this.onTitleChange = this._onTitleChange.event;
    this._onBell = this._register(new v());
    this.onBell = this._onBell.event;
    this._onFocus = this._register(new v());
    this._onBlur = this._register(new v());
    this._onA11yCharEmitter = this._register(new v());
    this._onA11yTabEmitter = this._register(new v());
    this._onWillOpen = this._register(new v());
    this._setup(), this._decorationService = this._instantiationService.createInstance(Tn), this._instantiationService.setService(Be, this._decorationService), this._linkProviderService = this._instantiationService.createInstance(Qr), this._instantiationService.setService(lr, this._linkProviderService), this._linkProviderService.registerLinkProvider(this._instantiationService.createInstance(wt)), this._register(this._inputHandler.onRequestBell(() => this._onBell.fire())), this._register(this._inputHandler.onRequestRefreshRows((i) => this.refresh(i?.start ?? 0, i?.end ?? this.rows - 1))), this._register(this._inputHandler.onRequestSendFocus(() => this._reportFocus())), this._register(this._inputHandler.onRequestReset(() => this.reset())), this._register(this._inputHandler.onRequestWindowsOptionsReport((i) => this._reportWindowsOptions(i))), this._register(this._inputHandler.onColor((i) => this._handleColorEvent(i))), this._register($.forward(this._inputHandler.onCursorMove, this._onCursorMove)), this._register($.forward(this._inputHandler.onTitleChange, this._onTitleChange)), this._register($.forward(this._inputHandler.onA11yChar, this._onA11yCharEmitter)), this._register($.forward(this._inputHandler.onA11yTab, this._onA11yTabEmitter)), this._register(this._bufferService.onResize((i) => this._afterResize(i.cols, i.rows))), this._register(C(() => {
      this._customKeyEventHandler = void 0, this.element?.parentNode?.removeChild(this.element);
    }));
  }
  get linkifier() {
    return this._linkifier.value;
  }
  get onFocus() {
    return this._onFocus.event;
  }
  get onBlur() {
    return this._onBlur.event;
  }
  get onA11yChar() {
    return this._onA11yCharEmitter.event;
  }
  get onA11yTab() {
    return this._onA11yTabEmitter.event;
  }
  get onWillOpen() {
    return this._onWillOpen.event;
  }
  _handleColorEvent(e) {
    if (this._themeService) for (let i of e) {
      let r, n = "";
      switch (i.index) {
        case 256:
          r = "foreground", n = "10";
          break;
        case 257:
          r = "background", n = "11";
          break;
        case 258:
          r = "cursor", n = "12";
          break;
        default:
          r = "ansi", n = "4;" + i.index;
      }
      switch (i.type) {
        case 0:
          let o2 = U.toColorRGB(r === "ansi" ? this._themeService.colors.ansi[i.index] : this._themeService.colors[r]);
          this.coreService.triggerDataEvent(`${b.ESC}]${n};${ml(o2)}${fs.ST}`);
          break;
        case 1:
          if (r === "ansi") this._themeService.modifyColors((l) => l.ansi[i.index] = j.toColor(...i.color));
          else {
            let l = r;
            this._themeService.modifyColors((a) => a[l] = j.toColor(...i.color));
          }
          break;
        case 2:
          this._themeService.restoreColor(i.index);
          break;
      }
    }
  }
  _setup() {
    super._setup(), this._customKeyEventHandler = void 0;
  }
  get buffer() {
    return this.buffers.active;
  }
  focus() {
    this.textarea && this.textarea.focus({ preventScroll: true });
  }
  _handleScreenReaderModeOptionChange(e) {
    e ? !this._accessibilityManager.value && this._renderService && (this._accessibilityManager.value = this._instantiationService.createInstance(Tt, this)) : this._accessibilityManager.clear();
  }
  _handleTextAreaFocus(e) {
    this.coreService.decPrivateModes.sendFocus && this.coreService.triggerDataEvent(b.ESC + "[I"), this.element.classList.add("focus"), this._showCursor(), this._onFocus.fire();
  }
  blur() {
    return this.textarea?.blur();
  }
  _handleTextAreaBlur() {
    this.textarea.value = "", this.refresh(this.buffer.y, this.buffer.y), this.coreService.decPrivateModes.sendFocus && this.coreService.triggerDataEvent(b.ESC + "[O"), this.element.classList.remove("focus"), this._onBlur.fire();
  }
  _syncTextArea() {
    if (!this.textarea || !this.buffer.isCursorInViewport || this._compositionHelper.isComposing || !this._renderService) return;
    let e = this.buffer.ybase + this.buffer.y, i = this.buffer.lines.get(e);
    if (!i) return;
    let r = Math.min(this.buffer.x, this.cols - 1), n = this._renderService.dimensions.css.cell.height, o2 = i.getWidth(r), l = this._renderService.dimensions.css.cell.width * o2, a = this.buffer.y * this._renderService.dimensions.css.cell.height, u = r * this._renderService.dimensions.css.cell.width;
    this.textarea.style.left = u + "px", this.textarea.style.top = a + "px", this.textarea.style.width = l + "px", this.textarea.style.height = n + "px", this.textarea.style.lineHeight = n + "px", this.textarea.style.zIndex = "-5";
  }
  _initGlobal() {
    this._bindKeys(), this._register(L(this.element, "copy", (i) => {
      this.hasSelection() && Vs(i, this._selectionService);
    }));
    let e = (i) => qs(i, this.textarea, this.coreService, this.optionsService);
    this._register(L(this.textarea, "paste", e)), this._register(L(this.element, "paste", e)), Ss ? this._register(L(this.element, "mousedown", (i) => {
      i.button === 2 && Pn(i, this.textarea, this.screenElement, this._selectionService, this.options.rightClickSelectsWord);
    })) : this._register(L(this.element, "contextmenu", (i) => {
      Pn(i, this.textarea, this.screenElement, this._selectionService, this.options.rightClickSelectsWord);
    })), Bi && this._register(L(this.element, "auxclick", (i) => {
      i.button === 1 && Mn(i, this.textarea, this.screenElement);
    }));
  }
  _bindKeys() {
    this._register(L(this.textarea, "keyup", (e) => this._keyUp(e), true)), this._register(L(this.textarea, "keydown", (e) => this._keyDown(e), true)), this._register(L(this.textarea, "keypress", (e) => this._keyPress(e), true)), this._register(L(this.textarea, "compositionstart", () => this._compositionHelper.compositionstart())), this._register(L(this.textarea, "compositionupdate", (e) => this._compositionHelper.compositionupdate(e))), this._register(L(this.textarea, "compositionend", () => this._compositionHelper.compositionend())), this._register(L(this.textarea, "input", (e) => this._inputEvent(e), true)), this._register(this.onRender(() => this._compositionHelper.updateCompositionElements()));
  }
  open(e) {
    if (!e) throw new Error("Terminal requires a parent element.");
    if (e.isConnected || this._logService.debug("Terminal.open was called on an element that was not attached to the DOM"), this.element?.ownerDocument.defaultView && this._coreBrowserService) {
      this.element.ownerDocument.defaultView !== this._coreBrowserService.window && (this._coreBrowserService.window = this.element.ownerDocument.defaultView);
      return;
    }
    this._document = e.ownerDocument, this.options.documentOverride && this.options.documentOverride instanceof Document && (this._document = this.optionsService.rawOptions.documentOverride), this.element = this._document.createElement("div"), this.element.dir = "ltr", this.element.classList.add("terminal"), this.element.classList.add("xterm"), e.appendChild(this.element);
    let i = this._document.createDocumentFragment();
    this._viewportElement = this._document.createElement("div"), this._viewportElement.classList.add("xterm-viewport"), i.appendChild(this._viewportElement), this.screenElement = this._document.createElement("div"), this.screenElement.classList.add("xterm-screen"), this._register(L(this.screenElement, "mousemove", (o2) => this.updateCursorStyle(o2))), this._helperContainer = this._document.createElement("div"), this._helperContainer.classList.add("xterm-helpers"), this.screenElement.appendChild(this._helperContainer), i.appendChild(this.screenElement);
    let r = this.textarea = this._document.createElement("textarea");
    this.textarea.classList.add("xterm-helper-textarea"), this.textarea.setAttribute("aria-label", mi.get()), Ts || this.textarea.setAttribute("aria-multiline", "false"), this.textarea.setAttribute("autocorrect", "off"), this.textarea.setAttribute("autocapitalize", "off"), this.textarea.setAttribute("spellcheck", "false"), this.textarea.tabIndex = 0, this._register(this.optionsService.onSpecificOptionChange("disableStdin", () => r.readOnly = this.optionsService.rawOptions.disableStdin)), this.textarea.readOnly = this.optionsService.rawOptions.disableStdin, this._coreBrowserService = this._register(this._instantiationService.createInstance(Jr, this.textarea, e.ownerDocument.defaultView ?? window, this._document ?? typeof window < "u" ? window.document : null)), this._instantiationService.setService(ae, this._coreBrowserService), this._register(L(this.textarea, "focus", (o2) => this._handleTextAreaFocus(o2))), this._register(L(this.textarea, "blur", () => this._handleTextAreaBlur())), this._helperContainer.appendChild(this.textarea), this._charSizeService = this._instantiationService.createInstance(jt, this._document, this._helperContainer), this._instantiationService.setService(nt, this._charSizeService), this._themeService = this._instantiationService.createInstance(ti), this._instantiationService.setService(Re, this._themeService), this._characterJoinerService = this._instantiationService.createInstance(ct), this._instantiationService.setService(or, this._characterJoinerService), this._renderService = this._register(this._instantiationService.createInstance(Qt, this.rows, this.screenElement)), this._instantiationService.setService(ce, this._renderService), this._register(this._renderService.onRenderedViewportChange((o2) => this._onRender.fire(o2))), this.onResize((o2) => this._renderService.resize(o2.cols, o2.rows)), this._compositionView = this._document.createElement("div"), this._compositionView.classList.add("composition-view"), this._compositionHelper = this._instantiationService.createInstance($t, this.textarea, this._compositionView), this._helperContainer.appendChild(this._compositionView), this._mouseService = this._instantiationService.createInstance(Xt), this._instantiationService.setService(Dt, this._mouseService);
    let n = this._linkifier.value = this._register(this._instantiationService.createInstance(hi, this.screenElement));
    this.element.appendChild(i);
    try {
      this._onWillOpen.fire(this.element);
    } catch {
    }
    this._renderService.hasRenderer() || this._renderService.setRenderer(this._createRenderer()), this._register(this.onCursorMove(() => {
      this._renderService.handleCursorMove(), this._syncTextArea();
    })), this._register(this.onResize(() => this._renderService.handleResize(this.cols, this.rows))), this._register(this.onBlur(() => this._renderService.handleBlur())), this._register(this.onFocus(() => this._renderService.handleFocus())), this._viewport = this._register(this._instantiationService.createInstance(zt, this.element, this.screenElement)), this._register(this._viewport.onRequestScrollLines((o2) => {
      super.scrollLines(o2, false), this.refresh(0, this.rows - 1);
    })), this._selectionService = this._register(this._instantiationService.createInstance(ei, this.element, this.screenElement, n)), this._instantiationService.setService(Qs, this._selectionService), this._register(this._selectionService.onRequestScrollLines((o2) => this.scrollLines(o2.amount, o2.suppressScrollEvent))), this._register(this._selectionService.onSelectionChange(() => this._onSelectionChange.fire())), this._register(this._selectionService.onRequestRedraw((o2) => this._renderService.handleSelectionChanged(o2.start, o2.end, o2.columnSelectMode))), this._register(this._selectionService.onLinuxMouseSelection((o2) => {
      this.textarea.value = o2, this.textarea.focus(), this.textarea.select();
    })), this._register($.any(this._onScroll.event, this._inputHandler.onScroll)(() => {
      this._selectionService.refresh(), this._viewport?.queueSync();
    })), this._register(this._instantiationService.createInstance(Gt, this.screenElement)), this._register(L(this.element, "mousedown", (o2) => this._selectionService.handleMouseDown(o2))), this.coreMouseService.areMouseEventsActive ? (this._selectionService.disable(), this.element.classList.add("enable-mouse-events")) : this._selectionService.enable(), this.options.screenReaderMode && (this._accessibilityManager.value = this._instantiationService.createInstance(Tt, this)), this._register(this.optionsService.onSpecificOptionChange("screenReaderMode", (o2) => this._handleScreenReaderModeOptionChange(o2))), this.options.overviewRuler.width && (this._overviewRulerRenderer = this._register(this._instantiationService.createInstance(bt, this._viewportElement, this.screenElement))), this.optionsService.onSpecificOptionChange("overviewRuler", (o2) => {
      !this._overviewRulerRenderer && o2 && this._viewportElement && this.screenElement && (this._overviewRulerRenderer = this._register(this._instantiationService.createInstance(bt, this._viewportElement, this.screenElement)));
    }), this._charSizeService.measure(), this.refresh(0, this.rows - 1), this._initGlobal(), this.bindMouse();
  }
  _createRenderer() {
    return this._instantiationService.createInstance(Yt, this, this._document, this.element, this.screenElement, this._viewportElement, this._helperContainer, this.linkifier);
  }
  bindMouse() {
    let e = this, i = this.element;
    function r(l) {
      let a = e._mouseService.getMouseReportCoords(l, e.screenElement);
      if (!a) return false;
      let u, h3;
      switch (l.overrideType || l.type) {
        case "mousemove":
          h3 = 32, l.buttons === void 0 ? (u = 3, l.button !== void 0 && (u = l.button < 3 ? l.button : 3)) : u = l.buttons & 1 ? 0 : l.buttons & 4 ? 1 : l.buttons & 2 ? 2 : 3;
          break;
        case "mouseup":
          h3 = 0, u = l.button < 3 ? l.button : 3;
          break;
        case "mousedown":
          h3 = 1, u = l.button < 3 ? l.button : 3;
          break;
        case "wheel":
          if (e._customWheelEventHandler && e._customWheelEventHandler(l) === false) return false;
          let c = l.deltaY;
          if (c === 0 || e.coreMouseService.consumeWheelEvent(l, e._renderService?.dimensions?.device?.cell?.height, e._coreBrowserService?.dpr) === 0) return false;
          h3 = c < 0 ? 0 : 1, u = 4;
          break;
        default:
          return false;
      }
      return h3 === void 0 || u === void 0 || u > 4 ? false : e.coreMouseService.triggerMouseEvent({ col: a.col, row: a.row, x: a.x, y: a.y, button: u, action: h3, ctrl: l.ctrlKey, alt: l.altKey, shift: l.shiftKey });
    }
    let n = { mouseup: null, wheel: null, mousedrag: null, mousemove: null }, o2 = { mouseup: (l) => (r(l), l.buttons || (this._document.removeEventListener("mouseup", n.mouseup), n.mousedrag && this._document.removeEventListener("mousemove", n.mousedrag)), this.cancel(l)), wheel: (l) => (r(l), this.cancel(l, true)), mousedrag: (l) => {
      l.buttons && r(l);
    }, mousemove: (l) => {
      l.buttons || r(l);
    } };
    this._register(this.coreMouseService.onProtocolChange((l) => {
      l ? (this.optionsService.rawOptions.logLevel === "debug" && this._logService.debug("Binding to mouse events:", this.coreMouseService.explainEvents(l)), this.element.classList.add("enable-mouse-events"), this._selectionService.disable()) : (this._logService.debug("Unbinding from mouse events."), this.element.classList.remove("enable-mouse-events"), this._selectionService.enable()), l & 8 ? n.mousemove || (i.addEventListener("mousemove", o2.mousemove), n.mousemove = o2.mousemove) : (i.removeEventListener("mousemove", n.mousemove), n.mousemove = null), l & 16 ? n.wheel || (i.addEventListener("wheel", o2.wheel, { passive: false }), n.wheel = o2.wheel) : (i.removeEventListener("wheel", n.wheel), n.wheel = null), l & 2 ? n.mouseup || (n.mouseup = o2.mouseup) : (this._document.removeEventListener("mouseup", n.mouseup), n.mouseup = null), l & 4 ? n.mousedrag || (n.mousedrag = o2.mousedrag) : (this._document.removeEventListener("mousemove", n.mousedrag), n.mousedrag = null);
    })), this.coreMouseService.activeProtocol = this.coreMouseService.activeProtocol, this._register(L(i, "mousedown", (l) => {
      if (l.preventDefault(), this.focus(), !(!this.coreMouseService.areMouseEventsActive || this._selectionService.shouldForceSelection(l))) return r(l), n.mouseup && this._document.addEventListener("mouseup", n.mouseup), n.mousedrag && this._document.addEventListener("mousemove", n.mousedrag), this.cancel(l);
    })), this._register(L(i, "wheel", (l) => {
      if (!n.wheel) {
        if (this._customWheelEventHandler && this._customWheelEventHandler(l) === false) return false;
        if (!this.buffer.hasScrollback) {
          if (l.deltaY === 0) return false;
          if (e.coreMouseService.consumeWheelEvent(l, e._renderService?.dimensions?.device?.cell?.height, e._coreBrowserService?.dpr) === 0) return this.cancel(l, true);
          let h3 = b.ESC + (this.coreService.decPrivateModes.applicationCursorKeys ? "O" : "[") + (l.deltaY < 0 ? "A" : "B");
          return this.coreService.triggerDataEvent(h3, true), this.cancel(l, true);
        }
      }
    }, { passive: false }));
  }
  refresh(e, i) {
    this._renderService?.refreshRows(e, i);
  }
  updateCursorStyle(e) {
    this._selectionService?.shouldColumnSelect(e) ? this.element.classList.add("column-select") : this.element.classList.remove("column-select");
  }
  _showCursor() {
    this.coreService.isCursorInitialized || (this.coreService.isCursorInitialized = true, this.refresh(this.buffer.y, this.buffer.y));
  }
  scrollLines(e, i) {
    this._viewport ? this._viewport.scrollLines(e) : super.scrollLines(e, i), this.refresh(0, this.rows - 1);
  }
  scrollPages(e) {
    this.scrollLines(e * (this.rows - 1));
  }
  scrollToTop() {
    this.scrollLines(-this._bufferService.buffer.ydisp);
  }
  scrollToBottom(e) {
    e && this._viewport ? this._viewport.scrollToLine(this.buffer.ybase, true) : this.scrollLines(this._bufferService.buffer.ybase - this._bufferService.buffer.ydisp);
  }
  scrollToLine(e) {
    let i = e - this._bufferService.buffer.ydisp;
    i !== 0 && this.scrollLines(i);
  }
  paste(e) {
    Cn(e, this.textarea, this.coreService, this.optionsService);
  }
  attachCustomKeyEventHandler(e) {
    this._customKeyEventHandler = e;
  }
  attachCustomWheelEventHandler(e) {
    this._customWheelEventHandler = e;
  }
  registerLinkProvider(e) {
    return this._linkProviderService.registerLinkProvider(e);
  }
  registerCharacterJoiner(e) {
    if (!this._characterJoinerService) throw new Error("Terminal must be opened first");
    let i = this._characterJoinerService.register(e);
    return this.refresh(0, this.rows - 1), i;
  }
  deregisterCharacterJoiner(e) {
    if (!this._characterJoinerService) throw new Error("Terminal must be opened first");
    this._characterJoinerService.deregister(e) && this.refresh(0, this.rows - 1);
  }
  get markers() {
    return this.buffer.markers;
  }
  registerMarker(e) {
    return this.buffer.addMarker(this.buffer.ybase + this.buffer.y + e);
  }
  registerDecoration(e) {
    return this._decorationService.registerDecoration(e);
  }
  hasSelection() {
    return this._selectionService ? this._selectionService.hasSelection : false;
  }
  select(e, i, r) {
    this._selectionService.setSelection(e, i, r);
  }
  getSelection() {
    return this._selectionService ? this._selectionService.selectionText : "";
  }
  getSelectionPosition() {
    if (!(!this._selectionService || !this._selectionService.hasSelection)) return { start: { x: this._selectionService.selectionStart[0], y: this._selectionService.selectionStart[1] }, end: { x: this._selectionService.selectionEnd[0], y: this._selectionService.selectionEnd[1] } };
  }
  clearSelection() {
    this._selectionService?.clearSelection();
  }
  selectAll() {
    this._selectionService?.selectAll();
  }
  selectLines(e, i) {
    this._selectionService?.selectLines(e, i);
  }
  _keyDown(e) {
    if (this._keyDownHandled = false, this._keyDownSeen = true, this._customKeyEventHandler && this._customKeyEventHandler(e) === false) return false;
    let i = this.browser.isMac && this.options.macOptionIsMeta && e.altKey;
    if (!i && !this._compositionHelper.keydown(e)) return this.options.scrollOnUserInput && this.buffer.ybase !== this.buffer.ydisp && this.scrollToBottom(true), false;
    !i && (e.key === "Dead" || e.key === "AltGraph") && (this._unprocessedDeadKey = true);
    let r = Il(e, this.coreService.decPrivateModes.applicationCursorKeys, this.browser.isMac, this.options.macOptionIsMeta);
    if (this.updateCursorStyle(e), r.type === 3 || r.type === 2) {
      let n = this.rows - 1;
      return this.scrollLines(r.type === 2 ? -n : n), this.cancel(e, true);
    }
    if (r.type === 1 && this.selectAll(), this._isThirdLevelShift(this.browser, e) || (r.cancel && this.cancel(e, true), !r.key) || e.key && !e.ctrlKey && !e.altKey && !e.metaKey && e.key.length === 1 && e.key.charCodeAt(0) >= 65 && e.key.charCodeAt(0) <= 90) return true;
    if (this._unprocessedDeadKey) return this._unprocessedDeadKey = false, true;
    if ((r.key === b.ETX || r.key === b.CR) && (this.textarea.value = ""), this._onKey.fire({ key: r.key, domEvent: e }), this._showCursor(), this.coreService.triggerDataEvent(r.key, true), !this.optionsService.rawOptions.screenReaderMode || e.altKey || e.ctrlKey) return this.cancel(e, true);
    this._keyDownHandled = true;
  }
  _isThirdLevelShift(e, i) {
    let r = e.isMac && !this.options.macOptionIsMeta && i.altKey && !i.ctrlKey && !i.metaKey || e.isWindows && i.altKey && i.ctrlKey && !i.metaKey || e.isWindows && i.getModifierState("AltGraph");
    return i.type === "keypress" ? r : r && (!i.keyCode || i.keyCode > 47);
  }
  _keyUp(e) {
    this._keyDownSeen = false, !(this._customKeyEventHandler && this._customKeyEventHandler(e) === false) && (Tc(e) || this.focus(), this.updateCursorStyle(e), this._keyPressHandled = false);
  }
  _keyPress(e) {
    let i;
    if (this._keyPressHandled = false, this._keyDownHandled || this._customKeyEventHandler && this._customKeyEventHandler(e) === false) return false;
    if (this.cancel(e), e.charCode) i = e.charCode;
    else if (e.which === null || e.which === void 0) i = e.keyCode;
    else if (e.which !== 0 && e.charCode !== 0) i = e.which;
    else return false;
    return !i || (e.altKey || e.ctrlKey || e.metaKey) && !this._isThirdLevelShift(this.browser, e) ? false : (i = String.fromCharCode(i), this._onKey.fire({ key: i, domEvent: e }), this._showCursor(), this.coreService.triggerDataEvent(i, true), this._keyPressHandled = true, this._unprocessedDeadKey = false, true);
  }
  _inputEvent(e) {
    if (e.data && e.inputType === "insertText" && (!e.composed || !this._keyDownSeen) && !this.optionsService.rawOptions.screenReaderMode) {
      if (this._keyPressHandled) return false;
      this._unprocessedDeadKey = false;
      let i = e.data;
      return this.coreService.triggerDataEvent(i, true), this.cancel(e), true;
    }
    return false;
  }
  resize(e, i) {
    if (e === this.cols && i === this.rows) {
      this._charSizeService && !this._charSizeService.hasValidSize && this._charSizeService.measure();
      return;
    }
    super.resize(e, i);
  }
  _afterResize(e, i) {
    this._charSizeService?.measure();
  }
  clear() {
    if (!(this.buffer.ybase === 0 && this.buffer.y === 0)) {
      this.buffer.clearAllMarkers(), this.buffer.lines.set(0, this.buffer.lines.get(this.buffer.ybase + this.buffer.y)), this.buffer.lines.length = 1, this.buffer.ydisp = 0, this.buffer.ybase = 0, this.buffer.y = 0;
      for (let e = 1; e < this.rows; e++) this.buffer.lines.push(this.buffer.getBlankLine(X));
      this._onScroll.fire({ position: this.buffer.ydisp }), this.refresh(0, this.rows - 1);
    }
  }
  reset() {
    this.options.rows = this.rows, this.options.cols = this.cols;
    let e = this._customKeyEventHandler;
    this._setup(), super.reset(), this._selectionService?.reset(), this._decorationService.reset(), this._customKeyEventHandler = e, this.refresh(0, this.rows - 1);
  }
  clearTextureAtlas() {
    this._renderService?.clearTextureAtlas();
  }
  _reportFocus() {
    this.element?.classList.contains("focus") ? this.coreService.triggerDataEvent(b.ESC + "[I") : this.coreService.triggerDataEvent(b.ESC + "[O");
  }
  _reportWindowsOptions(e) {
    if (this._renderService) switch (e) {
      case 0:
        let i = this._renderService.dimensions.css.canvas.width.toFixed(0), r = this._renderService.dimensions.css.canvas.height.toFixed(0);
        this.coreService.triggerDataEvent(`${b.ESC}[4;${r};${i}t`);
        break;
      case 1:
        let n = this._renderService.dimensions.css.cell.width.toFixed(0), o2 = this._renderService.dimensions.css.cell.height.toFixed(0);
        this.coreService.triggerDataEvent(`${b.ESC}[6;${o2};${n}t`);
        break;
    }
  }
  cancel(e, i) {
    if (!(!this.options.cancelEvents && !i)) return e.preventDefault(), e.stopPropagation(), false;
  }
};
function Tc(s15) {
  return s15.keyCode === 16 || s15.keyCode === 17 || s15.keyCode === 18;
}
var xn = class {
  constructor() {
    this._addons = [];
  }
  dispose() {
    for (let t = this._addons.length - 1; t >= 0; t--) this._addons[t].instance.dispose();
  }
  loadAddon(t, e) {
    let i = { instance: e, dispose: e.dispose, isDisposed: false };
    this._addons.push(i), e.dispose = () => this._wrappedAddonDispose(i), e.activate(t);
  }
  _wrappedAddonDispose(t) {
    if (t.isDisposed) return;
    let e = -1;
    for (let i = 0; i < this._addons.length; i++) if (this._addons[i] === t) {
      e = i;
      break;
    }
    if (e === -1) throw new Error("Could not dispose an addon that has not been loaded");
    t.isDisposed = true, t.dispose.apply(t.instance), this._addons.splice(e, 1);
  }
};
var wn = class {
  constructor(t) {
    this._line = t;
  }
  get isWrapped() {
    return this._line.isWrapped;
  }
  get length() {
    return this._line.length;
  }
  getCell(t, e) {
    if (!(t < 0 || t >= this._line.length)) return e ? (this._line.loadCell(t, e), e) : this._line.loadCell(t, new q());
  }
  translateToString(t, e, i) {
    return this._line.translateToString(t, e, i);
  }
};
var Ji = class {
  constructor(t, e) {
    this._buffer = t;
    this.type = e;
  }
  init(t) {
    return this._buffer = t, this;
  }
  get cursorY() {
    return this._buffer.y;
  }
  get cursorX() {
    return this._buffer.x;
  }
  get viewportY() {
    return this._buffer.ydisp;
  }
  get baseY() {
    return this._buffer.ybase;
  }
  get length() {
    return this._buffer.lines.length;
  }
  getLine(t) {
    let e = this._buffer.lines.get(t);
    if (e) return new wn(e);
  }
  getNullCell() {
    return new q();
  }
};
var Dn = class extends D {
  constructor(e) {
    super();
    this._core = e;
    this._onBufferChange = this._register(new v());
    this.onBufferChange = this._onBufferChange.event;
    this._normal = new Ji(this._core.buffers.normal, "normal"), this._alternate = new Ji(this._core.buffers.alt, "alternate"), this._core.buffers.onBufferActivate(() => this._onBufferChange.fire(this.active));
  }
  get active() {
    if (this._core.buffers.active === this._core.buffers.normal) return this.normal;
    if (this._core.buffers.active === this._core.buffers.alt) return this.alternate;
    throw new Error("Active buffer is neither normal nor alternate");
  }
  get normal() {
    return this._normal.init(this._core.buffers.normal);
  }
  get alternate() {
    return this._alternate.init(this._core.buffers.alt);
  }
};
var Rn = class {
  constructor(t) {
    this._core = t;
  }
  registerCsiHandler(t, e) {
    return this._core.registerCsiHandler(t, (i) => e(i.toArray()));
  }
  addCsiHandler(t, e) {
    return this.registerCsiHandler(t, e);
  }
  registerDcsHandler(t, e) {
    return this._core.registerDcsHandler(t, (i, r) => e(i, r.toArray()));
  }
  addDcsHandler(t, e) {
    return this.registerDcsHandler(t, e);
  }
  registerEscHandler(t, e) {
    return this._core.registerEscHandler(t, e);
  }
  addEscHandler(t, e) {
    return this.registerEscHandler(t, e);
  }
  registerOscHandler(t, e) {
    return this._core.registerOscHandler(t, e);
  }
  addOscHandler(t, e) {
    return this.registerOscHandler(t, e);
  }
};
var Ln = class {
  constructor(t) {
    this._core = t;
  }
  register(t) {
    this._core.unicodeService.register(t);
  }
  get versions() {
    return this._core.unicodeService.versions;
  }
  get activeVersion() {
    return this._core.unicodeService.activeVersion;
  }
  set activeVersion(t) {
    this._core.unicodeService.activeVersion = t;
  }
};
var Ic = ["cols", "rows"];
var Ue = 0;
var Dl = class extends D {
  constructor(t) {
    super(), this._core = this._register(new yn(t)), this._addonManager = this._register(new xn()), this._publicOptions = { ...this._core.options };
    let e = (r) => this._core.options[r], i = (r, n) => {
      this._checkReadonlyOptions(r), this._core.options[r] = n;
    };
    for (let r in this._core.options) {
      let n = { get: e.bind(this, r), set: i.bind(this, r) };
      Object.defineProperty(this._publicOptions, r, n);
    }
  }
  _checkReadonlyOptions(t) {
    if (Ic.includes(t)) throw new Error(`Option "${t}" can only be set in the constructor`);
  }
  _checkProposedApi() {
    if (!this._core.optionsService.rawOptions.allowProposedApi) throw new Error("You must set the allowProposedApi option to true to use proposed API");
  }
  get onBell() {
    return this._core.onBell;
  }
  get onBinary() {
    return this._core.onBinary;
  }
  get onCursorMove() {
    return this._core.onCursorMove;
  }
  get onData() {
    return this._core.onData;
  }
  get onKey() {
    return this._core.onKey;
  }
  get onLineFeed() {
    return this._core.onLineFeed;
  }
  get onRender() {
    return this._core.onRender;
  }
  get onResize() {
    return this._core.onResize;
  }
  get onScroll() {
    return this._core.onScroll;
  }
  get onSelectionChange() {
    return this._core.onSelectionChange;
  }
  get onTitleChange() {
    return this._core.onTitleChange;
  }
  get onWriteParsed() {
    return this._core.onWriteParsed;
  }
  get element() {
    return this._core.element;
  }
  get parser() {
    return this._parser || (this._parser = new Rn(this._core)), this._parser;
  }
  get unicode() {
    return this._checkProposedApi(), new Ln(this._core);
  }
  get textarea() {
    return this._core.textarea;
  }
  get rows() {
    return this._core.rows;
  }
  get cols() {
    return this._core.cols;
  }
  get buffer() {
    return this._buffer || (this._buffer = this._register(new Dn(this._core))), this._buffer;
  }
  get markers() {
    return this._checkProposedApi(), this._core.markers;
  }
  get modes() {
    let t = this._core.coreService.decPrivateModes, e = "none";
    switch (this._core.coreMouseService.activeProtocol) {
      case "X10":
        e = "x10";
        break;
      case "VT200":
        e = "vt200";
        break;
      case "DRAG":
        e = "drag";
        break;
      case "ANY":
        e = "any";
        break;
    }
    return { applicationCursorKeysMode: t.applicationCursorKeys, applicationKeypadMode: t.applicationKeypad, bracketedPasteMode: t.bracketedPasteMode, insertMode: this._core.coreService.modes.insertMode, mouseTrackingMode: e, originMode: t.origin, reverseWraparoundMode: t.reverseWraparound, sendFocusMode: t.sendFocus, synchronizedOutputMode: t.synchronizedOutput, wraparoundMode: t.wraparound };
  }
  get options() {
    return this._publicOptions;
  }
  set options(t) {
    for (let e in t) this._publicOptions[e] = t[e];
  }
  blur() {
    this._core.blur();
  }
  focus() {
    this._core.focus();
  }
  input(t, e = true) {
    this._core.input(t, e);
  }
  resize(t, e) {
    this._verifyIntegers(t, e), this._core.resize(t, e);
  }
  open(t) {
    this._core.open(t);
  }
  attachCustomKeyEventHandler(t) {
    this._core.attachCustomKeyEventHandler(t);
  }
  attachCustomWheelEventHandler(t) {
    this._core.attachCustomWheelEventHandler(t);
  }
  registerLinkProvider(t) {
    return this._core.registerLinkProvider(t);
  }
  registerCharacterJoiner(t) {
    return this._checkProposedApi(), this._core.registerCharacterJoiner(t);
  }
  deregisterCharacterJoiner(t) {
    this._checkProposedApi(), this._core.deregisterCharacterJoiner(t);
  }
  registerMarker(t = 0) {
    return this._verifyIntegers(t), this._core.registerMarker(t);
  }
  registerDecoration(t) {
    return this._checkProposedApi(), this._verifyPositiveIntegers(t.x ?? 0, t.width ?? 0, t.height ?? 0), this._core.registerDecoration(t);
  }
  hasSelection() {
    return this._core.hasSelection();
  }
  select(t, e, i) {
    this._verifyIntegers(t, e, i), this._core.select(t, e, i);
  }
  getSelection() {
    return this._core.getSelection();
  }
  getSelectionPosition() {
    return this._core.getSelectionPosition();
  }
  clearSelection() {
    this._core.clearSelection();
  }
  selectAll() {
    this._core.selectAll();
  }
  selectLines(t, e) {
    this._verifyIntegers(t, e), this._core.selectLines(t, e);
  }
  dispose() {
    super.dispose();
  }
  scrollLines(t) {
    this._verifyIntegers(t), this._core.scrollLines(t);
  }
  scrollPages(t) {
    this._verifyIntegers(t), this._core.scrollPages(t);
  }
  scrollToTop() {
    this._core.scrollToTop();
  }
  scrollToBottom() {
    this._core.scrollToBottom();
  }
  scrollToLine(t) {
    this._verifyIntegers(t), this._core.scrollToLine(t);
  }
  clear() {
    this._core.clear();
  }
  write(t, e) {
    this._core.write(t, e);
  }
  writeln(t, e) {
    this._core.write(t), this._core.write(`\r
`, e);
  }
  paste(t) {
    this._core.paste(t);
  }
  refresh(t, e) {
    this._verifyIntegers(t, e), this._core.refresh(t, e);
  }
  reset() {
    this._core.reset();
  }
  clearTextureAtlas() {
    this._core.clearTextureAtlas();
  }
  loadAddon(t) {
    this._addonManager.loadAddon(this, t);
  }
  static get strings() {
    return { get promptLabel() {
      return mi.get();
    }, set promptLabel(t) {
      mi.set(t);
    }, get tooMuchOutput() {
      return _i.get();
    }, set tooMuchOutput(t) {
      _i.set(t);
    } };
  }
  _verifyIntegers(...t) {
    for (Ue of t) if (Ue === 1 / 0 || isNaN(Ue) || Ue % 1 !== 0) throw new Error("This API only accepts integers");
  }
  _verifyPositiveIntegers(...t) {
    for (Ue of t) if (Ue && (Ue === 1 / 0 || isNaN(Ue) || Ue % 1 !== 0 || Ue < 0)) throw new Error("This API only accepts positive integers");
  }
};

// ../../../../../../node_modules/@xterm/addon-fit/lib/addon-fit.mjs
var h2 = 2;
var _ = 1;
var o = class {
  activate(e) {
    this._terminal = e;
  }
  dispose() {
  }
  fit() {
    let e = this.proposeDimensions();
    if (!e || !this._terminal || isNaN(e.cols) || isNaN(e.rows)) return;
    let t = this._terminal._core;
    (this._terminal.rows !== e.rows || this._terminal.cols !== e.cols) && (t._renderService.clear(), this._terminal.resize(e.cols, e.rows));
  }
  proposeDimensions() {
    if (!this._terminal || !this._terminal.element || !this._terminal.element.parentElement) return;
    let t = this._terminal._core._renderService.dimensions;
    if (t.css.cell.width === 0 || t.css.cell.height === 0) return;
    let s15 = this._terminal.options.scrollback === 0 ? 0 : this._terminal.options.overviewRuler?.width || 14, r = window.getComputedStyle(this._terminal.element.parentElement), l = parseInt(r.getPropertyValue("height")), a = Math.max(0, parseInt(r.getPropertyValue("width"))), i = window.getComputedStyle(this._terminal.element), n = { top: parseInt(i.getPropertyValue("padding-top")), bottom: parseInt(i.getPropertyValue("padding-bottom")), right: parseInt(i.getPropertyValue("padding-right")), left: parseInt(i.getPropertyValue("padding-left")) }, m = n.top + n.bottom, d = n.right + n.left, c = l - m, p = a - d - s15;
    return { cols: Math.max(h2, Math.floor(p / t.css.cell.width)), rows: Math.max(_, Math.floor(c / t.css.cell.height)) };
  }
};

// web/agentflow/js/seatinput.ts
var ENTER_GAP_MS = 250;
function sendLinePaced(send2, text, gapMs = ENTER_GAP_MS, later = (fn2, ms2) => void setTimeout(fn2, ms2)) {
  if (text !== "") send2(text);
  later(() => send2("\r"), gapMs);
}

// web/agentflow/js/seatterminal.ts
var encoder = new TextEncoder();
var createSeatTerminal = (host, url, onStatus) => new XtermSeatTerminal(host, url, onStatus);
function theme() {
  const s15 = getComputedStyle(document.documentElement);
  return {
    background: s15.getPropertyValue("--color-bg").trim(),
    foreground: s15.getPropertyValue("--color-text").trim(),
    cursor: s15.getPropertyValue("--color-primary").trim(),
    selectionBackground: s15.getPropertyValue("--color-primary-tint").trim()
  };
}
var XtermSeatTerminal = class {
  constructor(host, url, onStatus) {
    this.host = host;
    this.onStatus = onStatus;
    this.ws = null;
    this.status = "disconnected";
    this.disposed = false;
    this.term = new Dl({
      convertEol: false,
      cursorBlink: true,
      fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, "Liberation Mono", monospace',
      fontSize: 13,
      scrollback: 5e3,
      // The program colours its text for a dark terminal; this raises any colour that would be hard
      // to read on the page's own background (the light theme) to a readable contrast.
      minimumContrastRatio: 4.5,
      theme: theme()
    });
    this.fit = new o();
    this.term.loadAddon(this.fit);
    this.term.open(host);
    this.safeFit();
    this.observer = new ResizeObserver(() => this.resize());
    this.observer.observe(host);
    this.term.onData((data) => {
      if (this.status === "connected") this.sendBytes(data);
    });
    this.connect(url);
  }
  connect(url) {
    this.setStatus("connecting");
    let socket;
    try {
      socket = new WebSocket(url);
    } catch {
      this.setStatus("error", "unable to open the seat terminal");
      return;
    }
    socket.binaryType = "arraybuffer";
    this.ws = socket;
    socket.onopen = () => {
      this.safeFit();
      this.resize();
    };
    socket.onmessage = (ev) => {
      if (typeof ev.data === "string") this.handleControl(ev.data);
      else this.term.write(new Uint8Array(ev.data));
    };
    socket.onerror = () => {
      if (this.status !== "connected") this.setStatus("error", "terminal socket error");
    };
    socket.onclose = () => {
      if (this.ws === socket) this.ws = null;
      if (this.status !== "error") this.setStatus("disconnected");
    };
  }
  sendBytes(data) {
    if (this.ws && this.ws.readyState === WebSocket.OPEN) this.ws.send(encoder.encode(data));
  }
  sendLine(text) {
    sendLinePaced((data) => this.sendBytes(data), text);
    this.term.focus();
  }
  resize() {
    if (this.disposed) return;
    this.safeFit();
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify({ type: "resize", cols: this.term.cols, rows: this.term.rows }));
    }
  }
  disconnect() {
    const socket = this.ws;
    this.ws = null;
    try {
      if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: "disconnect" }));
      socket?.close();
    } catch {
    }
    this.setStatus("disconnected");
  }
  dispose() {
    this.disposed = true;
    this.observer.disconnect();
    if (this.ws) {
      this.ws.onmessage = null;
      this.ws.onerror = null;
      this.ws.onclose = null;
    }
    this.disconnect();
    this.term.dispose();
  }
  handleControl(raw) {
    let msg;
    try {
      msg = JSON.parse(raw);
    } catch {
      return;
    }
    if (msg.type === "error") {
      this.setStatus("error", msg.message ?? "terminal error");
      if (msg.message) this.term.writeln(`\r
\x1B[31m${msg.message}\x1B[0m`);
      return;
    }
    if (msg.type === "status" && (msg.state === "connected" || msg.state === "disconnected")) {
      this.setStatus(msg.state);
    }
  }
  setStatus(status, message) {
    this.status = status;
    this.onStatus?.(status, message);
  }
  safeFit() {
    try {
      this.fit.fit();
    } catch {
    }
  }
};

// web/agentflow/js/seatspage.ts
function seatState(s15) {
  if (!s15.running) return "no session";
  if (s15.dead) return "session ended";
  if (s15.halt) return `waits for the owner: ${s15.halt}`;
  return s15.ready ? `at its input box since ${new Date(s15.since).toLocaleTimeString()}` : "working";
}
function blockReason(s15) {
  const any = s15;
  for (const key of Object.keys(any)) {
    if (/block/i.test(key) && typeof any[key] === "string" && any[key]) return any[key];
  }
  if (any.state === "blocked" || any.status === "blocked" || any.blocked === true) {
    for (const key of Object.keys(any)) {
      if (/reason/i.test(key) && typeof any[key] === "string" && any[key]) return any[key];
    }
    if (typeof any.halt === "string" && any.halt) return any.halt;
    if (typeof any.message === "string" && any.message) return any.message;
    if (typeof any.detail === "string" && any.detail) return any.detail;
  }
  return null;
}
function seatFamily(s15) {
  const any = s15;
  for (const key of ["family", "seat_family", "model_family", "family_label", "Family"]) {
    if (typeof any[key] === "string" && any[key]) return any[key];
  }
  if (any.backend_model && typeof any.backend_model.family === "string" && any.backend_model.family) return any.backend_model.family;
  return "";
}
function managedState(s15) {
  const any = s15;
  return String(any.state ?? any.status ?? any.desired_state ?? "");
}
function managedStage(s15) {
  const any = s15;
  const v2 = any.current_stage ?? any.stage;
  if (v2 != null) return String(v2);
  return any.current == null ? "" : String(any.current);
}
function managedTask(s15) {
  const any = s15;
  for (const key of ["current", "task", "task_key", "taskKey", "title"]) {
    if (any[key] != null && any[key] !== "") return String(any[key]);
  }
  return "";
}
function managedRole(s15) {
  const any = s15;
  if (any.role == null || any.role === "") return "";
  return String(any.role);
}
function managedEffort(s15) {
  const any = s15;
  const v2 = any.effort ?? any.effort_id;
  return typeof v2 === "number" ? v2 : v2 == null || v2 === "" ? 0 : Number(v2) || 0;
}
function managedStarted(s15) {
  const any = s15;
  for (const key of ["started", "since", "started_at", "startedAt"]) {
    const v2 = any[key];
    if (v2 != null && v2 !== "") return typeof v2 === "number" ? v2 : Number(v2) || 0;
  }
  return 0;
}
function isFreebuffSeat(s15) {
  const any = s15;
  if (String(any.provider ?? "").toLowerCase() === "freebuff") return true;
  const cmd = Array.isArray(any.command) ? any.command : [];
  return cmd.length > 0 && /(^|\/)freebuff$/.test(cmd[0]);
}
var SeatsPage = class {
  constructor(host, deps, third) {
    this.host = host;
    this.deps = deps;
    this.msg = "";
    this.managedMsg = "";
    this.managed = [];
    this.editing = /* @__PURE__ */ new Set();
    this.logins = /* @__PURE__ */ new Map();
    this.backlogHost = h("div", { attrs: { "data-role": "seat-backlog-panel" } });
    this.lightbox = null;
    let ws2 = third;
    if (third && typeof third === "object" && typeof third.open !== "function") {
      ws2 = third.terminalWorkspace ?? third.workspace ?? third.terminals ?? third.seatTerminals ?? null;
    }
    if (ws2 == null && third && typeof third.factory === "function") {
      ws2 = new SeatTerminalWorkspace({ factory: third.factory, url: third.url ?? ((tab) => tab?.node && tab.node !== "local" ? peerSeatTerminalURL(tab.node, tab.callsign) : seatTerminalURL(tab.callsign)) });
    }
    this.terminalWorkspace = ws2 ?? this.deps.terminalWorkspace ?? this.deps.terminals ?? this.deps.seatTerminals ?? null;
  }
  mount() {
    const unmountBacklog = new SeatTaskBacklog(this.backlogHost, this.deps).mount();
    void this.load();
    return () => {
      unmountBacklog();
      this.lightbox?.close();
      this.terminalWorkspace?.destroy?.();
    };
  }
  async load() {
    const managedFn = this.deps.managedSeats ?? this.deps.listManagedSeats;
    if (managedFn) {
      try {
        this.managed = await managedFn("local");
      } catch (err) {
        this.managedMsg = err instanceof Error ? err.message : String(err);
        this.managed = [];
      }
    }
    const hasCoord = typeof this.deps.coordStatus === "function";
    if (!hasCoord) {
      this.renderManagedOnly();
      return;
    }
    let seats = [];
    let report = null;
    try {
      const st2 = await this.deps.coordStatus({ quiet: true });
      report = st2.last_run;
      seats = await this.deps.externalSeats?.({ quiet: true }) ?? [];
      this.render(seats, report, st2.enabled ? st2.dry_run ? "on, dry run" : "on" : "configured, not running");
    } catch (err) {
      if (!managedFn) {
        replace(this.host, h("p", { class: "field-hint", text: `The coordinator module is off: ${err instanceof Error ? err.message : String(err)}` }));
        return;
      }
      this.msg = `The coordinator module is off: ${err instanceof Error ? err.message : String(err)}`;
      this.render([], null, "off");
    }
  }
  renderManagedOnly() {
    replace(this.host, this.managedSection(), this.backlogHost);
  }
  render(seats, report, mode) {
    replace(
      this.host,
      h("h2", { text: `Hand-run seats (coordinator ${mode})` }),
      this.msg ? h("p", { class: "field-hint", attrs: { "data-role": "seats-msg" }, text: this.msg }) : null,
      h("ul", { class: "seat-list" }, ...seats.map((s15) => h(
        "li",
        { attrs: { "data-seat": s15.callsign } },
        h("strong", { text: s15.callsign }),
        h("span", { class: "seat-family", attrs: { "data-role": "seat-family" }, text: seatFamily(s15) }),
        seatFamily(s15) ? null : h("span", { class: "field-hint", attrs: { "data-role": "seat-family-hint" }, text: "the model is chosen in the TUI: label it so reviews stay independent" }),
        h("span", { text: ` (${s15.session}) \u2014 ${seatState(s15)}${s15.current ? `; task ${s15.current}` : ""}${s15.last_action ? `; ${s15.last_action}` : ""}` }),
        (() => {
          const r = blockReason(s15);
          return r ? h("span", { class: "badge badge-blocked", text: "Blocked", attrs: { title: r, "data-role": "seat-blocked" } }) : null;
        })(),
        h("button", { text: "Queue", attrs: { type: "button", "data-role": "seat-queue" }, on: { click: () => void this.showQueue(s15.callsign) } }),
        s15.nudge ? h("button", { text: "Nudge", attrs: { type: "button", "data-role": "seat-nudge" }, on: { click: () => void this.nudge(s15.callsign) } }) : null
      ))),
      this.managedSection(),
      this.backlogHost,
      h("h3", { text: report ? `Last pass ${new Date(report.finished).toLocaleString()}${report.dry ? " (dry run)" : ""}` : "No pass yet" }),
      report?.error ? h("p", { class: "warn-box", text: report.error }) : null,
      h("ul", { attrs: { "data-role": "coord-decisions" } }, ...(report?.decisions ?? []).map((d) => h("li", { text: `${d.kind} ${d.task ?? ""} ${d.seat ?? ""}: ${d.detail}` }))),
      h("button", { text: "Dry run now", attrs: { type: "button", "data-role": "coord-dry" }, on: { click: () => void this.dryRun() } })
    );
  }
  managedSection() {
    const addForm = this.managedAddForm();
    const list3 = this.managed.length ? h("ul", { attrs: { "data-role": "managed-seat-list" } }, ...this.managed.map((s15) => this.managedRow(s15))) : h("p", { class: "field-hint", attrs: { "data-role": "managed-empty" }, text: "No managed seats yet." });
    return h(
      "section",
      { attrs: { "data-role": "managed-seats" } },
      h("h2", { text: "Managed seats" }),
      this.managedMsg ? h("p", { class: "field-hint", attrs: { "data-role": "managed-msg" }, text: this.managedMsg }) : null,
      list3,
      addForm
    );
  }
  managedRow(s15) {
    const state = managedState(s15);
    const stage = managedStage(s15);
    const task = managedTask(s15);
    const role = managedRole(s15);
    const effort = managedEffort(s15);
    const started = managedStarted(s15);
    const needsAttention = !!s15.needs_attention || /needs.attention/i.test(state) || /needs.attention/i.test(String(s15.status ?? ""));
    const isEditing = this.editing.has(s15.callsign);
    const detail = stage !== "" ? `, current stage: ${stage}` + (effort ? ` (effort ${effort})` : "") + (task ? `, task ${task}` : "") + (role ? `, role ${role}` : "") : "";
    const children = [
      h("strong", { text: s15.callsign }),
      h("span", { attrs: { "data-role": "managed-seat-state" }, text: ` \u2014 state: ${state}` }),
      h("span", { class: "field-hint", attrs: { "data-role": "managed-seat-account" }, text: s15.account_email ? ` \xB7 ${s15.account_email}` : " \xB7 not signed in" }),
      h(
        "span",
        { attrs: { "data-role": "managed-seat-stage" }, text: detail },
        started > 0 ? h("span", { attrs: { "data-role": "elapsed" }, class: "field-hint", text: `, elapsed ${elapsedText(Date.now() - started)}` }) : null
      )
    ];
    if (needsAttention) {
      children.push(h("span", { class: "badge badge-blocked", attrs: { "data-role": "needs-attention" }, text: "Needs attention" }));
      children.push(h("button", { text: "Terminal", attrs: { type: "button", "data-role": "terminal-link" }, on: { click: () => this.openTerminal(s15) } }));
    }
    children.push(h("button", { text: "Start", attrs: { type: "button", "data-role": "managed-start" }, on: { click: () => void this.startManaged(s15.callsign) } }));
    children.push(h("button", { text: "Stop", attrs: { type: "button", "data-role": "managed-stop" }, on: { click: () => void this.stopManaged(s15.callsign) } }));
    children.push(h("button", { text: "Restart", attrs: { type: "button", "data-role": "managed-restart" }, on: { click: () => void this.restartManaged(s15.callsign) } }));
    children.push(h("button", { text: "Edit", attrs: { type: "button", "data-role": "managed-edit" }, on: { click: () => {
      if (isEditing) this.editing.delete(s15.callsign);
      else this.editing.add(s15.callsign);
      void this.load();
    } } }));
    children.push(h("button", { text: "Delete", attrs: { type: "button", "data-role": "managed-delete" }, on: { click: () => void this.deleteManaged(s15.callsign) } }));
    children.push(h("button", { text: "Open terminal", attrs: { type: "button", "data-role": "managed-open-terminal" }, on: { click: () => this.openTerminal(s15) } }));
    if (isFreebuffSeat(s15)) {
      children.push(h("button", { text: "Freebuff login", attrs: { type: "button", "data-role": "managed-login" }, on: { click: () => void this.startLogin(s15.callsign) } }));
      const login = this.logins.get(s15.callsign);
      if (login) children.push(this.loginBlock(s15.callsign, login));
    }
    if (isEditing) {
      const providerInput = h("input", { attrs: { "data-field": "managed-provider", value: s15.provider ?? "" } });
      const commandInput = h("input", { attrs: { "data-field": "managed-command", value: (s15.command ?? []).join(" ") } });
      const workdirInput = h("input", { attrs: { "data-field": "managed-workdir", value: s15.workdir ?? "" } });
      const backendInput = h("input", { attrs: { "data-field": "managed-backend", value: s15.backend ?? "" } });
      const profileInput = h("input", { attrs: { "data-field": "managed-profile", value: s15.profile ?? "" } });
      const sessionInput = h("input", { attrs: { "data-field": "managed-session", value: s15.session ?? "" } });
      const desiredInput = h("input", { attrs: { "data-field": "managed-desired-state", value: s15.desired_state ?? "stopped" } });
      children.push(providerInput, commandInput, workdirInput, backendInput, profileInput, sessionInput, desiredInput);
      children.push(h("button", { text: "Save", attrs: { type: "button", "data-role": "managed-save" }, on: { click: () => void this.saveManaged(s15.callsign, providerInput, commandInput, workdirInput, backendInput, profileInput, sessionInput, desiredInput) } }));
    }
    return h("li", { attrs: { "data-role": "managed-seat", "data-seat": s15.callsign } }, ...children);
  }
  managedAddForm() {
    const callsignInput = h("input", { attrs: { "data-field": "managed-callsign", placeholder: "callsign" } });
    const providerInput = h("input", { attrs: { "data-field": "managed-provider", placeholder: "provider" } });
    const commandInput = h("input", { attrs: { "data-field": "managed-command", placeholder: "command" } });
    const workdirInput = h("input", { attrs: { "data-field": "managed-workdir", placeholder: "workdir" } });
    const backendInput = h("input", { attrs: { "data-field": "managed-backend", placeholder: "backend" } });
    const profileInput = h("input", { attrs: { "data-field": "managed-profile", placeholder: "profile" } });
    const sessionInput = h("input", { attrs: { "data-field": "managed-session", placeholder: "session" } });
    const desiredInput = h("input", { attrs: { "data-field": "managed-desired-state", placeholder: "desired state" } });
    return h(
      "div",
      { class: "row-actions", attrs: { "data-role": "managed-add-form" } },
      callsignInput,
      providerInput,
      commandInput,
      workdirInput,
      backendInput,
      profileInput,
      sessionInput,
      desiredInput,
      h("button", { text: "Add", attrs: { type: "button", "data-role": "managed-add" }, on: { click: () => void this.addManaged(callsignInput, providerInput, commandInput, workdirInput, backendInput, profileInput, sessionInput, desiredInput) } })
    );
  }
  async addManaged(callsignInput, providerInput, commandInput, workdirInput, backendInput, profileInput, sessionInput, desiredInput) {
    const callsign = callsignInput.value.trim() || "new-seat";
    const createFn = this.deps.createManagedSeat ?? this.deps.addManagedSeat;
    if (!createFn) return;
    this.managedMsg = "";
    const command = commandInput.value.trim().split(/\s+/).filter((v2) => v2.length > 0);
    try {
      await createFn({
        callsign,
        node: "local",
        provider: providerInput.value.trim(),
        command,
        workdir: workdirInput.value.trim(),
        backend: backendInput.value.trim() || callsign,
        profile: profileInput.value.trim() || "freebuff",
        session: sessionInput.value.trim(),
        desired_state: desiredInput.value.trim() || "stopped"
      }, "local");
      this.managedMsg = `added ${callsign}`;
    } catch (err) {
      this.managedMsg = err instanceof Error ? err.message : String(err);
    }
    await this.load();
  }
  async startManaged(callsign) {
    const fn2 = this.deps.startManagedSeat;
    if (!fn2) return;
    try {
      await fn2(callsign, "local");
      this.managedMsg = `${callsign} started`;
    } catch (err) {
      this.managedMsg = err instanceof Error ? err.message : String(err);
    }
    await this.load();
  }
  async stopManaged(callsign) {
    const fn2 = this.deps.stopManagedSeat;
    if (!fn2) return;
    try {
      await fn2(callsign, "local");
      this.managedMsg = `${callsign} stopped`;
    } catch (err) {
      this.managedMsg = err instanceof Error ? err.message : String(err);
    }
    await this.load();
  }
  /** loginBlock shows a seat's sign-in: the URL to copy or open while it waits, then who signed in. */
  loginBlock(callsign, login) {
    const parts = [];
    if (login.state === "waiting" && login.url) {
      parts.push(
        h("span", { class: "field-hint", text: " sign in at: " }),
        h("code", { class: "mono", attrs: { "data-role": "managed-login-url" }, text: login.url }),
        h("button", { text: "Copy login URL", attrs: { type: "button", "data-role": "managed-login-copy" }, on: { click: () => void this.copyLogin(callsign, login.url) } }),
        h("a", { text: "Open \u2197", attrs: { "data-role": "managed-login-open", href: login.url, target: "_blank", rel: "noopener noreferrer" } })
      );
    }
    const note = login.state === "signed_in" ? `signed in as ${login.email || "the account"}` : login.state === "failed" ? "the login program ended without signing in" : login.state === "waiting" && !login.url ? "waiting for the login URL..." : login.note ?? "";
    if (note) parts.push(h("span", { class: "field-hint", attrs: { "data-role": "managed-login-note" }, text: ` ${note}` }));
    return h("span", { attrs: { "data-role": "managed-login-block", "data-seat": callsign } }, ...parts);
  }
  async copyLogin(callsign, url) {
    const login = this.logins.get(callsign);
    const ok = await (this.deps.copyText ?? copyText4)(url);
    if (login) login.note = ok ? "copied" : "could not copy: select the URL and copy it by hand";
    await this.load();
  }
  /** startLogin runs the seat's Freebuff login and polls it until the person has signed in. */
  async startLogin(callsign) {
    const start = this.deps.startSeatLogin;
    if (!start) {
      this.managedMsg = "Freebuff login is not available on this page";
      await this.load();
      return;
    }
    try {
      this.logins.set(callsign, await start(callsign));
    } catch (err) {
      this.logins.delete(callsign);
      this.managedMsg = err instanceof Error ? err.message : String(err);
      await this.load();
      return;
    }
    await this.load();
    const poll = this.deps.pollSeatLogin;
    if (!poll) return;
    for (let i = 0; i < 600; i++) {
      await new Promise((r2) => setTimeout(r2, this.deps.loginPollMs ?? 2e3));
      if (!this.logins.has(callsign)) return;
      let r;
      try {
        r = await poll(callsign);
      } catch {
        continue;
      }
      if (r.state === "waiting") {
        const cur = this.logins.get(callsign);
        if (cur && r.url && r.url !== cur.url) {
          this.logins.set(callsign, { ...cur, ...r });
          await this.load();
        }
        continue;
      }
      this.logins.set(callsign, r);
      await this.load();
      return;
    }
  }
  async restartManaged(callsign) {
    const fn2 = this.deps.restartManagedSeat;
    if (!fn2) return;
    try {
      await fn2(callsign, "local");
      this.managedMsg = `${callsign} restarted`;
    } catch (err) {
      this.managedMsg = err instanceof Error ? err.message : String(err);
    }
    await this.load();
  }
  async deleteManaged(callsign) {
    const fn2 = this.deps.deleteManagedSeat ?? this.deps.removeManagedSeat;
    if (!fn2) return;
    try {
      await fn2(callsign, "local");
      this.managedMsg = `${callsign} deleted`;
    } catch (err) {
      this.managedMsg = err instanceof Error ? err.message : String(err);
    }
    await this.load();
  }
  async saveManaged(callsign, providerInput, commandInput, workdirInput, backendInput, profileInput, sessionInput, desiredInput) {
    const fn2 = this.deps.updateManagedSeat ?? this.deps.editManagedSeat ?? this.deps.patchManagedSeat;
    if (!fn2) return;
    const command = commandInput.value.trim().split(/\s+/).filter((v2) => v2.length > 0);
    try {
      await fn2(callsign, {
        callsign,
        provider: providerInput.value.trim(),
        command,
        workdir: workdirInput.value.trim(),
        backend: backendInput.value.trim(),
        profile: profileInput.value.trim(),
        session: sessionInput.value.trim(),
        desired_state: desiredInput.value.trim()
      }, "local");
      this.editing.delete(callsign);
      this.managedMsg = `${callsign} updated`;
    } catch (err) {
      this.managedMsg = err instanceof Error ? err.message : String(err);
    }
    await this.load();
  }
  openTerminal(seat) {
    const ws2 = this.ensureWorkspace();
    const node = seat.node ?? "local";
    const tab = {
      key: node && node !== "local" ? `peer:${node}:${seat.callsign}` : `local:${seat.callsign}`,
      node: node || "local",
      callsign: seat.callsign,
      kind: seat.provider ?? seat.profile ?? "managed",
      provider: seat.provider ?? "",
      session: seat.session ?? seat.terminal ?? "",
      queueFile: seat.queue_file ?? seat.queueFile,
      account: seat.account_email ?? "",
      terminal: seat.terminal
    };
    this.showLightbox(ws2);
    if (typeof ws2.open === "function") ws2.open(tab);
    else if (typeof ws2.openTab === "function") ws2.openTab(tab);
    else if (typeof ws2.openTerminal === "function") ws2.openTerminal(tab);
    else if (typeof ws2.addTab === "function") ws2.addTab(tab);
    this.deps.openTerminal?.(tab);
  }
  /**
   * showLightbox puts the terminal workspace in a lightbox over the page. In a terminal Escape and
   * Tab belong to the program, so the lightbox does not close on Escape or trap Tab; it closes from
   * its Close button or a click on the backdrop. Closing detaches the viewer only, the seat session
   * keeps running, and opening it again reattaches.
   */
  showLightbox(ws2) {
    if (this.lightbox) return;
    const modal = openModal5(ws2.el, {
      panelClass: "seat-terminal-lightbox",
      closeOnEscape: false,
      trapFocus: false,
      onClose: () => {
        this.lightbox = null;
        ws2.setCloser(null);
        ws2.detach();
      }
    });
    modal.panel.setAttribute("aria-label", "Seat terminal");
    ws2.setCloser(() => modal.close());
    this.lightbox = modal;
  }
  ensureWorkspace() {
    if (this.terminalWorkspace) return this.terminalWorkspace;
    const factory = this.deps.terminalFactory ?? createSeatTerminal;
    const url = this.deps.terminalUrl ?? ((tab) => tab?.node && tab.node !== "local" ? peerSeatTerminalURL(tab.node, tab.callsign) : seatTerminalURL(tab.callsign));
    const ws2 = new SeatTerminalWorkspace({ factory, url });
    this.terminalWorkspace = ws2;
    return ws2;
  }
  async showQueue(cs2) {
    try {
      const q2 = await this.deps.seatQueue(cs2);
      this.msg = "";
      await this.load();
      this.host.append(h("pre", { class: "mono", attrs: { "data-role": "seat-queue-text" }, text: q2.text || "(empty)" }));
    } catch (err) {
      this.msg = `${cs2}: ${err instanceof Error ? err.message : String(err)}`;
      await this.load();
    }
  }
  async nudge(cs2) {
    try {
      await this.deps.nudgeSeat(cs2);
      this.msg = `${cs2} nudged`;
    } catch (err) {
      this.msg = `${cs2}: ${err instanceof Error ? err.message : String(err)}`;
    }
    await this.load();
  }
  async dryRun() {
    try {
      const r = await this.deps.coordRun?.(true);
      this.msg = `dry run: ${(r.decisions ?? []).length} decision(s), ${(r.writes ?? []).length} BotChat write(s) held back`;
    } catch (err) {
      this.msg = err instanceof Error ? err.message : String(err);
    }
    await this.load();
  }
};
function mountSeatsPage(host) {
  const ws2 = new SeatTerminalWorkspace({ factory: createSeatTerminal, url: (tab) => tab?.node && tab.node !== "local" ? peerSeatTerminalURL(tab.node, tab.callsign) : seatTerminalURL(tab.callsign) });
  return new SeatsPage(host, api, ws2).mount();
}

// web/agentflow/js/reviewpage.ts
function stateText(r) {
  if (r.state === "failed") return `failed: ${r.error ?? "unknown error"}`;
  if (r.state !== "done") return r.state;
  return `${r.verdict || "no verdict"}${r.reviewer_model ? ` by ${r.reviewer_model}` : ""}`;
}
var ReviewsPage = class {
  constructor(host, deps) {
    this.host = host;
    this.deps = deps;
    this.msg = "";
  }
  mount() {
    void this.load();
    return () => {
    };
  }
  async load() {
    try {
      const list3 = await this.deps.reviews("", { quiet: true });
      this.render(list3);
    } catch (err) {
      replace(this.host, h("p", { class: "field-hint", text: `Reviews are unavailable: ${err instanceof Error ? err.message : String(err)}` }));
    }
  }
  render(list3) {
    replace(
      this.host,
      h("h2", { text: "Reviews" }),
      h("p", { class: "field-hint", text: "Independent verify + reviewer runs requested through the review API." }),
      this.msg ? h("p", { class: "field-hint", attrs: { "data-role": "reviews-msg" }, text: this.msg }) : null,
      h("button", { text: "Refresh", attrs: { type: "button", "data-role": "reviews-refresh" }, on: { click: () => void this.load() } }),
      list3.length === 0 ? h("p", { class: "field-hint", text: "No reviews yet." }) : h("ul", { class: "review-list" }, ...list3.map((r) => h(
        "li",
        { attrs: { "data-review": String(r.id) } },
        h("strong", { text: `${r.task_id} \u2014 ${r.branch}` }),
        h("span", { text: ` (${r.project}) \u2014 ${stateText(r)}` }),
        r.findings ? h("pre", { class: "mono", text: r.findings }) : null
      )))
    );
  }
};
function mountReviewsPage(host) {
  return new ReviewsPage(host, api).mount();
}

// web/agentflow/js/backlog.ts
import { showToast as showToast12 } from "/shared/dist/shared.mjs";
var defaultBacklogDeps = (openProject) => ({
  backlog: api.backlog,
  projects: api.projects,
  efforts: api.efforts,
  patchEffort: api.patchEffort,
  park: api.parkEffort,
  unpark: api.unparkEffort,
  openProject,
  notify: (m) => void showToast12(m, "success")
});
var Backlog = class {
  constructor(root, deps) {
    this.root = root;
    this.deps = deps;
    this.ready = [];
    this.prepared = [];
    this.host = h("div", { class: "backlog-host", attrs: { "data-role": "backlog" } });
    this.error = h("p", { class: "field-error", attrs: { hidden: "", "data-role": "backlog-error" } });
    this.busy = false;
  }
  mount() {
    replace(this.root, this.host);
    void this.load();
    return () => void 0;
  }
  async load() {
    try {
      this.ready = await this.deps.backlog();
      const projects = await this.deps.projects();
      const prepared = [];
      for (const p of projects) {
        const list3 = await this.deps.efforts(p.slug);
        prepared.push(...list3.filter((e) => e.status === "queue_approved"));
      }
      this.prepared = prepared;
      this.error.setAttribute("hidden", "");
      this.render();
    } catch {
    }
  }
  priority(e) {
    return Number(e.priority ?? 0);
  }
  async run(action, said) {
    if (this.busy) return;
    this.busy = true;
    try {
      await action();
      this.deps.notify(said);
      await this.load();
    } catch {
    } finally {
      this.busy = false;
    }
  }
  move(e, delta) {
    const next = this.priority(e) + delta;
    void this.run(() => this.deps.patchEffort(e.project, e.id, { priority: next }), `Priority ${next}`);
  }
  condition(e) {
    const input = h("input", {
      class: "ui-input",
      attrs: { type: "text", value: e.start_condition ?? "", placeholder: "branch main contains feature/turn-loop", "data-field": "start_condition" }
    });
    const save = button("Save condition", () => {
      void this.run(() => this.deps.patchEffort(e.project, e.id, { start_condition: input.value.trim() }), "Start condition saved");
    }, { field: "save-condition", icon: "save" });
    return h("div", { class: "inline-row" }, input, save);
  }
  row(e, prepared) {
    return h(
      "div",
      { class: "backlog-row", attrs: { "data-effort": e.id, "data-project": e.project } },
      h(
        "div",
        { class: "backlog-main" },
        h(
          "div",
          { class: "backlog-title" },
          h("strong", { text: e.title }),
          badge(e.status, e.status === "ready" ? "ok" : "warn"),
          h("span", { class: "field-hint", text: `${e.project} \xB7 #${e.id} \xB7 priority ${this.priority(e)}` })
        ),
        h(
          "div",
          { class: "backlog-meta" },
          h("span", { text: `base ${e.base_commit ? e.base_commit.slice(0, 10) : "not set"}` }),
          h("span", { text: e.budget_tokens || e.budget_seconds ? "budget set" : "no budget: auto-start skips it" })
        ),
        prepared ? null : this.condition(e)
      ),
      h(
        "div",
        { class: "backlog-actions" },
        button("Up", () => this.move(e, 1), { field: "priority-up", icon: "up", word: true }),
        button("Down", () => this.move(e, -1), { field: "priority-down", icon: "down", word: true }),
        prepared ? button("Park", () => void this.run(() => this.deps.park(e.project, e.id, this.priority(e), e.start_condition), "Parked in the backlog"), { field: "park", icon: "pause", word: true }) : button("Unpark", () => void this.run(() => this.deps.unpark(e.project, e.id), "Unparked"), { field: "unpark", icon: "start", word: true }),
        button("Open", () => this.deps.openProject(e.project), { field: "open-project", icon: "view", word: true })
      )
    );
  }
  render() {
    replace(
      this.host,
      h(
        "div",
        { class: "section-head" },
        h("h2", { text: "Backlog" }),
        button("Refresh", () => void this.load(), { field: "backlog-refresh", icon: "refresh", word: true }),
        h("p", { class: "field-hint", text: "Ready efforts start by themselves when fewer than the setting minimum are running, best priority first, with a budget set and their git condition met." })
      ),
      this.error,
      h("h3", { text: `Ready (${this.ready.length})` }),
      ...this.ready.length ? this.ready.map((e) => this.row(e, false)) : [h("p", { class: "field-hint", text: "No parked efforts." })],
      h("h3", { text: `Prepared, not parked (${this.prepared.length})` }),
      ...this.prepared.length ? this.prepared.map((e) => this.row(e, true)) : [h("p", { class: "field-hint", text: "No queue-approved efforts waiting to be parked." })]
    );
  }
};

// web/agentflow/js/main.ts
var themes = new ThemeManager({ module: "agentflow", default: "dark" });
themes.apply();
var TABS = [
  {
    id: "overview",
    label: "Overview",
    mount: (host) => withPeerVisibility(host, (local) => new Overview(local, defaultDeps((slug) => showTab("project", slug))).mount())
  },
  { id: "project", label: "Project", mount: mountProjectTab },
  { id: "backlog", label: "Backlog", mount: (host) => new Backlog(host, defaultBacklogDeps((slug) => showTab("project", slug))).mount() },
  { id: "backends", label: "Backends", mount: mountBackends },
  { id: "stats", label: "Stats", mount: mountStats },
  { id: "seats", label: "Seats", mount: mountSeatsPage },
  { id: "reviews", label: "Reviews", mount: mountReviewsPage }
];
var active = "overview";
var dispose;
function renderTabs() {
  const host = document.getElementById("tab-bar");
  if (!host) return;
  replace(host, ...TABS.map((t) => h("button", {
    class: "tab-btn" + (t.id === active ? " active" : ""),
    text: t.label,
    attrs: { type: "button", "data-tab": t.id, role: "tab" },
    on: { click: () => {
      if (active !== t.id) showTab(t.id);
    } }
  })));
}
function showTab(id, arg = "") {
  const tab = TABS.find((t) => t.id === id);
  const host = document.getElementById("panel-view");
  if (!tab || !host) return;
  if (typeof dispose === "function") dispose();
  active = id;
  renderTabs();
  const mount = h("div", { class: "view-mount" });
  replace(host, mount);
  dispose = tab.mount(mount, arg);
}
function initHamburger() {
  const trigger = document.getElementById("hamburger-trigger");
  if (!trigger) return;
  new HamburgerMenu({
    title: "AgentFlow",
    items: [
      { section: "Settings" },
      // Settings apply as soon as they are saved; the view lives as long as the drawer.
      { id: "settings", render: (host) => {
        new SettingsView(host, defaultSettingsDeps()).mount();
      } }
    ],
    themePicker: true,
    themes,
    side: "right",
    // Adopt the button index.html already ships; appending a second trigger into it nests a button in a button.
    mountTrigger: trigger
  });
}
function initServiceHold() {
  const right = document.querySelector("#nav .nav-right");
  if (!right) return;
  const chip2 = h("span", { class: "nav-hold", attrs: { "data-role": "service-hold", hidden: "", role: "status" } });
  right.prepend(chip2);
  const load = async () => {
    let hold;
    try {
      hold = await api.serviceHold({ quiet: true });
    } catch {
      return;
    }
    if (!hold?.active) {
      chip2.setAttribute("hidden", "");
      return;
    }
    chip2.textContent = `Service held: ${hold.reason ?? ""}`;
    chip2.title = hold.restart ? "A restart waits for a long stage to end" : "Nothing new starts until the hold is lifted";
    chip2.removeAttribute("hidden");
  };
  startPoll(() => true, load);
  void load();
}
function initSaveMark() {
  const right = document.querySelector("#nav .nav-right");
  if (!right) return;
  const holder = h("span", { class: "autosave-holder" });
  right.prepend(holder);
  mountSaveMark(holder);
}
initHamburger();
initSaveMark();
initServiceHold();
startEvents();
var attn = document.getElementById("attention-banner");
if (attn) new AttentionBanner(attn, api, (slug) => showTab("project", slug)).mount();
var seatPanel = document.getElementById("seat-panel");
if (seatPanel) new SeatPanel(seatPanel, api).mount();
var banner = document.getElementById("health-banner");
if (banner) new HealthBanner(banner, api).mount();
showTab("overview");
/*! Bundled license information:

@xterm/xterm/lib/xterm.mjs:
@xterm/addon-fit/lib/addon-fit.mjs:
  (**
   * Copyright (c) 2014-2024 The xterm.js authors. All rights reserved.
   * @license MIT
   *
   * Copyright (c) 2012-2013, Christopher Jeffrey (MIT License)
   * @license MIT
   *
   * Originally forked from (with the author's permission):
   *   Fabrice Bellard's javascript vt100 for jslinux:
   *   http://bellard.org/jslinux/
   *   Copyright (c) 2011 Fabrice Bellard
   *)
*/
