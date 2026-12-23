import { test, run, eq, ok, installFakeDom, FakeEl, asEl, byField, button, flush, findAll } from './testkit';
import { SettingsView, LIMIT_FIELDS, type SettingsDeps } from './settings';
import { ApiError, type OpenCodeStatus, type Settings } from './api';

installFakeDom();

const SETTINGS: Settings = {
  max_attempts: 5, stuck_threshold: 3, max_infra_retries: 5, plan_max_rounds: 5, stall_minutes: 10, acceptance_rounds: 2, review_panel: 1, risky_review_panel: 2,
  worker_timeout: '30m0s', review_timeout: '15m0s', plan_timeout: '20m0s', verify_timeout: '20m0s', merger_timeout: '30m0s', resolver_mode: 'advise',
  opencode_path: 'opencode', botchat_url: '', botchat_key_file: '', botchat_mode: 'mirror', verify_slots: 2, context_floor_tokens: 16384, backend_cooldown: '2m0s',
  coordinator_check_minutes: 60, coordinator_runs_per_day: 24, coordinator_timeout: '30m0s', coordinator_actions_per_run: 20,
  coordinator_runbook: '~/work/coordinator/BEAM-COORD.md',
  rulings_file: '', rulings_file_area_map: '',
};

function harness(over: Partial<SettingsDeps> = {}) {
  const host = new FakeEl('DIV');
  const calls: string[] = [];
  const sent: Record<string, unknown>[] = [];
  const picked: { path: string | null } = { path: null };
  const deps: SettingsDeps = {
    settings: async () => ({ ...SETTINGS }),
    putSettings: async (s) => { sent.push(s); return { ...SETTINGS, ...s }; },
    opencodeVersion: async (refresh) => {
      calls.push('oc:' + !!refresh);
      return refresh ? { status: 'ok', version: '2.0.0' } : { status: 'ok', version: '1.0.0' };
    },
    restartStatus: async () => ({ state: 'idle', open_stages: 0, pid: 1, started: 0 }),
    restartService: async (cancel) => { calls.push('restart:' + cancel); return { state: 'draining', open_stages: 2, pid: 1, started: 0, plan: { requested: '', cancel_running: cancel, paused: [] } }; },
    cancelRestart: async () => { calls.push('cancel-restart'); return { state: 'idle', open_stages: 0, pid: 1, started: 0 }; },
    serviceHold: async () => ({ active: false, open_stages: 0 }),
    holdService: async (reason) => { calls.push('hold:' + reason); return { active: true, reason, paused: [], open_stages: 1 }; },
    liftHold: async () => { calls.push('lift-hold'); return { active: false, open_stages: 0 }; },
    pruneStageHomes: async () => ({ pruned: 0 }),
    pickDir: async (start) => { calls.push('pick:' + start); return picked.path; },
    notify: (m) => { calls.push('notify:' + m); },
    ...over,
  };
  const view = new SettingsView(asEl(host), deps);
  return { host, view, calls, sent, picked };
}

test('CF1: every limit, verify slots, cooldown and the opencode path are shown with their values', async () => {
  const t = harness();
  const stop = t.view.mount();
  await flush();
  for (const f of LIMIT_FIELDS) ok(byField(t.host, f.key).value === String(SETTINGS[f.key]), 'value of ' + f.key);
  eq(byField(t.host, 'verify_slots').value, '2');
  eq(byField(t.host, 'backend_cooldown').value, '2m0s');
  eq(byField(t.host, 'opencode_path').value, 'opencode'); eq(byField(t.host, 'lint_mode').value, 'warn');
  stop();
});

test('OC1: the opencode version is shown and the refresh button probes again', async () => {
  const t = harness();
  const stop = t.view.mount();
  await flush();
  ok(t.host.textContent.includes('version 1.0.0'), 'cached version');
  button(t.host, 'Refresh').click();
  await flush();
  ok(t.host.textContent.includes('version 2.0.0'), 'refreshed version: ' + t.host.textContent);
  eq(t.calls.filter((c) => c.startsWith('oc:')), ['oc:false', 'oc:true']);
  stop();
});

