// api.ts — the one place agentflow talks to the server (UI2). Every call goes
// through apiFetch, which shows each failure in an alert dialog and throws an
// ApiError. The typed wrappers below cover the whole /api contract (progress.md,
// "API contract for the UI"); views only consume them.

import { alertDialog } from '@shared';

// ─── Shapes (mirror internal/agentflow/api and model) ───────────────────────

export type RunState = 'stopped' | 'running' | 'pausing' | 'paused';
export type RunOp = 'start' | 'pause' | 'stop' | 'run-one';

export interface PeerBoardNode {
  peer?: string;
  name: string;
  last_ok?: number;
  stale: boolean;
  issue?: string;
  visibility?: {
    platform: string;
    architecture: string;
    capabilities: string[];
    host?: {
      sampled_at: number;
      cores: number;
      load_1m: number | null;
      memory_free_bytes: number | null;
      memory_total_bytes: number | null;
      memory_method?: string;
      disk_free_bytes: number | null;
      disk_total_bytes: number | null;
      executing_stages: number | null;
    };
    capacity: Array<{ name: string; slots: number; running: number | null }>;
    blocker?: string;
    projects: Array<{
      slug: string;
      efforts: Array<{
        id: number;
        title: string;
        status: string;
        run_state: string;
        progress: Record<string, number>;
        result_state?: string;
        blockers: Array<{ task?: string; kind: string }>;
      }>;
    }>;
  };
}

export interface PeerBoardView {
  local: PeerBoardNode;
  peers: PeerBoardNode[];
}

export interface Effort {
  release?: GitCommands['release'];
  /** True while something about this effort needs the owner (a halted task, a stalled stage); attention says what. */
  needs_attention?: boolean;
  attention?: { project: string; effort: number; task?: string; kind: string; message: string; since: number }[];
  id: number;
  project: string;
  title: string;
  status: string;
  run_state: string;
  integration_branch: string;
  base_commit: string;
  yolo: boolean;
  deliberate: boolean;	/** Token and stage-time budgets (AT12); 0 or absent means no limit. */
	budget_tokens?: number;
	budget_seconds?: number;
	/** Backlog order; higher starts first (AF-15). */
	priority?: number;
	/** Optional git condition such as "branch feature/x contains feature/y" (AF-15). */
	start_condition?: string;
	/** Dry-spell warning text, empty when there is none (FR7/D10). */
	review_dry_spell?: string;
	created: number;
  updated: number;
}

/** An effort's usage against its budgets; state is ok, no_new_tasks (from 90%) or exhausted (100%). */
export interface BudgetView {
  tokens: number;
  seconds: number;
  token_limit: number;
  seconds_limit: number;
  fraction: number;
  state: 'ok' | 'no_new_tasks' | 'exhausted';
}

export interface EffortBudgetInput {
  budget_tokens?: number;
  budget_seconds?: number;
}

export interface EffortPatch extends EffortBudgetInput {
  deliberate?: boolean;
  priority?: number;
  start_condition?: string;
}

export interface DocInfo {
  latest: number;
  approved: number;
}

export interface QueueInfo {
  revision: number;
  hash: string;
  status: string;
}

/** One path the cleanup pass could not remove, with the reason (FR7). */
export interface CleanPlanLeftover {
  path: string;
  reason: string;
}

/** Alias matching the Go type name. */
export type Leftover = CleanPlanLeftover;

/** What a cleanup pass removed for one effort (FR7/AC7). */
export interface CleanSummary {
  effort_id?: number;
  bytes_freed: number;
  leftovers?: CleanPlanLeftover[];
  removed?: string[];
  mode?: string;
}

export interface EffortView extends Effort {
  frd: DocInfo;
  plan: DocInfo;
  queue: QueueInfo | null;
  budget?: BudgetView | null;
  /** What the effort's cleanup pass removed (FR7/AC7); absent until cleaned. */
  clean_summary?: CleanSummary | null;
  /** Disk use of this effort's artifacts, and of all efforts, in bytes (FR7). */
  disk_use?: number;
  total_disk_use?: number;
}

/** The stage a running task is in right now (PJ5). */
export interface WorkItem {
  task: string;
  attempt: number;
  stage: number;
  role: string;
  backend: string;
  /** Seat callsign when the running stage is worked by a seat, for a terminal link. */
  seat?: string;
  model: string;
  /** The task's latest progress note, when the stage is running. */
  progress_note?: string;
  state: string;
  started?: number;
}

/** A GET /api/projects row: the overview. progress holds "total" plus a count per task status. */
export interface ProjectView {
  slug: string;
  repo_path: string;
  model_scope: string;
  feedback_cmds: string[];
  limits: Record<string, string>;
  /** Run the optional cleanup stage after a review pass (AT11). */
  cleanup_enabled?: boolean;
  /** Runner plugins the project opted into, each pinned to an exact version (OA3). */
  plugins?: PluginPin[];
  /** Host toolchains mounted read-only in the project's sandbox (AF-6); dotnet first. */
  toolchains?: string[];
  /** Extra environment for the project's feedback commands (AF-6). */
  feedback_env?: Record<string, string>;
  /** Extra environment for worker stages, such as FS3_SAVE (AF-14). */
  worker_env?: Record<string, string>;
  /** Run feedback commands on a copy of the worktree (AF-6). */
  verify_in_copy?: boolean;
  /** Test projects only: the worker's own family or model may review (the UI warns). */
  allow_same_family_review?: boolean;
  /** Branch a new effort starts from (AF-15); empty uses the clone HEAD. */
  base_branch?: string;
  release_branch?: string;
  /** How many efforts of this project may run at once (AF-15). */
  max_running_efforts?: number;
  created: number;
  updated: number;
  run_state: string;
  remembered_run_state: string;
  /** Why the system stopped the run ("budget"), else empty. */
  stop_reason?: string;
  effort: Effort | null;
  /** Dry-spell warning of the active effort, if any (FR7/D10). */
  review_dry_spell?: string;
  progress: Record<string, number>;
  current: WorkItem[];
}

/** Dropped is POST /api/projects/_all_: every project removed, the database copy taken first, and the branches left in the repositories. */
export interface Dropped {
  dropped: string[];
  archive: string;
  branches: string[];
  commands: string[];
}

/** Unregistered is DELETE /api/projects/{slug}: the repository's leftover branches and the commands that delete them. */
export interface Unregistered {
  deleted: string;
  branches: string[];
  commands: string[];
}

export interface PluginPin {
  name: string;
  version: string;
}

export interface ProjectInput {
  slug: string;
  repo_path: string;
  model_scope?: string;
  feedback_cmds?: string[];
  limits?: Record<string, string | number>;
  cleanup_enabled?: boolean;
  plugins?: PluginPin[];
  toolchains?: string[];
  feedback_env?: Record<string, string>;
  worker_env?: Record<string, string>;
  verify_in_copy?: boolean;
  allow_same_family_review?: boolean;
  base_branch?: string;
  release_branch?: string;
  max_running_efforts?: number;
}

/** ProjectPatch: definition_of_done replaces the detected list; null clears the override. */
export type ProjectPatch = Partial<ProjectInput> & { definition_of_done?: string[] | null };

/** DefinitionOfDone is GET .../definition-of-done: what every task must meet, detected or overridden. */
export interface DefinitionOfDone {
  items: string[];
  source: 'detected' | 'project';
  toolchains?: string[];
}

export interface LimitsView {
  limits: Record<string, string>;
  effective: Record<string, string>;
}

