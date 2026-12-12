import { test, run, eq, ok, installFakeDom, FakeEl, byField, allByField, flush, findAll } from './testkit';
import { FamiliesList, type FamiliesDeps } from './familieslist';
import { ApiError, type Family } from './api';

installFakeDom();

const family = (name: string): Family => ({ name, created: '', updated: '' });

interface Calls {
  confirms: number;
  messages: string[];
  deletes: Array<{ name: string; confirm: boolean }>;
}

function harness(names: string[] = [], inUse: string[] = [], confirmed = true) {
  const state = [...names];
  const used = new Set(inUse);
  const calls: Calls = { confirms: 0, messages: [], deletes: [] };
  const deps: FamiliesDeps = {
    listFamilies: async () => state.map(family),
    addFamily: async (name) => {
      state.push(name);
      return family(name);
    },
    renameFamily: async (oldName, newName) => {
      const i = state.indexOf(oldName);
      if (i >= 0) state[i] = newName;
      return family(newName);
    },
    deleteFamily: async (name, confirm = false) => {
      calls.deletes.push({ name, confirm });
      if (used.has(name) && !confirm) throw new ApiError(409, `family "${name}" is in use`);
      const i = state.indexOf(name);
      if (i >= 0) state.splice(i, 1);
    },
    confirm: async (message) => {
      calls.confirms++;
      calls.messages.push(message);
      return confirmed;
    },
  };
  return { view: new FamiliesList(deps), state, calls };
}

const host = (view: FamiliesList): FakeEl => view.el as unknown as FakeEl;

const action = (view: FamiliesList, name: string): FakeEl[] =>
  findAll(host(view), (e) => e.getAttribute('data-action') === name);

test('FL1: the list shows names, one Add field and button, and Rename and Delete per name', async () => {
  const t = harness(['alpha', 'beta']);
  await t.view.load();
  ok(t.view.el.textContent.includes('alpha') && t.view.el.textContent.includes('beta'), 'names shown');
  eq(allByField(host(t.view), 'name').length, 1, 'one add field');
  eq(action(t.view, 'add-family').length, 1, 'one add button');
  eq(allByField(host(t.view), 'rename').length, 2, 'one rename field per name');
  eq(action(t.view, 'rename-family').length, 2, 'one rename button per name');
  eq(action(t.view, 'delete-family').length, 2, 'one delete button per name');
});

test('FL2: add a family', async () => {
  const t = harness([]);
  await t.view.load();
  byField(host(t.view), 'name').value = 'gamma';
  action(t.view, 'add-family')[0].click();
  await flush();
  ok(t.view.el.textContent.includes('gamma'), 'added name shown');
  eq(t.state, ['gamma']);
  eq(byField(host(t.view), 'name').value, '', 'add field cleared');
});

test('FL3: rename a family', async () => {
  const t = harness(['alpha']);
  await t.view.load();
  allByField(host(t.view), 'rename')[0].value = 'omega';
  action(t.view, 'rename-family')[0].click();
  await flush();
  ok(t.view.el.textContent.includes('omega'), 'renamed name shown');
  ok(!t.view.el.textContent.includes('alpha'), 'old name gone');
  eq(t.state, ['omega']);
});

test('FL4: delete a family that is not in use does not ask', async () => {
  const t = harness(['alpha']);
  await t.view.load();
  action(t.view, 'delete-family')[0].click();
  await flush();
  ok(!t.view.el.textContent.includes('alpha'), 'deleted');
  eq(t.state, []);
  eq(t.calls.confirms, 0, 'no confirmation when unused');
  eq(t.calls.deletes, [{ name: 'alpha', confirm: false }]);
});

test('FL5: deleting a family in use asks first and confirms its models return to self', async () => {
  const t = harness(['alpha', 'beta'], ['alpha'], true);
  await t.view.load();
  action(t.view, 'delete-family')[0].click();
  await flush();
  eq(t.calls.confirms, 1, 'asked first');
  ok(t.calls.messages[0].includes('self'), 'asks before returning the models to self');
  eq(t.calls.deletes, [{ name: 'alpha', confirm: false }, { name: 'alpha', confirm: true }], 'retried as confirmed');
  eq(t.state, ['beta']);
  ok(!t.view.el.textContent.includes('alpha') && t.view.el.textContent.includes('beta'), 'only the in-use family went');
});

test('FL6: cancelling the in-use confirmation keeps the family', async () => {
  const t = harness(['alpha'], ['alpha'], false);
  await t.view.load();
  action(t.view, 'delete-family')[0].click();
  await flush();
  eq(t.calls.confirms, 1, 'asked first');
  eq(t.state, ['alpha']);
  ok(t.view.el.textContent.includes('alpha'), 'kept when cancelled');
  eq(t.calls.deletes, [{ name: 'alpha', confirm: false }], 'no confirmed call');
});

void run('agentflow-familieslist');
