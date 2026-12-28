// workapi.ts — the requests behind the Projects page, the requirements wizard and the build screen.

import { apiFetch } from './api.js';

export type Phase = 'documents' | 'reading' | 'questions' | 'planning' | 'review' | 'queued' | 'building' | 'paused' | 'stopped' | 'done';
export type NeedKind = 'questions' | 'build' | 'release' | 'seat' | 'backend' | 'node' | 'service';

/** Need is one thing that only the owner can settle. */
export interface Need {
  project?: string;
  effort?: number;
  task?: string;
  backend?: string;
  kind: NeedKind;
  message: string;
  since?: number;
}

export interface WorkCard {
  project: string;
  effort?: number;
  title: string;
  phase: Phase;
  percent: number;
  minutes_left: number;
  last_progress?: number;
  waiting?: string;
  /** What is still done when every file is finished. */
  step?: string;
  busy: number;
  needs: Need[];
  finished?: number;
  /** The other node that builds it. */
  node?: string;
  /** The command that went over the memory limit on this card's build, when one did. */
  memory_notice?: MemoryLimitNotice | null;
}

/** WorkElsewhere is the work of its own that another node has under way. */
export interface WorkElsewhere {
  node: string;
  /** The address of that node's pages. */
  url: string;
  cards: WorkCard[];
}

export interface WorkBoard {
  needs: Need[];
  cards: WorkCard[];
  elsewhere?: WorkElsewhere[];
}

export type FileState = 'waiting' | 'writing' | 'checking' | 'account' | 'held' | 'done';

export interface BuildFile {
  task: string;
  name: string;
  title: string;
  part?: string;
  state: FileState;
  reason?: string;
  stage?: number;
  role?: string;
  backend?: string;
  model?: string;
  seat?: boolean;
  peer?: string; // the computer its terminal is on, when that is not this one
  tries?: number;
  last_output?: number;
}

/** StepWorker does the step that belongs to no file: the plan, its review, a check of the finished program. */
export interface StepWorker {
  stage: number;
  role: string;
  backend: string;
  model?: string;
  seat?: boolean;
}

export interface BuildView {
  project: string;
  effort: number;
  title: string;
  phase: Phase;
  percent: number;
  files: BuildFile[];
  needs: Need[];
  minutes_left: number;
  last_progress?: number;
  waiting?: string;
  /** What is still done when every file is finished. */
  step?: string;
  worker?: StepWorker;
  started?: number;
  finished?: number;
  /** The other node that builds it, and whether that one does not answer. */
  node?: string;
  silent?: boolean;
  /** The other nodes it could go to. */
  nodes?: string[];
}

export interface LogLine {
  at: number;
  who: string;
  text: string;
}

export interface QuotedLine {
  requirement: string;
  text: string;
}

export type QuestionState = 'open' | 'rewording' | 'agreed' | 'left';

/** Question is one point about the requirements, with the wording a model proposes for it. */
export interface Question {
  id: number;
  source: string;
  kind: string;
  problem: string;
  lines: QuotedLine[];
  changes: QuotedLine[];
  state: QuestionState;
  answer?: string;
}

export interface Answer {
  accept?: boolean;
  keep?: boolean;
  text?: string;
}

export interface PlannedTask {
  id: string;
  title: string;
  prompt: string;
  files_touched?: string[];
  depends_on?: string[];
  acceptance?: string[];
}

/** PlannedTest is the test that shows a requirement is met, or why no test can. */
export interface PlannedTest {
  requirement: string;
  task: string;
  file?: string;
  name?: string;
  shows?: string;
  cannot_test?: string;
}

export interface Plan {
  approach?: string;
  tasks?: PlannedTask[];
  tests?: PlannedTest[];
  premortem?: string[];
  problems?: string[];
}

export interface PlanFault {
  requirement?: string;
  quote?: string;
  problem?: string;
  fix?: string;
}

