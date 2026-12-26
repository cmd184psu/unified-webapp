// The "Clean" part of the settings page: how big Go's build cache is, and the two ways to clear space.
import { test, run, eq, ok, installFakeDom, FakeEl, byAttr } from './testkit';
import { CleanPanel, type CleanCalls } from './cleanpanel';

installFakeDom();
(document as unknown as { body: FakeEl }).body = new FakeEl('BODY');
Object.assign(FakeEl.prototype, { dataset: {}, contains: () => true });
(FakeEl.prototype as unknown as { querySelector: () => null }).querySelector = () => null;

const asked: string[] = [];
let size = 51 * 2 ** 30;

const calls: CleanCalls = {
  goCache: () => Promise.resolve({ path: '/caches/go-build', bytes: size }),
  clearGoCache: () => { asked.push('clear'); size = 0; return Promise.resolve({ path: '/caches/go-build', bytes: size }); },
  pruneStageHomes: () => { asked.push('prune'); return Promise.resolve({ pruned: 2 }); },
};

test('it shows the size of the Go build cache and clears it', async () => {
  const panel = new CleanPanel(calls);
  await panel.load();
  const host = panel.host as unknown as FakeEl;
  ok(host.textContent.includes('51.0 GB'), host.textContent);
  ok(await panel.press('clean-go-cache'), 'the button is one of this panel');
  eq(asked.join(), 'clear');
  ok(host.textContent.includes('0.0 GB'), host.textContent);
});

test('it clears old work folders, and leaves other buttons alone', async () => {
  asked.length = 0;
  const panel = new CleanPanel(calls);
  await panel.load();
  eq(byAttr(panel.host as unknown as FakeEl, 'data-do', 'clean-folders').length, 1, 'buttons for the folders');
  ok(await panel.press('clean-folders'), 'the folders button is one of this panel');
  eq(asked.join(), 'prune');
  ok(!(await panel.press('something-else')), 'other buttons are left alone');
});

void run('cleanpanel');