/** AttentionItem is an owner action or advisory returned by GET /api/attention. */
export interface AttentionItem {
  project: string;
  effort: number;
  /** the task key; absent for an item about the whole effort */
  task?: string;
  /** the backend a metered_cap item is about */
  backend?: string;
  kind: 'stalled' | 'draft_failed' | 'plan_halted' | 'compile_halted' | 'task_halted' | 'task_needs_files' | 'task_resolved' | 'task_unassignable' | 'seat_question' | 'seat_silent' | 'seat_blocked' | 'seat_in_use' | 'service_hold' | 'metered_cap'
    | 'conflicting_guidance' | 'conflicting_guidance_summary' | 'started_from_backlog';
  message: string;
  /** Unix ms, 0 when not known */
  since: number;
  /** the stage, for a seat stage waiting on the owner */
  stage?: number;
  /** task_needs_files: the files the worker asks to be allowed, with its reasons (AF-13) */
  needs_files?: NeededFile[];
}

/** NeededFile is a file outside a task's list that its worker could not finish without. */
export interface NeededFile {
  path: string;
  reason: string;
}

/** SeatNotice is what a seat stage waits on the owner with. */
export interface SeatNotice {
  stage: number;
  kind: 'seat_question' | 'seat_silent' | 'seat_blocked';
  message: string;
  since: string;
  session?: string;
  attach?: string;
  /** What a seat_question asks, and the files it asks to change. */
  question?: string;
  files?: { path: string; reason?: string }[];
}

/** SeatTerminalInfo is the metadata behind one terminal sub-tab. */
export interface SeatTerminalInfo {
  declared_provider?: string;
  node: string;
  callsign: string;
  kind: string;
  provider: string;
  /** The registered tmux target on the owning node. */
  session?: string;
  /** The configured queue file, or the <queue_dir>/<seat ID>.md default. */
  queue_file?: string;
  /** False for a GUI-only seat: it keeps its existing controls and has no terminal. */
  terminal: boolean;
}

/** SeatStage is one open stage worked by a seat (GET /api/seats). */
export interface SeatStage {
  stage: number;
  project: string;
  effort: number;
  task?: string;
  role: string;
  backend: string;
  api_type: string;
  model: string;
  /** Model family of the stage's model, when the server knows it. */
  family?: string;
  /** `tmux attach -t <name>` for a terminal seat; absent for a BotChat seat */
  attach?: string;
  waiting?: SeatNotice;
}

/** ManagedSeat is a seat the owner creates and runs (D1-D7); state is derived. */
/** SeatLogin is where a seat’s Freebuff sign-in stands: waiting (open url), signed_in (email), failed or none. */
export interface SeatLogin {
  state: 'waiting' | 'signed_in' | 'failed' | 'none';
  url?: string;
  email?: string;
}

export interface ManagedSeat {
  callsign: string;
  /** Who the seat is signed in as, from the login file of its own home; empty when it has none. */
  account_email?: string;
  account_name?: string;
  node: string;
  provider: string;
  command?: string[];
  workdir?: string;
  backend: string;
  profile: string;
  session: string;
  desired_state: string;
  created?: number;
  updated?: number;
  state: string;
  status: string;
  needs_attention: boolean;
  terminal: string | boolean;
  terminal_link: string;
  terminal_url: string;
  attach: string;
  /** Current stage the seat is working, when known. */
  current_stage?: number | string;
  current?: string;
  task?: string;
  stage?: number;
  effort?: number;
  role?: string;
  started?: number;
}

export interface Health {
  status: 'ok' | 'degraded';
  opencode: OpenCodeStatus;
  /** Slugs of projects that let the worker's own family or model review. */
  same_family_review?: string[];
}

export interface OpenCodeStatus {
  status: 'ok' | 'unavailable';
  version?: string;
  error?: string;
}

export interface BackendModel {
  model: string;
  /** Model family label; empty when unset. */
  family?: string;
  paid: boolean;
  /** Most stages that may run this model at once on its backend; 0 = no limit (PX5). */
  max_concurrent: number;
  /** The largest context window the model supports, as the host reports it; 0 or absent = unknown. */
  context_tokens?: number;
  /** The context window the model is served with; 0 or absent = unknown (the floor setting is assumed). A value sent in is the owner's setting; 0 keeps what the server learned. */
  window_tokens?: number;
  /** Where window_tokens came from: set (the owner), observed (a run was cut off at this size), host. Set by the server. */
  window_source?: string;
  /** 1 strong, 2 capable, 3 light, 0 or absent = not rated (H3). */
  tier?: number;
  /** Whether the host says the model supports tool calls, which every role needs (H10); empty or absent = not known. Set by the server. */
  tools?: 'yes' | 'no' | '';
  too_big?: boolean;
}

/** Family is one entry in the owner's list of model family names (GET /api/families). */
export interface Family {
  name: string;
  created: string;
  updated: string;
}

/** The last check of one model (H27): ok when a one-word prompt was answered; class says why not. */
/** ModelHold is a model whose work waits for it while it rests, instead of moving to the next candidate. */
export interface ModelHold {
  backend: string;
  model: string;
}

/** ModelRest is a model that hit a rate limit or stalled; it takes no new stage until `until` (unix ms). */
export interface ModelRest {
  backend: string;
  model: string;
  until: number;
  reason: string;
  streak: number;
  since: number;
}

/** BackendUsage is GET /api/backends/{name}/usage: token spend for the current UTC day/month and the caps (AF-20). */
export interface BackendUsage {
  backend: string;
  metered: boolean;
  day: string;
  month: string;
  day_tokens: number;
  month_tokens: number;
  daily_token_cap: number;
  monthly_token_cap: number;
  day_resets: number;
  month_resets: number;
  at_cap: boolean;
  cap_resets?: number;
  cap_window?: string;
}

export interface ModelCheck {
  Backend: string;
  Model: string;
  OK: boolean;
  Class: string;
  Message: string;
  Millis: number;
  Checked: number;
}

/** One model's score in one layer of the reviewer check (H32). */
export interface EvalSummary {
  model: string;
  layer: string;
  caught: number;
  defects: number;
  false_alarms: number;
  fixed: number;
  unread: number;
  ran: number;
}

export interface EvalRow {
  model: string;
  layer: string;
  case: string;
  variant: string;
  run: number;
  outcome: string;
  detail?: string;
  millis: number;
}

export interface EvalView {
  state: 'idle' | 'running';
  current?: string;
  done: number;
  total: number;
  summary: EvalSummary[];
  rows: EvalRow[];
  cases: Array<{ id: string; title: string }>;
}

export interface CheckView {
  state: 'idle' | 'running';
  current?: string;
  results: ModelCheck[];
}

export interface Backend {
  name: string;
  host: string;
  api_type: string;
  /** Program an opencode-type backend runs; empty keeps the global opencode path. */
  cli_path?: string;
  hosted: boolean;
  paid: boolean;
  /** Tokens on this backend cost money; its daily/monthly caps apply (AF-20). */
  metered?: boolean;
  daily_token_cap?: number;
  monthly_token_cap?: number;
  slots: number;
  /** Memory one loaded model may use on the host, weights and context cache, in MB; 0 = not set (H15d). */
  memory_budget_mb?: number;
  /** Cap on an extended window, in tokens; 0 = none. */
  window_cap_tokens?: number;
  /** Share of the time the backend may be kept busy, 10 to 100; 100 = no cap (H20). */
  duty_percent?: number;
  retired: boolean;
  unconfined_verification?: boolean;
  /** True when an API key is stored; the key itself is never sent to the UI. */
  has_key?: boolean;
  models: BackendModel[];
  down_until?: number;
  down_reason?: string;
  /** Set (unix ms) while the backend is suspended because it stopped answering; it returns when it answers (H8). */
  suspended_since?: number;
}