export interface PlanReview {
  plan_revision?: number;
  verdict: string;
  summary?: string;
  issues?: PlanFault[];
}

export interface PlanView {
  status: string;
  revision?: number;
  waiting?: string;
  plan?: Plan;
  reviews?: PlanReview[];
  warnings?: string[];
}

export interface FrdLine {
  id: string;
  group?: string;
  description: string;
}

export interface FrdDocument {
  title?: string;
  groups?: Array<{ id: string; title: string }>;
  requirements?: FrdLine[];
}

/** SeatJob is the work a seat is doing now. */
export interface SeatJob {
  stage: number;
  project: string;
  effort: number;
  task?: string;
  name?: string;
  role: string;
  for?: string; // the computer whose build it is, when that is not its own
  last_output: number;
}

export interface HomeSeat {
  callsign: string;
  /** The one model a Freebuff seat works on. */
  model?: string;
  open: boolean;
  /** The other node its terminal is on. */
  peer?: string;
  job?: SeatJob;
  /** When its account has hours again, for a seat that has none left. */
  until?: number;
  /** Why it cannot work although its terminal is there. */
  stuck?: string;
}

export type HomeState = 'ready' | 'off' | 'signed_out' | 'resting' | 'leaving' | 'away';

/** HomeUsedUp is a model that a home used up, and when it is asked again. */
export interface HomeUsedUp {
  model: string;
  until: number;
}

/** HomePlace is the computer a Freebuff home is on, and the one it belongs on. */
export interface HomePlace {
  at: string;
  to: string;
  /** The owner chose the computer; otherwise AF does. */
  pinned: boolean;
  moving: boolean;
  /** The computer that has it does not answer; the home is taken from it at free. */
  silent?: boolean;
  free?: number;
}

/** Computer is a node that a home can be given to. */
export interface Computer {
  name: string;
  here: boolean;
  off: boolean;
}

/** Home is one account with the seats that share it. */
export interface Home {
  name: string;
  title: string;
  /** Which provider the home belongs to, for example freebuff, grok or codex. */
  provider?: string;
  account: string;
  signed_in: string;
  state: HomeState;
  /** For a home that is away: what it can do there, as far as that node has said. */
  there?: HomeState;
  until?: number;
  /** The models it used up, and when each is asked again. */
  used_up?: HomeUsedUp[];
  strikes?: number;
  /** Its seats work on the fast form of their model, not on the one that costs less. */
  fast?: boolean;
  /** Where a home that is leaving or away belongs. */
  node?: string;
  /** Where a Freebuff home is and where it goes, when there are several computers. */
  place?: HomePlace;
  seats: HomeSeat[];
}

/** NodeHost is how busy a computer is, as far as it is known. */
export interface NodeHost {
  cores: number;
  processors_busy?: number | null;
  executing_stages?: number | null;
  memory_free_bytes?: number | null;
  memory_total_bytes?: number | null;
}

/** NodeView is one computer that runs AF. */
export interface NodeView {
  name: string;
  /** It is the one that answers. */
  here: boolean;
  leads: boolean;
  rank: number;
  silent: boolean;
  heard: number;
  issue?: string;
  draining: boolean;
  homes: string[];
  host?: NodeHost;
}

/** NodeHome is where a home belongs and which node may use it. */
export interface NodeHome {
  name: string;
  title: string;
  node: string;
  holder: string;
  moving: boolean;
}

export interface NodesView {
  on: boolean;
  lost: boolean;
  nodes: NodeView[];
  homes: NodeHome[];
}

/** NodeCheck is a check that runs on a computer now. */
export interface NodeCheck {
  node: string;
  project: string;
  /** What is checked. */
  name: string;
  /** The computer whose build it is, when it is another one's. */
  for?: string;
  since: number;
}

