import { test, run, ok, installFakeDom } from './testkit';
import { effortCleanup, effortCleanupText } from './effort-cleanup';

installFakeDom();

const cleaned = (over: Record<string, unknown> = {}) => ({
  clean_summary: { bytes_freed: 1000000, leftovers: [] }, disk_use: 10, total_disk_use: 20, ...over,
}) as never;

test('effort-cleanup shows bytes freed once', () => {
  const t = effortCleanup(cleaned()).textContent;
  ok(t.includes('Bytes freed: 1000000'), 'bytes freed text: ' + t);
  ok(t.split('1000000').length === 2, 'the figure is printed once: ' + t);
});

test('effort-cleanup leftovers line carries path and reason', () => {
  const t = effortCleanup(cleaned({ clean_summary: { bytes_freed: 0, leftovers: [{ path: '/tmp/leftovers', reason: 'not owned by effort' }] } })).textContent;
  ok(t.includes('leftovers') && t.includes('/tmp/leftovers') && t.includes('not owned by effort'), t);
});

test('effort-cleanup shows disk use and the total', () => {
  const t = effortCleanup(cleaned({ disk_use: 5, total_disk_use: 42 })).textContent;
  ok(t.includes('Disk use: 5') && t.includes('Total disk use: 42'), t);
});

test('an effort that was not cleaned shows zeros and no leftovers', () => {
  const t = effortCleanupText({ disk_use: 3, total_disk_use: 4 } as never);
  ok(t.includes('Bytes freed: 0') && t.includes('leftovers: (none)'), t);
});

run('effort-cleanup');
