import { test, run, eq } from './testkit';
import { cardState, columnOf, movedOrder, needOwner, quietProjects } from './projectspage';
import { agoText, durationText } from './bits';
import { parseRoute, routeTo } from './route';
import type { Need, WorkCard } from './workapi';

function card(over: Partial<WorkCard>): WorkCard {
  return { project: 'p', effort: 1, title: 't', phase: 'building', percent: 0, minutes_left: 0, busy: 1, needs: [], ...over };
}

test('a card stands in the column that says what happens to it', () => {
  eq(columnOf(card({ phase: 'building' })), 'building');
  eq(columnOf(card({ phase: 'queued' })), 'building');
  eq(columnOf(card({ phase: 'queued', waiting: 'The plan is made when “x” is finished.' })), 'planning', 'before its plan is made');
  eq(columnOf(card({ phase: 'review' })), 'planning');
  eq(columnOf(card({ phase: 'done' })), 'done');
  eq(columnOf(card({ phase: 'documents' })), 'needs', 'without requirements');
  eq(columnOf(card({ phase: 'documents', effort: undefined })), 'idle', 'a project with nothing going on needs nobody');
  eq(columnOf(card({ phase: 'building', needs: [{ kind: 'build', message: 'held' }] })), 'needs', 'with a held task');
});

test('a project without open work can take new requirements', () => {
  const cards = [card({ project: 'laps', phase: 'done' }), card({ project: 'shelf' }), card({ project: 'shelf', phase: 'done' }), card({ project: 'new', phase: 'documents', effort: undefined })];
  eq(quietProjects(cards), ['laps', 'new']);
});

test('a need names the requirements when its project has several open', () => {
  const need: Need = { kind: 'questions', project: 'laps', effort: 2, message: '7 questions' };
  const old = card({ project: 'laps', effort: 1, title: 'Laps', phase: 'done' });
  const one = card({ project: 'laps', effort: 2, title: 'One runner only', phase: 'questions' });
  eq(needOwner(need, [old, one]), 'laps');
  eq(needOwner(need, [old, one, card({ project: 'laps', effort: 3, title: 'Best lap', phase: 'questions' })]), 'laps, One runner only');
  eq(needOwner({ kind: 'seat', message: 'signed out' }, [one]), '');
});

test('a card says how far it is and what it waits for', () => {
  eq(cardState(card({ percent: 31, minutes_left: 35 })), '31%, about 35 minutes left');
  eq(cardState(card({ percent: 31, busy: 0 })), '31%, waits for a free seat');
  eq(cardState(card({ phase: 'review', waiting: 'Claude is used up' })), 'Claude is used up');
  eq(cardState(card({ percent: 99, busy: 0, step: 'All checks run on the finished program.' })), 'every file is finished, being checked');
  eq(cardState(card({ percent: 40, busy: 0, waiting: 'The computer is busy with other work.' })), '40%, waits: the computer is busy');
  eq(cardState(card({ phase: 'queued' })), 'ready, waits for its turn');
  eq(cardState(card({ phase: 'queued', waiting: 'x' })), 'requirements are clear, planned when its turn comes');
});

test('dragging puts a project where it is dropped', () => {
  eq(movedOrder([1, 2, 3], 3, 1), [3, 1, 2], 'up');
  eq(movedOrder([1, 2, 3], 1, 3), [2, 3, 1], 'down');
});

test('times are told in plain words', () => {
  eq(agoText(1000, 5000), '4s ago');
  eq(agoText(0, 125_000), '2 min ago');
  eq(durationText(1), '1 minute');
  eq(durationText(100), '1 hour 40 minutes');
});

test('the address names the page, the project and the effort', () => {
  eq(parseRoute(routeTo('build', 'tool shelf', 150)), { page: 'build', project: 'tool shelf', effort: 150 });
  eq(parseRoute('#nonsense/x'), { page: 'projects', project: '', effort: 0 });
  eq(parseRoute(''), { page: 'projects', project: '', effort: 0 });
});

void run('projectspage');