test('H25: Restart service asks the server, then shows the wait and a way to cancel it', async () => {
  const t = harness();
  const stop = t.view.mount();
  await flush();
  button(t.host, 'Restart service').click();
  await flush();
  eq(t.calls.filter((c) => c.startsWith('restart:')), ['restart:false']);
  ok(t.host.textContent.includes('Restarting when the 2 running stages end'), 'waiting message: ' + t.host.textContent);
  button(t.host, 'Cancel restart').click();
  await flush();
  eq(t.calls.filter((c) => c === 'cancel-restart').length, 1);
  ok(byField(t.host, 'cancel_running') !== undefined, 'the restart button is back');
  stop();
});

test('AF10: holding the service shows its reason, and lifting it asks the server', async () => {
  const t = harness();
  const stop = t.view.mount();
  await flush();
  byField(t.host, 'hold_reason').value = 'changing a backend by hand';
  button(t.host, 'Hold service').click();
  await flush();
  eq(t.calls.filter((c) => c.startsWith('hold:')), ['hold:changing a backend by hand']);
  ok(t.host.textContent.includes('Service held: changing a backend by hand'), 'hold shown: ' + t.host.textContent);
  button(t.host, 'Lift hold').click();
  await flush();
  eq(t.calls.filter((c) => c === 'lift-hold').length, 1);
  ok(byField(t.host, 'hold_reason') !== undefined, 'the hold control is back');
  stop();
});

test('a failed probe shows its error text literally', async () => {
  const evil = '<img src=x onerror=alert(1)>';
  const t = harness({ opencodeVersion: async (): Promise<OpenCodeStatus> => ({ status: 'unavailable', error: evil }) });
  const stop = t.view.mount();
  await flush();
  ok(t.host.textContent.includes(evil), 'literal');
  ok(findAll(t.host, (e) => e.tagName === 'IMG').length === 0, 'no img element');
  stop();
});

test('save sends every field and confirms', async () => {
  const t = harness();
  const stop = t.view.mount();
  await flush();
  byField(t.host, 'max_attempts').value = ' 7 ';
  await t.view.saveNow();
  await flush();
  eq(t.sent.length, 1);
  eq(t.sent[0].max_attempts, '7');
  eq(Object.keys(t.sent[0]).length, LIMIT_FIELDS.length + 19); eq(byField(t.host, 'lint_mode').value, 'warn'); eq(t.sent[0].lint_mode, 'warn'); // + lint mode, review repair limit, verify slots, context floor, backend cooldown, browse roots, BotChat address, key file, mode, minimum running efforts, plan revise limit, stage home keep days, log keep days, minimum free space, coordinator check minutes, runs per day, timeout, actions per run, runbook
  stop();
});

test('the BotChat switch saves mirror when off and dispatch when on', async () => {
  const t = harness();
  const stop = t.view.mount();
  await flush();
  const sw = byField(t.host, 'botchat_dispatch') as unknown as { checked: boolean };
  eq(sw.checked, false);
  byField(t.host, 'max_attempts').value = '4';
  await t.view.saveNow();
  await flush();
  eq(t.sent[0].botchat_mode, 'mirror');
  sw.checked = true;
  byField(t.host, 'max_attempts').value = '5';
  await t.view.saveNow();
  await flush();
  eq(t.sent[1].botchat_mode, 'dispatch');
  stop();
});

