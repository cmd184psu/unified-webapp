import { test, run, eq, ok, installFakeDom, FakeEl, asEl, findAll } from './testkit';
import { AttentionBanner, itemKey, titleWith, MUTE_KEY, isAttentionMuted, setAttentionMuted, resetPreparedAudio } from './attention';
import type { AttentionItem } from './api';

installFakeDom();

const item = (over: Partial<AttentionItem> = {}): AttentionItem => ({ project: 'p', effort: 3, kind: 'draft_failed', message: 'the draft failed', since: 1, ...over });

test('the count goes in the title once', () => {
  eq(titleWith('AgentFlow', 2), '(2) AgentFlow');
  eq(titleWith('(2) AgentFlow', 1), '(1) AgentFlow');
  eq(titleWith('(2) AgentFlow', 0), 'AgentFlow');
});

test('the banner lists what stopped and hides when nothing waits', async () => {
  const host = new FakeEl('DIV');
  const list = [item(), item({ effort: 4, task: 'T8', kind: 'task_halted', message: 'T8 is exhausted' })];
  const b = new AttentionBanner(asEl(host), { attention: async () => list });
  await b.load();
  ok(!host.hasAttribute('hidden'), 'shown');
  ok(host.textContent.includes('2 items need attention') && host.textContent.includes('T8 is exhausted'), host.textContent);
  list.length = 0;
  await b.load();
  ok(host.hasAttribute('hidden'), 'hidden when empty');
});

test('a task that needs files shows them and an Allow button that allows them', async () => {
  const host = new FakeEl('DIV');
  const list = [item({ task: 'T005', kind: 'task_needs_files', message: 'T005 needs files', needs_files: [{ path: 'src/game/state.go', reason: 'a TruceTurns field' }] })];
  const calls: string[] = [];
  const b = new AttentionBanner(asEl(host), {
    attention: async () => list,
    allowTaskFiles: async (slug: string, id: number, key: string) => { calls.push(`${slug}/${id}/${key}`); list.length = 0; return {} as never; },
  });
  await b.load();
  ok(host.textContent.includes('src/game/state.go') && host.textContent.includes('a TruceTurns field'), host.textContent);
  const btns = findAll(host, (e) => e.getAttribute('data-role') === 'allow-files');
  eq(btns.length, 1);
  btns[0].click();
  await new Promise((r) => setTimeout(r, 0));
  eq(calls.join(','), 'p/3/T005');
});

test('an item is keyed by what makes it new', () => {
  ok(itemKey(item()) !== itemKey(item({ since: 2 })), 'a later failure is a new item');
  eq(itemKey(item()), itemKey(item()));
});

test('a guidance flood stays out of the action count and popups across polls', async () => {
  await withNotifications(async (body, notifications) => {
    const host = new FakeEl('DIV');
    const conflict = item({ task: 'T001', kind: 'conflicting_guidance' });
    const summary = item({ project: '', effort: 0, kind: 'conflicting_guidance_summary' });
    const started = item({ kind: 'started_from_backlog' });
    let rows: AttentionItem[] = [];
    const banner = new AttentionBanner(asEl(host), { attention: async () => rows });
    await banner.load();
    for (let poll = 1; poll <= 3; poll++) {
      rows = [conflict, conflict, summary, started].map((row, n) => ({ ...row, since: 10 * poll + n }));
      await banner.load();
    }
    eq(toasts(body).length, 0);
    eq(notifications.length, 0);
    eq(findAll(host, (node) => node.tagName === 'LI').length, 3);
    ok(!host.textContent.includes('effort 0'), host.textContent);
    eq(document.title, 'AgentFlow');
  });
});