/** Provider is an account that works without terminals: a key, or a program that AF starts for each job. */
export interface Provider {
  name: string;
  /** Whose key it is, as the owner named it. */
  account?: string;
  /** It is an account for Beam. */
  beam?: boolean;
  /** It may work for its computer. */
  on?: boolean;
  /** What it works with; empty while no role is given to it. */
  models: string[];
  /** How many jobs it does at once. */
  seats: number;
  /** When a used-up one is asked again. */
  until?: number;
  /** The other node whose jobs this provider collects, when that is not this one. */
  node?: string;
  jobs: SeatJob[];
}

export interface HomesView {
  homes: Home[];
  providers?: Provider[];
  terminals: HomeSeat[];
  checks: NodeCheck[];
  /** Nodes whose provider sign-in lines the page shows: this node first, then paired nodes. */
  nodes?: string[];
  /** All computers, so that a home or an account can be given to one. */
  computers?: Computer[];
}

export interface SignIn {
  state: 'waiting' | 'signed_in' | 'in_use' | 'failed' | 'none';
  url?: string;
  email?: string;
  /** The node that uses the account already, for in_use. */
  node?: string;
}

/** RoleSource is a model, or the seat pool, that a role can be given to. */
export interface RoleSource {
  name: string;
  pool?: boolean;
  /** It costs money each time. */
  paid?: boolean;
  family: string;
  backends: string[];
  /** How many of the backends can take work now. */
  serving: number;
  waits?: string;
  waits_until?: number;
  /** Why it may not have a role, by role. */
  barred?: Record<string, string>;
}

export interface RoleView {
  role: string;
  sources: RoleSource[];
  /** The project this was asked for chose these itself. */
  own?: boolean;
}

export interface RolesView {
  roles: RoleView[];
  models: RoleSource[];
}

function rolesPath(project: string): string {
  return project ? `/api/projects/${encodeURIComponent(project)}/roles` : '/api/roles';
}

function effortPath(project: string, effort: number): string {
  return `/api/projects/${encodeURIComponent(project)}/efforts/${effort}`;
}

export type SettingKind = 'number' | 'slider' | 'time' | 'switch' | 'choice' | 'text' | 'long' | 'folders';

/** Setting is one row of the "All settings" page; values are text, the way they are stored. */
export interface Setting {
  key: string;
  group: string;
  label: string;
  help: string;
  kind: SettingKind;
  default: string;
  value: string;
  choices?: string[];
}

/** ComputerUse is what all programs together use of the computer. A share below 0 could not be measured. */
export interface ComputerUse {
  processors: number;
  disk: number;
  memory_free: number;
  memory_total: number;
}

/** ComputerLimit is a limit of the owner's on what AF adds to that. */
export interface ComputerLimit {
  key: string;
  label: string;
  help: string;
  unit: string;
  min: number;
  max: number;
  default: number;
  value: number;
}

export interface ComputerView {
  in_use: ComputerUse;
  limits: ComputerLimit[];
  /** Which limit keeps AF from starting something now, empty when none does. */
  busy: string;
  /** The watched command that uses the most memory now, null when there is none. Memory is in bytes. */
  biggest_command?: { memory: number; kind: string; project: string; task: string; role: string; command: string } | null;
  /** The memory limit for one command a stage starts, in GB. */
  memory_per_command_gb?: number;
  /** Why that limit could not be read from the config file, empty when it could. */
  memory_per_command_error?: string;
}

/** MemoryLimitNotice is one report of a command that went over the limit. Amount and limit are bytes and time is Unix ms. */
export interface MemoryLimitNotice {
  time: number;
  amount: number;
  limit: number;
  project: string;
  build: string;
  task: string;
  role: string;
  command: string;
}

export type ProviderProgram = 'grok' | 'codex' | 'opencode';

export interface ProviderLogin {
  state: 'waiting' | 'signed_in' | 'failed' | 'none' | 'not_answering';
  url?: string;
  code?: string;
  email?: string;
  reason?: string;
}

/** homePath names one home, or what is done with it; provider is given when two providers use the same home name. */
function homePath(name: string, provider?: string, doing = ''): string {
  const path = `/api/homes/${encodeURIComponent(name)}${doing}`;
  return provider ? `${path}?provider=${encodeURIComponent(provider)}` : path;
}