/** GET /api/service/restart: a restart waits for running work to end, then the service starts again (H25). */
export interface RestartView {
  /** 'held': the deadline passed and the restart waits in a service hold (AF-10). */
  state: 'idle' | 'draining' | 'held';
  plan?: { requested: string; cancel_running: boolean; paused: string[]; wait?: 'hold'; held?: boolean };
  open_stages: number;
  pid: number;
  started: number;
}

/** GET /api/service/hold: the whole service starts nothing new until the hold is lifted (AF-10). */
export interface ServiceHoldView {
  active: boolean;
  reason?: string;
  /** Unix ms when the hold was placed. */
  since?: number;
  /** The projects the hold paused, started again when it is lifted. */
  paused?: string[];
  /** Set when a drain restart ran out of time and became this hold. */
  restart?: boolean;
  open_stages: number;
}

export interface BackendInput {
  /** Write-only: absent keeps the stored key; the server never returns it. */
  api_key?: string;
  name: string;
  host: string;
  api_type: string;
  /** Program an opencode-type backend runs; empty keeps the global opencode path. */
  cli_path?: string;
  hosted: boolean;
  paid: boolean;
  metered?: boolean;
  daily_token_cap?: number;
  monthly_token_cap?: number;
  slots: number;
  memory_budget_mb: number;
  window_cap_tokens: number;
  duty_percent?: number;
  models: BackendModel[];
}

/** One model's outcome from POST /api/backends/{name}/extend-windows (H15d). */
export interface ExtendResult {
  model: string;
  previous: number;
  window: number;
  applied: boolean;
  note: string;
}

/** A backend write answers with the backend and the SV3 warnings. */
export interface BackendResult {
  backend: Backend;
  rerouted?: number[];
  canceled?: string[];
  warnings: string[];
}

/** BackendSyncPlan is what POST /api/peers/{name}/backends/sync returns: how each backend compares. */
export interface BackendSyncPlan {
  create: string[];
  update: Array<{ name: string; fields_changed: string[] }>;
  same: string[];
  skipped: Array<{ name: string; reason: string }>;
}

export interface Candidate {
  scope: string;
  project?: string;
  role: string;
  position: number;
  backend: string;
  model: string;
  paid: boolean;
}

export interface CandidateInput {
  backend: string;
  model: string;
}

export interface AppendCandidatesInput extends CandidateInput {
  roles: string[];
  paid_opt_in: boolean;
}

export interface AppendCandidatesResult {
  added: string[];
  present: string[];
  skipped: string[];
}

/** GlobalSettings is GET /api/settings: the limits (numbers or Go durations), opencode_path, verify_slots, backend_cooldown. */
export type Settings = Record<string, string | number | string[]>;

/** ModelStat is one row of GET /api/stats/models (MB8); pass_rate is 0..1 over passed + failed stages. */
export interface ModelStat {
  model: string;
  backend: string;
  role: string;
  stages: number;
  passed: number;
  failed: number;
  infra: number;
  pass_rate: number;
  attempts_total: number;
  attempts_passed: number;
  /** Time the model's stages ran: total and mean per stage, in ms. */
  total_ms: number;
  avg_ms: number;
  tokens: number;
  /** The owner's rating (0 = not rated) and the family derived from the name. */
  tier: number;
  family: string;
  /** The model's current streak of strikes in this role (H7): since its last success or clear. Benched at 3. */
  strikes: number;
  /** Every strike it has ever had. */
  strikes_total: number;
  benched: boolean;
}

/** Install is one pull of a model onto an Ollama backend's host (H6); completed and total are bytes of the layer in flight. */
export interface Install {
  id: number;
  backend: string;
  model: string;
  tier: number;
  state: 'running' | 'done' | 'failed' | 'cancelled';
  status: string;
  completed: number;
  total: number;
  error?: string;
  started: number;
  finished?: number;
}

/** ImportReport is what POST /api/config/import says it did (or, without apply, would do) (H13). */
export interface ImportReport {
  applied: boolean;
  created_backends: string[];
  updated_backends: string[];
  candidate_roles: string[];
  settings: string[];
  warnings: string[];
}

/** Strike is one entry of the strike history (GET /api/strikes); counted is whether it is in the current streak. */
export interface Strike {
  backend: string;
  model: string;
  role: string;
  kind: 'unparseable' | 'violation' | 'repeat';
  task?: number;
  effort?: number;
  project?: string;
  at: number;
  counted: boolean;
  /** Why it stopped counting: a later success, or the owner's Clear. */
  ended?: 'success' | 'cleared';
}

export interface StrikeDay {
  day: string;
  backend: string;
  model: string;
  role: string;
  kind: string;
  count: number;
}

export interface StrikeHistory {
  events: Strike[];
  daily: StrikeDay[];
  total: number;
}

/** DraftState is GET .../frd/draft: the FRD drafting stage (draft or polish). */
export interface DraftState {
  state: 'idle' | 'running' | 'failed';
  /** Which stage ran or is running; absent on older servers (read as draft). */
  purpose?: 'draft' | 'polish' | 'split';
  /** Start time in ms. */
  started?: number;
  error?: string;
}

/** SizeView is GET .../size: the FRD against the smallest planning context. budget_tokens 0 or over missing = contexts unknown. */
export interface SizeView {
  frd_tokens: number;
  plan_tokens?: number;
  budget_tokens: number;
  context_tokens_min?: number;
  over?: boolean;
  models?: Array<{ backend: string; model: string; context_tokens: number }>;
  advice?: string;
  /** Models whose context window is not known, so the budget ignores them. */
  unknown_models?: Array<{ backend: string; model: string }>;
}

/** FrdPart is one row of GET .../frd/parts after a split; started_effort 0 = not started. */
export interface FrdPart {
  n: number;
  title: string;
  summary?: string;
  tokens: number;
  started_effort: number;
}

export interface DocView<T = unknown> {
  revision: number;
  created_by: string;
  created: number;
  approved: boolean;
  json?: T;
}

// ─── FRD (mirrors model.FRD; state_model, findings and planning_spikes ride along untouched) ───

export interface FRDGroup { id: string; title: string; summary?: string }
export interface FRDRequirement { id: string; group?: string; priority?: string; findings?: unknown; description: string }
export interface FRDAC { id: string; requirements?: string[]; criterion: string }
export interface FRDDecision { id: string; decision: string; rationale?: string }

export interface FRD {
  id: string;
  title: string;
  status?: string;
  created?: string;
  approved_date?: string;
  objective: string;
  context?: string;
  constraints?: string[];
  toolchains?: string[];
  groups?: FRDGroup[];
  state_model?: unknown;
  requirements: FRDRequirement[];
  acceptance_criteria: FRDAC[];
  decisions?: FRDDecision[];
  findings?: unknown;
  out_of_scope?: string[];
  planning_spikes?: unknown;
}

// ─── Plan (mirrors schema.PlanOut and engine.PlanView) ───

export interface PlanIssue { description: string; severity: string; file?: string; line?: number }

/** PlanReview is one architect or critic review. */
export interface PlanReview {
  revision: number;
  role: string;
  round: number;
  plan_revision: number;
  stage: number;
  verdict: string;
  summary?: string;
  issues: PlanIssue[];
}

export interface PlanRound {
  round: number;
  reviews: PlanReview[];
}

export interface PlanDoc {
  principles: string[];
  drivers: string[];
  options: Array<{ name: string; description: string; pros?: string[]; cons?: string[] }>;
  phases: Array<{ id: string; name: string; tasks_description: string; depends_on?: string[] }>;
  adr: { decision: string; drivers: string[]; alternatives: string[]; why: string; consequences: string[]; followups: string[] };
  premortem?: string[];
  test_plan?: string[];
  round?: number;
  stage?: number;
}