test('new actionable items make one popup and repeated polls make none', async () => {
  await withNotifications(async (body, notifications) => {
    const host = new FakeEl('DIV');
    let rows = [item()];
    const banner = new AttentionBanner(asEl(host), { attention: async () => rows });
    await banner.load();
    rows = [...rows, item({ kind: 'task_halted', task: 'T1' }), item({ kind: 'task_halted', task: 'T2' })];
    await banner.load();
    await banner.load();
    eq(toasts(body).length, 1);
    eq(notifications.length, 1);
    ok(toasts(body)[0].textContent.includes('2 new items'), toasts(body)[0].textContent);
    rows = [...rows, item({ kind: 'task_halted', task: 'T3' })];
    await banner.load();
    eq(toasts(body).length, 1);
    eq(notifications.length, 2);
    eq(document.title, '(4) AgentFlow');
    rows = [];
    await banner.load();
    eq(toasts(body).length, 0);
  });
});

test('a late response cannot restore cleared attention or repeat a popup', async () => {
  await withNotifications(async (body, notifications) => {
    const host = new FakeEl('DIV');
    const requests: Array<(items: AttentionItem[]) => void> = [];
    const banner = new AttentionBanner(asEl(host), { attention: () => new Promise((resolve) => { requests.push(resolve); }) });
    const first = banner.load();
    const second = banner.load();
    requests[1]([]);
    await second;
    requests[0]([item()]);
    await first;
    ok(host.hasAttribute('hidden'), host.textContent);
    eq(toasts(body).length, 0);
    eq(notifications.length, 0);
  });
});

class ToastElement extends FakeEl {
  dataset: Record<string, string> = {};
  contains(node: FakeEl): boolean { return this === node || findAll(this, (child) => child === node).length > 0; }
  remove(): void { this.parentNode?.removeChild(this); }
}

function toasts(body: FakeEl): FakeEl[] {
  return findAll(body, (node) => node.className === 'ui-toast');
}

async function withNotifications(fn: (body: FakeEl, notifications: string[]) => Promise<void>): Promise<void> {
  const body = new ToastElement('BODY');
  const notifications: string[] = [];
  const previous = globalThis.Notification;
  Object.assign(document, { body, title: 'AgentFlow', createElement: (tag: string) => new ToastElement(tag.toUpperCase()) });
  class FakeNotification {
    static permission = 'granted';
    constructor(_title: string, options: { body: string }) { notifications.push(options.body); }
  }
  globalThis.Notification = FakeNotification as unknown as typeof Notification;
  try {
    await fn(body, notifications);
  } finally {
    globalThis.Notification = previous;
    installFakeDom();
  }
}

test('a new actionable item raises a browser notification with a short sound', async () => {
  await withSound(async (body, notifications, sounds) => {
    const host = new FakeEl('DIV');
    let rows = [item()];
    const b = new AttentionBanner(asEl(host), { attention: async () => rows });
    await b.load();
    rows = [...rows, item({ kind: 'seat_question', task: 'T1' })];
    await b.load();
    eq(notifications.length, 1);
    eq(sounds.length, 1);
    // repeated polls raise neither another notification nor another sound
    await b.load();
    eq(notifications.length, 1);
    eq(sounds.length, 1);
  });
});

test('a seat_blocked item sounds like the other seat items', async () => {
  await withSound(async (_body, notifications, sounds) => {
    const host = new FakeEl('DIV');
    let rows = [item()];
    const b = new AttentionBanner(asEl(host), { attention: async () => rows });
    await b.load();
    rows = [...rows, item({ kind: 'seat_blocked', task: 'T2' })];
    await b.load();
    eq(notifications.length, 1);
    eq(sounds.length, 1);
  });
});

test('the mute toggle persists in localStorage and keeps the notification but silences the sound', async () => {
  await withSound(async (body, notifications, sounds) => {
    const host = new FakeEl('DIV');
    setAttentionMuted(false);
    let rows = [item()];
    const b = new AttentionBanner(asEl(host), { attention: async () => rows });
    await b.load();
    // persist a mute before the new item arrives
    setAttentionMuted(true);
    eq(isAttentionMuted(), true);
    eq(localStorage.getItem(MUTE_KEY), '1');
    rows = [...rows, item({ kind: 'seat_question', task: 'T1' })];
    await b.load();
    eq(notifications.length, 1);
    eq(sounds.length, 0);
    // unmuting removes the persisted flag
    setAttentionMuted(false);
    eq(localStorage.getItem(MUTE_KEY), null);
    // clicking the rendered toggle persists the flag too
    await b.load();
    const btns = findAll(host, (e) => e.getAttribute('data-role') === 'mute');
    ok(btns.length >= 1, 'mute toggle rendered');
    btns[0].click();
    eq(localStorage.getItem(MUTE_KEY), '1');
    btns[0].click();
    eq(localStorage.getItem(MUTE_KEY), null);
  });
});

