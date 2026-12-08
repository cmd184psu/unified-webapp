import { test, run, eq, ok, installFakeDom, FakeEl, asEl, byField, byAttr, button, flush, findAll } from './testkit';
import { FamiliesEditor, type FamiliesDeps } from './families';
import { ApiError, type Family } from './api';

installFakeDom();

function harness(init: Family[] = [], over: Partial<FamiliesDeps> = {}) {
  const host = new FakeEl('DIV');
  const log: string[] = [];
  const bodies: Record<string, unknown> = {};
  let families = init.map((f) => ({ ...f }));
  const confirmAnswers: boolean[] = [];
  const deps: FamiliesDeps = {
    listFamilies: async () => families.map((f) => ({ ...f })),
    addFamily: async (nameOrFamily: unknown) => {
      const name = String(nameOrFamily);
      log.push('add:' + name);
      bodies.add = name;
      const f: Family = { name, created: '', updated: '' } as unknown as Family;
      families = [...families, f];
      return f;
    },
    renameFamily: async (oldName: string, newNameOrOpts: unknown) => {
      const newName = String(newNameOrOpts);
      log.push('rename:' + oldName + ':' + newName);
      bodies.rename = { oldName, newName };
      families = families.map((f) => (f.name === oldName ? { ...f, name: newName } : f));
      return families.find((f) => f.name === newName)!;
    },
    deleteFamily: async (name, confirmOrOpts) => {
      log.push('delete:' + name + ':' + JSON.stringify(confirmOrOpts));
      bodies.delete = { name, confirmOrOpts };
      families = families.filter((f) => f.name !== name);
    },
    confirm: async (m, label) => { log.push('confirm:' + (label ?? '')); bodies.confirm = m; return true; },
    notify: (m) => { log.push('notify:' + m); },
    ...over,
  };
  const ed = new FamiliesEditor(asEl(host), deps);
  return { host, ed, log, bodies, families: () => families };
}

test('families: add creates a new family', async () => {
  const t = harness([]);
  const stop = t.ed.mount();
  await flush();
  byField(t.host, 'name').value = 'fake-a';
  button(t.host, 'Add').click();
  await flush();
  ok(t.log.includes('add:fake-a'), 'add called');
  ok(t.host.textContent.includes('fake-a'), 'listed');
  stop();
});

test('families: rename keeps labels (renames family)', async () => {
  const t = harness([{ name: 'fake-a', created: '', updated: '' } as Family]);
  const stop = t.ed.mount();
  await flush();
  const row = byAttr(t.host, 'data-family', 'fake-a')[0];
  const input = findAll(row, (e) => e.getAttribute('data-field') === 'name')[0];
  input.value = 'fake-a-renamed';
  button(row, 'Rename').click();
  await flush();
  ok(t.log.some((l) => l.startsWith('rename:fake-a:')), 'rename called');
  ok(t.host.textContent.includes('fake-a-renamed'), 'renamed shown');
  stop();
});

test('families: delete after confirmation', async () => {
  const t = harness([{ name: 'fake-b', created: '', updated: '' } as Family]);
  const stop = t.ed.mount();
  await flush();
  const row = byAttr(t.host, 'data-family', 'fake-b')[0];
  button(row, 'Delete').click();
  await flush();
  ok(t.log.some((l) => l.startsWith('confirm:')), 'asked first');
  ok(t.log.some((l) => l.startsWith('delete:fake-b')), 'deleted');
  eq(byAttr(t.host, 'data-family', 'fake-b').length, 0, 'removed from list');
  stop();
});

void run('agentflow-families');