test('AC-SV1 (UI): a 400 naming a field shows its message next to that field only', async () => {
  const t = harness({
    putSettings: async () => { throw new ApiError(400, 'stuck_threshold must not exceed max_attempts (3)', 'stuck_threshold'); },
  });
  const stop = t.view.mount();
  await flush();
  byField(t.host, 'max_attempts').value = '9';
  await t.view.saveNow();
  await flush();
  const row = byField(t.host, 'stuck_threshold').parentNode as FakeEl;
  const msgs = findAll(row, (e) => e.className === 'field-error' && e.textContent !== '');
  eq(msgs.map((m) => m.textContent), ['stuck_threshold must not exceed max_attempts (3)']);
  const other = byField(t.host, 'max_attempts').parentNode as FakeEl;
  eq(findAll(other, (e) => e.className === 'field-error')[0].textContent, '');
  eq(findAll(t.host, (e) => e.className === 'field-error' && e.textContent !== '').length, 1);
  stop();
});

test('an error that names no field lands in the form-level line', async () => {
  const t = harness({ putSettings: async () => { throw new ApiError(500, 'disk full'); } });
  const stop = t.view.mount();
  await flush();
  byField(t.host, 'max_attempts').value = '9';
  await t.view.saveNow();
  await flush();
  eq(findAll(t.host, (e) => e.className === 'field-error' && e.textContent !== '').map((e) => e.textContent), ['disk full']);
  stop();
});

test('H1: no text asks for a restart; saving applies at once', async () => {
  const t = harness();
  const stop = t.view.mount();
  await flush();
  // The Service section has the restart button on purpose (H25); no other text may ask for one.
  const service = findAll(t.host, (e) => e.getAttribute('data-role') === 'service')[0];
  ok(service !== undefined && /restart/i.test(service.textContent), 'the Service section offers the restart');
  ok(!/restart/i.test(t.host.textContent.replace(service.textContent, '')), 'no restart text outside the Service section');
  stop();
});

test('H1: browse roots are listed, added through the picker (no typing), removed, and saved as a list', async () => {
  const t = harness({ settings: async () => ({ ...SETTINGS, browse_roots: ['/srv'] }) });
  const stop = t.view.mount();
  await flush();
  eq(findAll(t.host, (e) => e.getAttribute('data-root') !== null).map((e) => e.textContent), ['/srv']);
  eq(findAll(t.host, (e) => e.getAttribute('data-field') === 'browse_roots').length, 0);
  t.picked.path = '/home/me';
  button(t.host, 'Add folder').click();
  await flush();
  eq(t.calls.filter((c) => c.startsWith('pick:')), ['pick:/srv']);
  t.picked.path = '/srv';
  button(t.host, 'Add folder').click();
  await flush();
  eq(findAll(t.host, (e) => e.getAttribute('data-root') !== null).length, 2);
  await t.view.saveNow();
  await flush();
  eq(t.sent[0].browse_roots, ['/srv', '/home/me']);
  button(t.host, 'Remove').click();
  await flush();
  await t.view.saveNow();
  await flush();
  eq(t.sent[1].browse_roots, ['/home/me']);
  stop();
});

test('H1: a cancelled picker adds nothing', async () => {
  const t = harness();
  const stop = t.view.mount();
  await flush();
  button(t.host, 'Add folder').click();
  await flush();
  eq(findAll(t.host, (e) => e.getAttribute('data-root') !== null).length, 0);
  stop();
});

test('moving a project previews placement and confirms the same request', async () => {
 const requests: Array<{request_id:string;project:string;effort?:number;preview:boolean}> = [];
 const t=harness({peers:async()=>({peers:[{name:'builder',base_url:'https://fixture',host_header:'',protocol:1,enabled:true}]}),
 moveWork:async(peer,body)=>{eq(peer,'builder');requests.push(body);return body.preview?{compatible:true}:[{status:'draining'}];}});
 const stop=t.view.mount();await flush();
 byField(t.host,'transfer_project').value='game';
 button(t.host,'Check move').click();await flush();
 ok(t.host.textContent.includes('open and future efforts'),'placement scope shown before confirmation');
 button(t.host,'Confirm move').click();await flush();
 eq(requests.length,2);eq(requests[0].preview,true);eq(requests[1].preview,false);
 eq(requests[0].request_id,requests[1].request_id);eq(requests[1].effort,undefined);stop();
});
void run('agentflow-settings');