async function withSound(fn: (body: FakeEl, notifications: string[], sounds: number[]) => Promise<void>): Promise<void> {
  const body = new ToastElement('BODY');
  const notifications: string[] = [];
  const sounds: number[] = [];
  const previousNotification = globalThis.Notification;
  const previousAudio = (globalThis as any).Audio;
  const previousLocalStorage = globalThis.localStorage;
  const store = new Map<string, string>();
  globalThis.localStorage = {
    getItem: (k: string) => (store.has(k) ? (store.get(k) as string) : null),
    setItem: (k: string, v: string) => { store.set(k, v); },
    removeItem: (k: string) => { store.delete(k); },
    clear: () => { store.clear(); },
  } as any;
  Object.assign(document, { body, title: 'AgentFlow', createElement: (tag: string) => new ToastElement(tag.toUpperCase()) });
  class FakeNotification {
    static permission = 'granted';
    constructor(_title: string, options: { body: string }) { notifications.push(options.body); }
  }
  globalThis.Notification = FakeNotification as unknown as typeof Notification;
  class FakeAudio { play() { sounds.push(1); return Promise.resolve(); } }
  (globalThis as any).Audio = FakeAudio;
  try {
    await fn(body, notifications, sounds);
  } finally {
    globalThis.Notification = previousNotification;
    (globalThis as any).Audio = previousAudio;
    globalThis.localStorage = previousLocalStorage;
    resetPreparedAudio();
    installFakeDom();
  }
}

test('setup requests desktop permission and prepares reusable audio', async () => {
  await withSound(async (body, notifications, sounds) => {
    const host = new FakeEl('DIV');
    const FakeNotification = globalThis.Notification as any;
    FakeNotification.permission = 'default';
    let requested = 0;
    FakeNotification.requestPermission = () => { requested++; FakeNotification.permission = 'granted'; return Promise.resolve('granted'); };
    const rows = [item()];
    const b = new AttentionBanner(asEl(host), { attention: async () => rows });
    await b.load();
    await b.setup();
    eq(requested, 1);
    ok((b as any).preparedAudio !== null, 'audio prepared');
    // permission path is idempotent-ish: calling again does not re-request when granted
    await b.setup();
    eq(requested, 1);
  });
});

test('a blocked item shows a silent notification after muting via the rendered toggle', async () => {
  await withSound(async (body, notifications, sounds) => {
    const host = new FakeEl('DIV');
    const FakeNotification = globalThis.Notification as any;
    FakeNotification.permission = 'granted';
    const silentFlags: boolean[] = [];
    class SilentNotification {
      static permission = 'granted';
      constructor(_title: string, options: { body: string; silent?: boolean }) {
        notifications.push(options.body);
        silentFlags.push(!!options.silent);
      }
    }
    globalThis.Notification = SilentNotification as unknown as typeof Notification;
    let rows = [item()];
    const b = new AttentionBanner(asEl(host), { attention: async () => rows });
    await b.load();
    rows = [...rows, item({ kind: 'seat_question', task: 'T1' })];
    await b.load();
    eq(notifications.length, 1);
    eq(silentFlags[0], false);
    // mute through the rendered toggle
    const btns = findAll(host, (e) => e.getAttribute('data-role') === 'mute');
    ok(btns.length >= 1, 'mute toggle rendered');
    btns[0].click();
    // next blocked item notifies silently
    rows = [...rows, item({ kind: 'seat_silent', task: 'T2' })];
    await b.load();
    eq(notifications.length, 2);
    eq(silentFlags[1], true);
    eq(sounds.length, 1); // first (unmuted) sound played; muted item added no sound
  });
});

void run('agentflow-attention');