/** PlanRounds is GET .../plan/rounds: the reviews grouped by round. */
export interface PlanRounds {
  rounds: PlanRound[];
  revision: number;
  not_critic_approved: boolean;
  warnings: string[] | null;
  waiting?: string;
}

/** PlanView is GET .../plan: the presented plan revision and the planning state. */
export interface PlanView {
  effort: number;
  status: string;
  rounds: number;
  revision: number;
  plan?: PlanDoc;
  not_critic_approved: boolean;
  reviews: PlanReview[];
  warnings: string[] | null;
  waiting?: string;
}

/** GET .../git-commands: what to run to merge a complete effort; commits, diffstat and files are optional extras. */
export interface GitCommands {
  release?: {
    state: 'merged' | 'prepared' | 'blocked' | 'verifying' | 'reviewing';
    branch: string;
    candidate?: { base: string; source: string; commit: string };
    reason?: string;
  };
  commands: string[];
  branch?: string;
  commits?: Array<{ sha: string; subject: string }>;
  diffstat?: string;
  files?: number;
}

export interface TaskDef {
  key: string;
  phase: string;
  title: string;
  prompt: string;
  acceptance: string[];
  files_touched: string[];
  depends_on: string[];
}

export interface QueueView {
  effort: number;
  effort_status: string;
  revision: number;
  hash: string;
  status: string;
  approved_by?: string;
  tasks: Array<TaskDef & { id: number; queue: number; waiting_reason: string }>;
}

export interface TaskView extends TaskDef {
  id: number;
  queue: number;
  waiting_reason: string;
  status: string;
  halted: boolean;
  attempts: number;
  current: WorkItem | null;
}

export interface Stage {
  id: number;
  attempt: number;
  effort: number;
  role: string;
  backend: string;
  model: string;
  lane_job_id: string;
  queue_hash: string;
  state: string;
  outcome: string;
  raw_output: string;
  parsed: unknown;
  prompt_path: string;
  started: number;
  finished: number;
  relaxations?: string[];
}

export interface Attempt {
  id: number;
  task: number;
  n: number;
  kind: string;
  worktree: string;
  outcome: string;
  fingerprint: string;
  worker_model: string;
  reviewer_model: string;
  review_independence?: string;
  started: number;
  finished: number;
  stages: Stage[];
}

export interface TaskDetail extends TaskView {
  attempt_list: Attempt[];
  progress: string[];
  /** the resolver's decisions on the task, oldest first (AF-13); absent from older servers */
  resolutions?: Resolution[];
}

/** ExternalSeat is a seat the owner runs by hand, as the coordinator module sees it (AF-13). */
export interface ExternalSeat {
  declared_provider?: string;
  callsign: string;
  session: string;
  running: boolean;
  since: string;
  halt?: string;
  dead?: boolean;
  ready: boolean;
  last_note?: string;
  last_action?: string;
  feed: boolean;
  nudge: boolean;
  current?: string;
  queue_file: string;
  /** Resolved model family label; empty when the seat is unlabeled. */
  family?: string;
}

/** SeatTask is one item in the seat task backlog (GET /api/seat-tasks). */
export interface SeatTask {
  id: number;
  title: string;
  objective: string;
  eligible_seats: string[];
  priority: number;
  /** ready -> fed -> done */
  state: string;
}

/** SeatTaskInput is what the backlog form sends to create a seat task. */
export interface SeatTaskInput {
  title: string;
  objective?: string;
  eligible_seats?: string[];
  priority?: number;
}

/** SeatPolicy is the owner's nudge rule for one hand-run seat (AF-16). */
export interface SeatPolicy {
  enabled: boolean;
  trigger: 'idle' | 'queued' | 'both' | string;
  idle_minutes: number;
  min_gap_minutes: number;
  max_per_hour: number;
  quiet_hours?: string;
  templates?: string[];
  paused?: boolean;
}

/** RemoteSeat is an owning node's sanitized seat view (GET /api/peers/{name}/seats). */
export interface RemoteSeat {
  declared_provider?: string;
  node: string;
  callsign: string;
  kind: string;
  running: boolean;
  since?: string;
  halt?: string;
  dead?: boolean;
  ready: boolean;
  last_note?: string;
  last_action?: string;
  feed: boolean;
  nudge: boolean;
  current?: string;
  policy: SeatPolicy;
  /** Just the queue file's basename; the path stays on the owning node. */
  queue_name?: string;
  status: string;
}

/** RemoteSeatNudge is the owning node's delivery receipt. Retry a failed call with the same request_id. */
export interface RemoteSeatNudge {
  node: string;
  callsign: string;
  request_id: string;
  status: 'delivered' | 'paused' | 'halted' | 'unavailable' | 'uncertain' | 'failed' | string;
  delivered: boolean;
  typed: boolean;
  replayed?: boolean;
  detail?: string;
  at: string;
}

/** RemoteSeatStage is a seat stage on a peer; it carries no terminal attach command. */
export interface RemoteSeatStage {
  stage: number;
  project: string;
  effort: number;
  task?: string;
  role: string;
  backend: string;
  api_type: string;
  model: string;
  waiting?: { kind: string; message: string; since: string };
}

/** SeatInput is what the Seats page sends to register or edit a seat. */
export interface SeatInput {
  provider?: string;
  callsign: string;
  kind?: string;
  where?: string;
  queue_file?: string;
  policy?: Partial<SeatPolicy>;
}

/** CoordDecision is one thing a coordinator pass decided. */
export interface CoordDecision {
  kind: string;
  task?: string;
  seat?: string;
  detail: string;
}

/** CoordReport is one coordinator pass. */
export interface CoordReport {
  started: string;
  finished: string;
  dry: boolean;
  decisions: CoordDecision[] | null;
  writes?: string[];
  error?: string;
}

/** Review is one branch review requested through POST /api/reviews (AF-14). */
export interface Review {
  id: number;
  project: string;
  repo_path?: string;
  branch: string;
  base?: string;
  commit?: string;
  task_id: string;
  title?: string;
  objective?: string;
  acceptance?: string;
  exclusions?: string;
  author_model?: string;
  author_family?: string;
  state: 'queued' | 'running' | 'done' | 'failed';
  verify?: unknown;
  verdict?: 'PASS' | 'CHANGES-REQUESTED' | '';
  findings?: string;
  reviewer_backend?: string;
  reviewer_model?: string;
  notify_room?: string;
  notify_prefix?: string;
  error?: string;
  created: number;
  finished?: number;
}

/** CoordStatus is GET /api/coord. */
export interface CoordStatus {
  enabled: boolean;
  dry_run: boolean;
  me: string;
  base: string;
  last_run: CoordReport | null;
  watch: CoordDecision[] | null;
}

/** Resolution is one resolver decision on a stuck task. */
export interface Resolution {
  decision: 'clarify' | 'allow_files' | 'override_finding' | 'split' | 'escalate';
  reason: string;
  model?: string;
  backend?: string;
  stage?: number;
  auto?: boolean;
  /** advice waiting for the owner (resolver_mode advise) */
  pending?: boolean;
  applied?: boolean;
}

export interface Invariant {
  id: string;
  text: string;
}

// ─── Fetch plumbing ─────────────────────────────────────────────────────────

/** ApiError is what every failed call throws; field is set for 400 validation errors. */
export class ApiError extends Error {
  readonly status: number;
  readonly field?: string;
  constructor(status: number, message: string, field?: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.field = field;
  }
}

export interface FetchOptions {
  method?: string;
  /** JSON-encoded unless it is already a string. */
  body?: unknown;
  /** Skip the alert dialog; the error is still thrown. For callers that show field errors inline. */
  quiet?: boolean;
}

function fail(err: ApiError, quiet: boolean | undefined): never {
  if (!quiet) void alertDialog(err.message);
  throw err;
}

