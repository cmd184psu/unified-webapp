import { test, run, eq, ok, installFakeDom, FakeEl } from './testkit';
import { effortCleanup, effortCleanupText } from './effort-cleanup';

installFakeDom();

test('effort-cleanup bytes-freed text', () => {
  const el = effortCleanup({ bytes_freed: 1000000, leftovers: [], cleaner_mode: 'live', disk_use: 10, total_disk_use: 20 }) as any;
  ok(el.textContent.includes('Bytes freed: 1000000'), 'bytes freed text: ' + el.textContent);
});

test('effort-cleanup leftovers line', () => {
  const el = effortCleanup({ bytes_freed: 0, leftovers: [{ path: '/tmp/leftovers', reason: 'not owned by effort' }], cleaner_mode: 'live', disk_use: 10, total_disk_use: 20 }) as any;
  ok(el.textContent.includes('leftovers'), 'leftovers word: ' + el.textContent);
  ok(el.textContent.includes('/tmp/leftovers'), 'path: ' + el.textContent);
  ok(el.textContent.includes('not owned by effort'), 'reason: ' + el.textContent);
});

test('effort-cleanup script and NOT RUN state', () => {
  const el = effortCleanup({ id: 7, bytes_freed: 0, leftovers: [], cleaner_mode: 'script', disk_use: 10, total_disk_use: 20 }) as any;
  ok(el.textContent.includes('cleanup-effort-7.sh'), 'script path: ' + el.textContent);
  ok(el.textContent.includes('NOT RUN'), 'not run marker: ' + el.textContent);
});

test('effort-cleanup total disk use', () => {
  const el = effortCleanup({ bytes_freed: 0, leftovers: [], cleaner_mode: 'live', disk_use: 5, total_disk_use: 42 }) as any;
  ok(el.textContent.includes('Total disk use: 42'), 'total: ' + el.textContent);
});

test('effort-cleanup text helper independent', () => {
  const t = effortCleanupText({ bytes_freed: 3, leftovers: [], cleaner_mode: 'live', disk_use: 1, total_disk_use: 2 });
  ok(t.includes('3'), 'text helper');
});

run('effort-cleanup');