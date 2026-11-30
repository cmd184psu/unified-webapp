import { test, run, eq, ok, installFakeDom, FakeEl, asEl, findAll } from './testkit';
import { AttentionBanner, itemKey, titleWith } from './attention';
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

void run('agentflow-attention');