/**
 * apiFetch is the only fetch in agentflow. Paths must be /api/...; a failure is
 * shown in an alert dialog (unless quiet) and thrown as an ApiError.
 */
export async function apiFetch<T>(path: string, opts: FetchOptions = {}): Promise<T> {
  if (!path.startsWith('/api/')) throw new Error(`apiFetch: ${path} is not an /api path`);
  const init: RequestInit = { method: opts.method ?? 'GET' };
  if (opts.body !== undefined) {
    init.headers = { 'Content-Type': 'application/json' };
    init.body = typeof opts.body === 'string' ? opts.body : JSON.stringify(opts.body);
  }
  let resp: Response;
  try {
    resp = await fetch(path, init);
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);
    return fail(new ApiError(0, 'Network error contacting the server: ' + msg), opts.quiet);
  }
  if (resp.status === 401) {
    return fail(new ApiError(401, 'Authorization required. Check your sign-in and retry.'), opts.quiet);
  }
  if (!resp.ok) {
    let message = resp.statusText || `HTTP ${resp.status}`;
    let field: string | undefined;
    try {
      const body = (await resp.json()) as { error?: string; field?: string };
      if (body.error) message = body.error;
      field = body.field;
    } catch {
      /* non-JSON error body: keep the status text */
    }
    return fail(new ApiError(resp.status, message, field), opts.quiet);
  }
  if (resp.status === 204) return undefined as T;
  return (await resp.json()) as T;
}

const enc = encodeURIComponent;
const proj = (slug: string): string => `/api/projects/${enc(slug)}`;
const eff = (slug: string, id: number): string => `${proj(slug)}/efforts/${id}`;
const get = <T>(path: string, o?: FetchOptions): Promise<T> => apiFetch<T>(path, o);
const send = <T>(method: string, path: string, body?: unknown, o?: FetchOptions): Promise<T> =>
  apiFetch<T>(path, { ...o, method, body });

/** FsDirs is GET /api/fs/dirs: the subdirectories of one directory under the browse roots. */
export interface FsDirs {
  path: string;
  /** Empty when path is a browse root (nothing above it may be shown). */
  parent: string;
  dirs: Array<{ name: string; path: string; git: boolean }>;
}

/** Peer is one paired agentflow node (GET /api/peers); it never carries a key. */
export interface Peer {
  name: string;
  base_url: string;
  host_header: string;
  enabled: boolean;
  protocol: number;
  remote_build?: string;
  paired_at?: number;
  last_seen?: number;
  last_ok?: number;
  last_error?: string;
  delegable?: string[];
}

export interface PeersView {
  peers: Peer[];
}

// ─── Typed endpoints ────────────────────────────────────────────────────────

