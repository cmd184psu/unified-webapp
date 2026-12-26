// What the owner sees of a new wording: which words go and which come.
import { test, run, eq, ok, installFakeDom } from './testkit';
import { compareWording, countWords } from './wording';
import { changeText } from './questioncard';
import type { Question } from './workapi';

installFakeDom();

const OLD = 'Table tests cover war, peace, barbarians, two candidates, equal strength, air units, and a unit aboard a ship.';

function asks(text: string, old = OLD): string {
  const question = { id: 1, source: '', kind: 'unclear', problem: '', state: 'open', changes: [], lines: [{ requirement: 'AC2', text: old }] } as Question;
  return changeText(question, { requirement: 'AC2', text }).textContent ?? '';
}

test('the words that go and the words that come are told apart', () => {
  eq(compareWording('A loan lasts 7 days.', 'A loan lasts 14 days.'), [
    { fate: 'kept', text: 'A loan lasts' }, { fate: 'gone', text: '7' }, { fate: 'new', text: '14' }, { fate: 'kept', text: 'days.' },
  ]);
  eq(countWords(compareWording('', 'All of it.'), 'new'), 3);
  eq(countWords(compareWording('All of it.', ''), 'gone'), 3);
});

test('a wording that drops much of a line says so', () => {
  const card = asks('Table tests cover a unit aboard a ship.');
  ok(card.includes('This takes out 10 of the 18 words that stand there now.'), card);
  ok(card.includes('barbarians'), 'what would be lost can be read');
});

test('a small change needs no warning', () => {
  const card = asks(OLD.replace('air units', 'aircraft'));
  ok(!card.includes('takes out'), card);
  ok(card.includes('aircraft,') && card.includes('air units,'), card);
});

test('a line that goes and a new line are shown as such', () => {
  ok(asks('').includes('This line goes.'), asks(''));
  ok(!asks('Something new that must be decided first.', '').includes('takes out'), 'nothing is lost');
});

void run('agentflow-wording');
