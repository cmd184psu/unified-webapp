import { test, run, eq } from './testkit';
import { choices, rolesHeadline, sourceNote } from './backendspage';
import type { RoleSource, RolesView } from './workapi';

function source(over: Partial<RoleSource>): RoleSource {
  return { name: 'beam', family: 'beam', backends: ['k1', 'k2'], serving: 2, ...over };
}

function view(...workers: RoleSource[]): RolesView {
  return { roles: [{ role: 'worker', sources: workers }], models: [] };
}

test('the page says when nobody has a job, and when a job only waits', () => {
  eq(rolesHeadline(view(source({}))), { kind: 'fine', head: 'Every job has a model ready.', text: 'Nothing needs you.' });
  eq(rolesHeadline(view()).head, 'Nobody can write code.');
  eq(rolesHeadline(view()).kind, 'needs');
  const usedUp = source({ name: 'claude', backends: ['claude'], serving: 0, waits: 'used up' });
  eq(rolesHeadline(view(usedUp)).kind, 'waits');
  eq(rolesHeadline(view(usedUp, source({}))).kind, 'fine', 'another model of the role can do it');
});

test('a model says where it comes from', () => {
  eq(sourceNote(source({ pool: true, backends: ['a', 'b', 'c'], serving: 3 })), '3 seats now');
  eq(sourceNote(source({})), '2 keys');
  eq(sourceNote(source({ serving: 1 })), '1 of 2 keys can work');
  eq(sourceNote(source({ backends: ['claude'], serving: 1 })), 'claude');
  eq(sourceNote(source({ backends: ['claude'], serving: 0, waits: 'used up' })), 'used up, waits');
});

test('a job is offered what it does not have yet', () => {
  const roles: RolesView = { roles: [{ role: 'reviewer', sources: [source({})] }], models: [source({}), source({ name: 'solar' })] };
  eq(choices(roles, 'reviewer').map((s) => s.name), ['solar']);
});

void run('backendspage');