export const api = {
  peerBoard: (opts?: FetchOptions) => apiFetch<PeerBoardView>('/api/peer-board', opts),
  // Health and opencode
  health: (o?: FetchOptions): Promise<Health> => get('/api/health', o),
  attention: (o?: FetchOptions): Promise<AttentionItem[]> => get('/api/attention', o),
  coordStatus: (o?: FetchOptions): Promise<CoordStatus> => get('/api/coord', o),
  reviews: (project = '', o?: FetchOptions): Promise<Review[]> => get(`/api/reviews${project ? `?project=${enc(project)}` : ''}`, o),
  review: (id: number, o?: FetchOptions): Promise<Review> => get(`/api/reviews/${id}`, o),
  coordRun: (dry: boolean): Promise<CoordReport> => send('POST', '/api/coord/run', { dry }),
  externalSeats: (o?: FetchOptions): Promise<ExternalSeat[]> => get('/api/seats/external', o),
  seatQueue: (callsign: string): Promise<{ callsign: string; text: string }> => get(`/api/seats/${encodeURIComponent(callsign)}/queue`),
  nudgeSeat: (callsign: string): Promise<{ nudged: string }> => send('POST', `/api/seats/${encodeURIComponent(callsign)}/nudge`, {}),
  /** seatTasks lists the backlog; empty filters mean every task. */
  seatTasks: (state = '', seat = '', o?: FetchOptions): Promise<SeatTask[]> => {
    const q = new URLSearchParams();
    if (state) q.set('state', state);
    if (seat) q.set('seat', seat);
    const qs = q.toString();
    return get(`/api/seat-tasks${qs ? `?${qs}` : ''}`, o);
  },
  createSeatTask: (task: SeatTaskInput): Promise<SeatTask> => send('POST', '/api/seat-tasks', task),
  /** setSeatTaskState moves one backlog task: ready -> fed -> done. */
  setSeatTaskState: (id: number, state: string): Promise<SeatTask> =>
    send('PATCH', `/api/seat-tasks/${id}`, { state }),
  /** deleteSeatTask removes one backlog task. */
  pruneStageHomes: (): Promise<{ pruned: number }> => send('POST', '/api/stages/prune', {}),
  deleteSeatTask: (id: number): Promise<{ deleted: number }> =>
    send('DELETE', `/api/seat-tasks/${id}`),
  // Peer seats (R6): every call runs on the owning node through its paired key.
  peerSeats: (name: string, o?: FetchOptions): Promise<{ node: string; seats: RemoteSeat[]; provider_editable?: boolean }> =>
    get(`/api/peers/${encodeURIComponent(name)}/seats`, o),
  peerSeatSave: (name: string, seat: SeatInput): Promise<RemoteSeat> =>
    send('PUT', `/api/peers/${encodeURIComponent(name)}/seats/${encodeURIComponent(seat.callsign)}`, seat),
  peerSeatPatch: (name: string, callsign: string, patch: Partial<SeatInput>): Promise<RemoteSeat> =>
    send('PATCH', `/api/peers/${enc(name)}/seats/${enc(callsign)}`, patch),
  peerSeatPause: (name: string, callsign: string, paused: boolean): Promise<RemoteSeat> =>
    send('POST', `/api/peers/${encodeURIComponent(name)}/seats/${encodeURIComponent(callsign)}/pause`, { paused }),
  peerSeatQueue: (name: string, callsign: string): Promise<{ callsign: string; text: string }> =>
    get(`/api/peers/${encodeURIComponent(name)}/seats/${encodeURIComponent(callsign)}/queue`),
  peerSeatNudge: (name: string, callsign: string, requestID: string): Promise<RemoteSeatNudge> =>
    send('POST', `/api/peers/${encodeURIComponent(name)}/seats/${encodeURIComponent(callsign)}/nudge`, { request_id: requestID }),
  peerSeatDelete: (name: string, callsign: string): Promise<{ deleted: string }> =>
    send('DELETE', `/api/peers/${encodeURIComponent(name)}/seats/${encodeURIComponent(callsign)}`),
  peerSeatStages: (name: string, o?: FetchOptions): Promise<{ node: string; stages: RemoteSeatStage[] }> =>
    get(`/api/peers/${encodeURIComponent(name)}/seat-stages`, o),
  peerSeatAnswer: (name: string, stage: number, text: string): Promise<{ stage: number; answered: boolean }> =>
    send('POST', `/api/peers/${encodeURIComponent(name)}/seat-stages/${stage}/answer`, { text }),
  peerSeatCancel: (name: string, stage: number): Promise<{ stage: number; cancelled: boolean }> =>
    send('POST', `/api/peers/${encodeURIComponent(name)}/seat-stages/${stage}/cancel`),
  seats: (o?: FetchOptions): Promise<SeatStage[]> => get('/api/seats', o),
  // Managed seats (D1-D7)
  managedSeats: (node = 'local', o?: FetchOptions): Promise<ManagedSeat[]> =>
    get(`/api/seats/managed${node ? `?node=${enc(node)}` : ''}`, o),
  listManagedSeats: (node = 'local', o?: FetchOptions): Promise<ManagedSeat[]> =>
    get(`/api/seats/managed${node ? `?node=${enc(node)}` : ''}`, o),
  managedSeat: (callsign: string, node = 'local', o?: FetchOptions): Promise<ManagedSeat> =>
    get(`/api/seats/managed/${enc(callsign)}${node ? `?node=${enc(node)}` : ''}`, o),
  getManagedSeat: (callsign: string, node = 'local', o?: FetchOptions): Promise<ManagedSeat> =>
    get(`/api/seats/managed/${enc(callsign)}${node ? `?node=${enc(node)}` : ''}`, o),
  createManagedSeat: (seat: Partial<ManagedSeat> & { callsign: string }, node = 'local', o?: FetchOptions): Promise<ManagedSeat> =>
    send('POST', `/api/seats/managed${node ? `?node=${enc(node)}` : ''}`, { ...seat, node }, o),
  addManagedSeat: (seat: Partial<ManagedSeat> & { callsign: string }, node = 'local', o?: FetchOptions): Promise<ManagedSeat> =>
    send('POST', `/api/seats/managed${node ? `?node=${enc(node)}` : ''}`, { ...seat, node }, o),
  updateManagedSeat: (callsign: string, seat: Partial<ManagedSeat>, node = 'local', o?: FetchOptions): Promise<ManagedSeat> =>
    send('PATCH', `/api/seats/managed/${enc(callsign)}${node ? `?node=${enc(node)}` : ''}`, { ...seat, callsign, node }, o),
  editManagedSeat: (callsign: string, seat: Partial<ManagedSeat>, node = 'local', o?: FetchOptions): Promise<ManagedSeat> =>
    send('PATCH', `/api/seats/managed/${enc(callsign)}${node ? `?node=${enc(node)}` : ''}`, { ...seat, callsign, node }, o),
  patchManagedSeat: (callsign: string, seat: Partial<ManagedSeat>, node = 'local', o?: FetchOptions): Promise<ManagedSeat> =>
    send('PATCH', `/api/seats/managed/${enc(callsign)}${node ? `?node=${enc(node)}` : ''}`, { ...seat, callsign, node }, o),
  deleteManagedSeat: (callsign: string, node = 'local', o?: FetchOptions): Promise<void> =>
    send('DELETE', `/api/seats/managed/${enc(callsign)}${node ? `?node=${enc(node)}` : ''}`, undefined, o),
  removeManagedSeat: (callsign: string, node = 'local', o?: FetchOptions): Promise<void> =>
    send('DELETE', `/api/seats/managed/${enc(callsign)}${node ? `?node=${enc(node)}` : ''}`, undefined, o),
  startManagedSeat: (callsign: string, node = 'local', o?: FetchOptions): Promise<ManagedSeat> =>
    send('POST', `/api/seats/managed/${enc(callsign)}/start${node ? `?node=${enc(node)}` : ''}`, undefined, o),
  stopManagedSeat: (callsign: string, node = 'local', o?: FetchOptions): Promise<ManagedSeat> =>
    send('POST', `/api/seats/managed/${enc(callsign)}/stop${node ? `?node=${enc(node)}` : ''}`, undefined, o),
  restartManagedSeat: (callsign: string, node = 'local', o?: FetchOptions): Promise<ManagedSeat> =>
    send('POST', `/api/seats/managed/${enc(callsign)}/restart${node ? `?node=${enc(node)}` : ''}`, undefined, o),
  /** Gives a stopped seat a new callsign; its backend, session, role-list entries and Freebuff login follow it. */
  renameManagedSeat: (callsign: string, to: string, node = 'local', o?: FetchOptions): Promise<ManagedSeat> =>
    send('POST', `/api/seats/managed/${enc(callsign)}/rename${node ? `?node=${enc(node)}` : ''}`, { to, node }, o),
  /** Starts the seat’s Freebuff login in its own home and returns the URL the person opens. */
  startSeatLogin: (callsign: string, o?: FetchOptions): Promise<SeatLogin> =>
    send('POST', `/api/seats/managed/${enc(callsign)}/login`, {}, o),
  /** Reports on the login in progress; never starts one. */
  pollSeatLogin: (callsign: string, o?: FetchOptions): Promise<SeatLogin> =>
    send('POST', `/api/seats/managed/${enc(callsign)}/login`, { poll: true }, o),
  /** Metadata for the local terminal sub-tab; no terminal bytes are allocated. */
  seatTerminalInfo: (callsign: string, o?: FetchOptions): Promise<SeatTerminalInfo> =>
    get(`/api/seats/${encodeURIComponent(callsign)}/terminal/info`, o),
  /** Metadata for a terminal on a paired owning node. */
  peerSeatTerminalInfo: (name: string, callsign: string, o?: FetchOptions): Promise<SeatTerminalInfo> =>
    get(`/api/peers/${encodeURIComponent(name)}/seats/${encodeURIComponent(callsign)}/terminal/info`, o),
  answerSeat: (stage: number, text: string): Promise<{ stage: number; answered: boolean }> => send('POST', `/api/seats/${stage}/answer`, { text }),
  cancelSeat: (stage: number): Promise<{ stage: number; cancelled: boolean }> => send('POST', `/api/seats/${stage}/cancel`),
  opencodeVersion: (refresh = false): Promise<OpenCodeStatus> =>
    get(`/api/opencode/version${refresh ? '?refresh=1' : ''}`),
  restartStatus: (o?: FetchOptions): Promise<RestartView> => get('/api/service/restart', o),
  restartService: (cancelRunning: boolean): Promise<RestartView> => send('POST', '/api/service/restart', { cancel_running: cancelRunning }),
  cancelRestart: (): Promise<RestartView> => send('DELETE', '/api/service/restart'),
  serviceHold: (o?: FetchOptions): Promise<ServiceHoldView> => get('/api/service/hold', o),
  holdService: (reason: string): Promise<ServiceHoldView> => send('POST', '/api/service/hold', { reason }),
  liftHold: (): Promise<ServiceHoldView> => send('DELETE', '/api/service/hold'),

  fsDirs: (path = ''): Promise<FsDirs> => get(`/api/fs/dirs${path ? `?path=${encodeURIComponent(path)}` : ''}`, { quiet: true }),

  // Projects
  projects: (): Promise<ProjectView[]> => get('/api/projects'),
  project: (slug: string): Promise<ProjectView> => get(proj(slug)),
  createProject: (p: ProjectInput, o?: FetchOptions): Promise<ProjectView> => send('POST', '/api/projects', p, o),
  gitInit: (repoPath: string): Promise<{ repo_path: string }> =>
    send('POST', '/api/projects/git-init', { repo_path: repoPath, confirm: true }),
  patchProject: (slug: string, p: ProjectPatch, o?: FetchOptions): Promise<ProjectView> =>
    send('PATCH', proj(slug), p, o),
  deleteProject: (slug: string): Promise<Unregistered> => send('DELETE', proj(slug)),
  dropAllProjects: (): Promise<Dropped> => send('POST', '/api/projects/_all_', { confirm: true }),
  definitionOfDone: (slug: string, o?: FetchOptions): Promise<DefinitionOfDone> => get(`${proj(slug)}/definition-of-done`, o),
  limits: (slug: string): Promise<LimitsView> => get(`${proj(slug)}/limits`),
  putLimits: (slug: string, limits: Record<string, string | number>, o?: FetchOptions): Promise<LimitsView> =>
    send('PUT', `${proj(slug)}/limits`, { limits }, o),

  // Backends, candidates, settings
  backends: (): Promise<Backend[]> => get('/api/backends'),
  backendUsage: (name: string): Promise<BackendUsage> => get(`/api/backends/${enc(name)}/usage`, { quiet: true }),
  createBackend: (b: BackendInput, o?: FetchOptions): Promise<BackendResult> => send('POST', '/api/backends', b, o),
  probeBackend: (host: string, apiType: string, key = '', backend = '', cliPath = ''): Promise<{ models: string[]; contexts?: Record<string, number>; tools?: Record<string, string> }> =>
    send('POST', '/api/backends/probe', { host, api_type: apiType, api_key: key, backend, cli_path: cliPath }, { quiet: true }),
  patchBackend: (name: string, b: Partial<BackendInput>, o?: FetchOptions): Promise<BackendResult> =>
    send('PATCH', `/api/backends/${enc(name)}`, b, o),
  retireBackend: (name: string, cancelRunning: boolean): Promise<BackendResult> =>
    send('POST', `/api/backends/${enc(name)}/retire`, { cancel_running: cancelRunning }),
  extendWindows: (name: string, apply = true): Promise<ExtendResult[]> => send('POST', `/api/backends/${enc(name)}/extend-windows`, { apply }),
  enableBackend: (name: string): Promise<BackendResult> => send('POST', `/api/backends/${enc(name)}/enable`),
  deleteBackend: (name: string): Promise<void> => send('DELETE', `/api/backends/${enc(name)}`),
  rests: (): Promise<ModelRest[]> => get('/api/rests', { quiet: true }),
  wakeModel: (backend: string, model: string): Promise<void> => send('DELETE', `/api/rests?backend=${enc(backend)}&model=${enc(model)}`),
  holds: (): Promise<ModelHold[]> => get('/api/holds', { quiet: true }),
  setHold: (backend: string, model: string, hold: boolean): Promise<void> => send('PUT', `/api/holds?backend=${enc(backend)}&model=${enc(model)}&hold=${hold}`),
  checkModels: (name: string): Promise<CheckView> => send('POST', `/api/backends/${enc(name)}/check`),
  checkStatus: (name: string): Promise<CheckView> => get(`/api/backends/${enc(name)}/check`, { quiet: true }),
  checkReviewers: (name: string, body: { layers?: string[]; repeats?: number } = {}): Promise<EvalView> => send('POST', `/api/backends/${enc(name)}/evals`, body),
  evalStatus: (name: string): Promise<EvalView> => get(`/api/backends/${enc(name)}/evals`, { quiet: true }),
  candidates: (): Promise<Candidate[]> => get('/api/candidates'),
  appendCandidates: (body: AppendCandidatesInput, o?: FetchOptions): Promise<AppendCandidatesResult> =>
    send('POST', '/api/candidates/append', body, o),
  appendProjectCandidates: (slug: string, body: AppendCandidatesInput, o?: FetchOptions): Promise<AppendCandidatesResult> =>
    send('POST', `${proj(slug)}/candidates/append`, body, o),
  putCandidates: (role: string, candidates: CandidateInput[], o?: FetchOptions): Promise<Candidate[]> =>
    send('PUT', `/api/candidates/${enc(role)}`, { candidates }, o),
  putProjectCandidates: (slug: string, role: string, candidates: CandidateInput[], o?: FetchOptions): Promise<Candidate[]> =>
    send('PUT', `${proj(slug)}/candidates/${enc(role)}`, { candidates }, o),
  clearProjectCandidates: (slug: string, role: string): Promise<void> =>
    send('DELETE', `${proj(slug)}/candidates/${enc(role)}`),
  settings: (): Promise<Settings> => get('/api/settings'),
  putSettings: (s: Settings, o?: FetchOptions): Promise<Settings> => send('PUT', '/api/settings', s, o),
  peers: (o?: FetchOptions): Promise<PeersView> => get('/api/peers', o),
  /** newPeerRequestID makes the id a remote nudge retry must reuse. */
  newPeerRequestID: (): string => {
    const bytes = new Uint8Array(16);
    if (globalThis.crypto?.getRandomValues) globalThis.crypto.getRandomValues(bytes);
    else for (let i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256);
    return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
  },
  invitePeer: (name: string): Promise<{ code: string; a_url: string }> => send('POST', '/api/peers/invite', { name }),
  acceptPeer: (p: { a_url: string; code: string; name: string; b_url?: string; host_header?: string }): Promise<unknown> =>
    send('POST', '/api/peers/accept', p),
  moveWork: (name: string, body: { request_id: string; project: string; effort?: number; preview: boolean; keep_local?: boolean; pull?: boolean }): Promise<{compatible: boolean} | Array<{effort?: number; status: string; blocker?: string}>> => send('POST', `/api/peers/${enc(name)}/delegate`, body),
  revokePeer: (name: string): Promise<unknown> => send('DELETE', `/api/peers/${enc(name)}`),
  syncBackends: (name: string, body: { names?: string[]; include_keys: boolean; dry_run: boolean }, o?: FetchOptions): Promise<BackendSyncPlan> =>
    send('POST', `/api/peers/${enc(name)}/backends/sync`, body, o),

  modelStats: (project = ''): Promise<ModelStat[]> => get(`/api/stats/models${project ? `?project=${enc(project)}` : ''}`),
  strikeHistory: (project = '', limit = 50): Promise<StrikeHistory> =>
    get(`/api/strikes?limit=${limit}${project ? `&project=${enc(project)}` : ''}`),
  installs: (backend: string): Promise<Install[]> => get(`/api/backends/${enc(backend)}/installs`),
  startInstall: (backend: string, model: string, tier: number): Promise<Install> =>
    send('POST', `/api/backends/${enc(backend)}/install`, { model, tier }),
  cancelInstall: (id: number): Promise<void> => send('POST', `/api/installs/${id}/cancel`),
  importConfig: (config: unknown, apply: boolean): Promise<ImportReport> => send('POST', '/api/config/import', { config, apply }),
  clearStrikes: (backend: string, model: string, role: string): Promise<void> => send('POST', '/api/strikes/clear', { backend, model, role }),

  // Families
  listFamilies: (o?: FetchOptions): Promise<Family[]> => get('/api/families', o),
  addFamily: (name: string, o?: FetchOptions): Promise<Family> =>
    send('POST', '/api/families', { name }, o),
  renameFamily: (oldName: string, newName: string, o?: FetchOptions): Promise<Family> =>
    send('PATCH', '/api/families', { old: oldName, new: newName }, o),
  deleteFamily: (name: string, confirm = false, o?: FetchOptions): Promise<void> =>
    send('DELETE', '/api/families', { name, confirm }, o),

  // Efforts
  efforts: (slug: string): Promise<EffortView[]> => get(`${proj(slug)}/efforts`),
  backlog: (o?: FetchOptions): Promise<EffortView[]> => get('/api/backlog', o),
  parkEffort: (slug: string, id: number, priority?: number, startCondition?: string): Promise<EffortView> =>
    send('POST', `${eff(slug, id)}/park`, { priority, start_condition: startCondition }),
  unparkEffort: (slug: string, id: number): Promise<EffortView> => send('POST', `${eff(slug, id)}/unpark`),
  effort: (slug: string, id: number): Promise<EffortView> => get(eff(slug, id)),
  createEffort: (slug: string, title: string, deliberate: boolean, o?: FetchOptions, budget?: EffortBudgetInput): Promise<EffortView> =>
    send('POST', `${proj(slug)}/efforts`, { title, deliberate, ...budget }, o),
  patchEffort: (slug: string, id: number, patch: EffortPatch, o?: FetchOptions): Promise<EffortView> =>
    send('PATCH', eff(slug, id), patch, o),
  importFRD: (slug: string, frdJSON: string, o?: FetchOptions): Promise<EffortView> =>
    send('POST', `${proj(slug)}/efforts/import`, frdJSON, o),
  abandonEffort: (slug: string, id: number): Promise<EffortView> => send('POST', `${eff(slug, id)}/abandon`),
  reviewDrySpell: (slug: string, id: number, action: string): Promise<EffortView> =>
    send('POST', `${eff(slug, id)}/review-dry-spell`, { action }),
  reviewDrySpellEffort: (slug: string, id: number, action: string): Promise<EffortView> =>
    send('POST', `${eff(slug, id)}/review-dry-spell`, { action }),
  drySpell: (slug: string, id: number, action: string): Promise<EffortView> =>
    send('POST', `${eff(slug, id)}/review-dry-spell`, { action }),
  setYOLO: (slug: string, id: number, on: boolean, confirm: boolean): Promise<EffortView> =>
    send('POST', `${eff(slug, id)}/yolo`, { on, confirm }),
  yoloInvariants: (): Promise<Invariant[]> => get('/api/yolo/invariants'),

  // FRD and plan documents
  frd: (slug: string, id: number, o?: FetchOptions): Promise<DocView<FRD>> => get(`${eff(slug, id)}/frd`, o),
  putFRD: (slug: string, id: number, frd: FRD, o?: FetchOptions): Promise<DocView<FRD>> =>
    send('PUT', `${eff(slug, id)}/frd`, frd, o),
  frdRevisions: (slug: string, id: number): Promise<DocView[]> => get(`${eff(slug, id)}/frd/revisions`),
  frdRevision: (slug: string, id: number, n: number): Promise<DocView<FRD>> =>
    get(`${eff(slug, id)}/frd/revisions/${n}`),
  approveFRD: (slug: string, id: number, revision?: number): Promise<EffortView> =>
    send('POST', `${eff(slug, id)}/frd/approve`, revision === undefined ? {} : { revision }),
  draftFRD: (slug: string, id: number, description: string, polish: boolean, o?: FetchOptions): Promise<DraftState> =>
    send('POST', `${eff(slug, id)}/frd/draft`, { description, polish }, o),
  draftState: (slug: string, id: number, o?: FetchOptions): Promise<DraftState> => get(`${eff(slug, id)}/frd/draft`, o),
  frdSize: (slug: string, id: number, o?: FetchOptions): Promise<SizeView> => get(`${eff(slug, id)}/size`, o),
  splitFRD: (slug: string, id: number, o?: FetchOptions): Promise<unknown> => send('POST', `${eff(slug, id)}/frd/split`, {}, o),
  frdParts: (slug: string, id: number, o?: FetchOptions): Promise<FrdPart[]> => get(`${eff(slug, id)}/frd/parts`, o),
  startPart: (slug: string, id: number, n: number, o?: FetchOptions): Promise<EffortView> =>
    send('POST', `${eff(slug, id)}/frd/parts/${n}/start`, undefined, o),
  generatePlan: (slug: string, id: number): Promise<EffortView> => send('POST', `${eff(slug, id)}/plan/generate`),
  plan: (slug: string, id: number, o?: FetchOptions): Promise<PlanView> => get(`${eff(slug, id)}/plan`, o),
  putPlan: (slug: string, id: number, plan: PlanDoc, o?: FetchOptions): Promise<DocView<PlanDoc>> =>
    send('PUT', `${eff(slug, id)}/plan`, plan, o),
  planRounds: (slug: string, id: number): Promise<PlanRounds> => get(`${eff(slug, id)}/plan/rounds`),
  planRevisions: (slug: string, id: number): Promise<DocView[]> => get(`${eff(slug, id)}/plan/revisions`),
  planRevision: (slug: string, id: number, n: number): Promise<DocView<PlanDoc>> =>
    get(`${eff(slug, id)}/plan/revisions/${n}`),
  approvePlan: (slug: string, id: number): Promise<EffortView> => send('POST', `${eff(slug, id)}/plan/approve`),
  /** reopenPlan clears a halted plan so planning can run again. */
  reopenPlan: (slug: string, id: number): Promise<EffortView> => send('POST', `${eff(slug, id)}/plan/reopen`),

  // Queue and tasks
  compile: (slug: string, id: number): Promise<EffortView> => send('POST', `${eff(slug, id)}/compile`),
  queue: (slug: string, id: number, o?: FetchOptions): Promise<QueueView> => get(`${eff(slug, id)}/queue`, o),
  /** gitCommands lists the commands to merge and push a complete effort's branch; agentflow runs none of them (GIT4). */
  gitCommands: (slug: string, id: number, o?: FetchOptions): Promise<GitCommands> => get(`${eff(slug, id)}/git-commands`, o),
  approveQueue: (slug: string, id: number, hash: string, o?: FetchOptions): Promise<QueueView> =>
    send('POST', `${eff(slug, id)}/queue/approve`, { hash }, o),
  tasks: (slug: string, id: number): Promise<TaskView[]> => get(`${eff(slug, id)}/tasks`),
  task: (slug: string, id: number, key: string): Promise<TaskDetail> => get(`${eff(slug, id)}/tasks/${enc(key)}`),
  /** editTask answers with the queue. A queue that was approved stays approved (the edit is the review) and a run goes on; one still in draft stays in draft. */
  editTask: (slug: string, id: number, key: string, def: TaskDef, o?: FetchOptions): Promise<QueueView> =>
    send('PUT', `${eff(slug, id)}/tasks/${enc(key)}?approve=true`, def, o),
  retryTask: (slug: string, id: number, key: string, clean: boolean): Promise<TaskDetail> =>
    send('POST', `${eff(slug, id)}/tasks/${enc(key)}/retry`, { clean }),
  /** applyResolution carries out the resolver's advice on a halted task (resolver_mode advise). */
  applyResolution: (slug: string, id: number, key: string): Promise<TaskDetail> =>
    send('POST', `${eff(slug, id)}/tasks/${enc(key)}/resolution/apply`, {}),
  /** allowTaskFiles adds the files a stopped task asked for to its list and retries it in the same worktree (AF-13); no files allows them all. */
  allowTaskFiles: (slug: string, id: number, key: string, files: string[] = []): Promise<TaskDetail> =>
    send('POST', `${eff(slug, id)}/tasks/${enc(key)}/allow-files`, { files }),
  overrideTask: (slug: string, id: number, key: string, reason: string, action?: string): Promise<TaskDetail> =>
    send('POST', `${eff(slug, id)}/tasks/${enc(key)}/override`, { reason, action }),

  // Run control: answers with the project's overview
  run: (slug: string, op: RunOp): Promise<ProjectView> => send('POST', `${proj(slug)}/run/${op}`),
};

// ─── Non-JSON URLs the views link to or stream from ─────────────────────────

/** exportURL is the download link for an effort export (json or md). */
export function exportURL(effort: number, format: 'json' | 'md', doc?: 'frd' | 'plan', revision?: number): string {
  const base = doc ? `/api/efforts/${effort}/${doc}/export` : `/api/efforts/${effort}/export`;
  return `${base}?format=${format}${revision ? `&revision=${revision}` : ''}`;
}

/** seatTerminalURL is the same-origin WebSocket for a local seat terminal. */
export function seatTerminalURL(callsign: string): string {
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${proto}//${location.host}/api/seats/${encodeURIComponent(callsign)}/terminal`;
}

/** peerSeatTerminalURL is the Mac proxy WebSocket for a terminal on a paired node. */
export function peerSeatTerminalURL(name: string, callsign: string): string {
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${proto}//${location.host}/api/peers/${encodeURIComponent(name)}/seats/${encodeURIComponent(callsign)}/terminal`;
}

/** stageStreamURL is the SSE proxy for one stage's live output. */
export function stageStreamURL(stage: number): string {
  return `/api/stages/${stage}/stream`;
}