export const workApi = {
  computer(): Promise<ComputerView> {
    return apiFetch('/api/computer', { quiet: true });
  },
  /** saveComputerMemoryLimit stores the memory limit for one command, in GB. */
  saveComputerMemoryLimit(gb: number): Promise<void> {
    return apiFetch('/api/computer', { method: 'PUT', body: { memory_per_command_gb: gb }, quiet: true });
  },
  /** firstView is the view of the build screen that the settings name. */
  async firstView(): Promise<string> {
    return (await apiFetch<{ build_view: string }>('/api/settings', { quiet: true })).build_view;
  },

  settings(): Promise<{ settings: Setting[] }> {
    return apiFetch('/api/settings/all', { quiet: true });
  },
  /** saveSetting stores one setting. A list of folders goes as a list, everything else as text. */
  saveSetting(key: string, value: string): Promise<unknown> {
    return apiFetch('/api/settings', { method: 'PUT', body: { [key]: key === 'browse_roots' ? JSON.parse(value) as string[] : value }, quiet: true });
  },
  work(): Promise<WorkBoard> {
    return apiFetch('/api/work', { quiet: true });
  },
  /** roles is who does what, in a project or, without one, everywhere. */
  roles(project = ''): Promise<RolesView> {
    return apiFetch(rolesPath(project), { quiet: true });
  },
  setRole(role: string, sources: string[], project = ''): Promise<RolesView> {
    return apiFetch(`${rolesPath(project)}/${encodeURIComponent(role)}`, { method: 'PUT', body: { sources } });
  },
  /** clearRole makes a project do as everywhere again. */
  clearRole(project: string, role: string): Promise<RolesView> {
    return apiFetch(`${rolesPath(project)}/${encodeURIComponent(role)}`, { method: 'DELETE' });
  },
  nodes(): Promise<NodesView> {
    return apiFetch('/api/nodes', { quiet: true });
  },
  /** useNodes lets this node work with others. */
  useNodes(): Promise<unknown> {
    return apiFetch('/api/settings', { method: 'PUT', body: { peers_enabled: 'on' }, quiet: true });
  },
  /** moveHome gives a home to a node: now stops its running jobs, force does not wait for a silent node, pin
   *  keeps it there or leaves the place to AF again. */
  moveHome(home: string, node: string, how: { now?: boolean; force?: boolean; pin?: boolean }): Promise<NodesView> {
    return apiFetch(`/api/nodes/homes/${encodeURIComponent(home)}`, { method: 'PUT', body: { node, ...how } });
  },
  changeNode(node: string, change: { rank?: number; draining?: boolean }): Promise<NodesView> {
    return apiFetch(`/api/nodes/${encodeURIComponent(node)}`, { method: 'PUT', body: change });
  },
  removeNode(node: string): Promise<NodesView> {
    return apiFetch(`/api/nodes/${encodeURIComponent(node)}`, { method: 'DELETE' });
  },
  homes(): Promise<HomesView> {
    return apiFetch('/api/homes', { quiet: true });
  },
  switchHome(name: string, on: boolean, provider?: string, node?: string): Promise<HomesView> {
    return apiFetch(homePath(name, provider), { method: 'PUT', body: { on, node } });
  },
  setAccount(name: string, account: string, provider?: string): Promise<HomesView> {
    return apiFetch(homePath(name, provider), { method: 'PUT', body: { account } });
  },
  setFast(name: string, fast: boolean, provider?: string): Promise<HomesView> {
    return apiFetch(homePath(name, provider), { method: 'PUT', body: { fast } });
  },
  /** clearUsedUp puts a used-up model of a home back to work at once (R8). */
  clearUsedUp(name: string, model: string, provider?: string): Promise<HomesView> {
    return apiFetch(homePath(name, provider, '/used-up/clear'), { method: 'POST', body: { model } });
  },
  /** switchProvider lets a provider work for a computer, or not. */
  switchProvider(name: string, node: string, on: boolean): Promise<HomesView> {
    return apiFetch(`/api/providers/${encodeURIComponent(name)}/switch`, { method: 'PUT', body: { node, on } });
  },
  nameProvider(name: string, account: string): Promise<unknown> {
    return apiFetch(`/api/backends/${encodeURIComponent(name)}`, { method: 'PATCH', body: { account } });
  },
  /** signIn starts a sign-in on a seat of the home, or with poll asks how the one that is going stands. */
  signIn(seat: string, poll: boolean, node?: string): Promise<SignIn> {
    return apiFetch(`/api/seats/managed/${encodeURIComponent(seat)}/login`, { method: 'POST', body: { poll, node }, quiet: poll });
  },
  setOrder(efforts: number[]): Promise<WorkBoard> {
    return apiFetch('/api/work/order', { method: 'PUT', body: { efforts } });
  },
  build(project: string, effort: number): Promise<BuildView> {
    return apiFetch(`${effortPath(project, effort)}/build`, { quiet: true });
  },
  /** buildOn has another node do a build, or brings it back when no node is named. */
  buildOn(project: string, effort: number, node: string): Promise<BuildView> {
    return apiFetch(`${effortPath(project, effort)}/node`, { method: 'PUT', body: { node } });
  },
  /** takeBack has a build go on here without waiting for the node that has it. */
  takeBack(project: string, effort: number): Promise<unknown> {
    return apiFetch(`${effortPath(project, effort)}/cancel-move`, { method: 'POST', body: {} });
  },
  /** checkAgain runs the last checks on finished work once more, after one of them held it back. */
  checkAgain(project: string, effort: number): Promise<unknown> {
    return apiFetch(`${effortPath(project, effort)}/release/check-again`, { method: 'POST' });
  },
  log(project: string, effort: number): Promise<LogLine[]> {
    return apiFetch(`${effortPath(project, effort)}/log`);
  },
  questions(project: string, effort: number): Promise<Question[]> {
    return apiFetch(`${effortPath(project, effort)}/questions`, { quiet: true });
  },
  answer(project: string, effort: number, question: number, answer: Answer): Promise<Question[]> {
    return apiFetch(`${effortPath(project, effort)}/questions/${question}/answer`, { method: 'POST', body: answer });
  },
  plan(project: string, effort: number): Promise<PlanView> {
    return apiFetch(`${effortPath(project, effort)}/plan`, { quiet: true });
  },
  requirements(project: string, effort: number): Promise<{ json: FrdDocument }> {
    return apiFetch(`${effortPath(project, effort)}/frd`, { quiet: true });
  },
  putRequirements(project: string, effort: number, text: string): Promise<unknown> {
    return apiFetch(`${effortPath(project, effort)}/frd/text`, { method: 'PUT', body: { text } });
  },
  agree(project: string, effort: number): Promise<unknown> {
    return apiFetch(`${effortPath(project, effort)}/frd/approve`, { method: 'POST' });
  },
  providerState(program: ProviderProgram, home: string, node: string): Promise<ProviderLogin> {
    return apiFetch(`/api/provider-logins/${encodeURIComponent(program)}/${encodeURIComponent(home)}?node=${encodeURIComponent(node)}`, { quiet: true });
  },
  providerStart(program: ProviderProgram, home: string, node: string): Promise<ProviderLogin> {
    return apiFetch(`/api/provider-logins/${encodeURIComponent(program)}/${encodeURIComponent(home)}/start`, { method: 'POST', body: { node }, quiet: true });
  },
  providerPoll(program: ProviderProgram, home: string, node: string): Promise<ProviderLogin> {
    return apiFetch(`/api/provider-logins/${encodeURIComponent(program)}/${encodeURIComponent(home)}/poll?node=${encodeURIComponent(node)}`, { quiet: true });
  },
};