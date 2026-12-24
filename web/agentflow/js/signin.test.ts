import { test, run, eq } from './testkit';
import { signInNote } from './signin';

test('an account that another node uses is named, and so is the right one', () => {
  const note = signInNote({ state: 'in_use', email: 'three@example.com', node: 'laptop' }, 'four@example.com');
  eq(note.includes('three@example.com is already used on laptop.'), true);
  eq(note.endsWith('sign in again as four@example.com.'), true);
});

test('a home without an account of its own asks for another one', () => {
  const same = { state: 'in_use' as const, email: 'three@example.com', node: 'laptop' };
  eq(signInNote(same, '').endsWith('as another account.'), true);
  eq(signInNote(same, 'three@example.com').endsWith('as another account.'), true);
});

test('waiting and a failed sign-in read as before', () => {
  eq(signInNote({ state: 'waiting' }, ''), 'Waiting for you to sign in…');
  eq(signInNote({ state: 'failed' }, ''), 'The sign-in ended without an account. Close this and try again.');
});

void run('signin');
