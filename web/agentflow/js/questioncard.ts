// questioncard.ts — one question about the requirements, the list of all of them, and the document beside them.

import { h, type Child } from './dom.js';
import { marked, symbolButton } from './bits.js';
import { compareWording, countWords, type Fate, type Piece } from './wording.js';
import type { FrdDocument, Question, QuotedLine } from './workapi.js';

const KIND_WORD: Record<string, string> = { conflict: 'Two lines disagree', unclear: 'Not clear enough', missing: 'Something is missing' };

/** Where the owner's own words are typed, one field for each question. */
export function ownWordsKey(question: number): string {
  return `own-${question}`;
}

export function openQuestions(questions: Question[]): Question[] {
  return questions.filter(isOpen);
}

function isOpen(question: Question): boolean {
  return question.state === 'open';
}

/** settledCount counts the questions that need nothing more from the owner. */
export function settledCount(questions: Question[]): number {
  let n = 0;
  for (const question of questions) if (question.state === 'agreed' || question.state === 'left') n++;
  return n;
}

/** nextOpen is the open question after one, going round; 0 when none is open. */
export function nextOpen(questions: Question[], after: number): number {
  const at = questions.findIndex(hasId, after);
  for (let step = 1; step <= questions.length; step++) {
    const question = questions[(at + step) % questions.length];
    if (question.state === 'open') return question.id;
  }
  return 0;
}

function hasId(this: number, question: Question): boolean {
  return question.id === Number(this);
}

/** oldText is what a line said when the question was asked. */
function oldText(question: Question, requirement: string): string {
  for (const line of question.lines) if (line.requirement === requirement) return line.text;
  return '';
}

function quote(line: QuotedLine): HTMLElement {
  return h('blockquote', { class: 'quote' }, h('b', { text: `${line.requirement} ` }), ...marked(line.text));
}

/** changeText shows one line as it was and as it would be. When both share enough words, it is one text that marks the
 * words that go and the words that come, so that nobody agrees to lose something without seeing it. */
export function changeText(question: Question, change: QuotedLine): HTMLElement {
  const old = oldText(question, change.requirement);
  const name = h('b', { text: change.requirement });
  const pieces = compareWording(old, change.text);
  const gone = countWords(pieces, 'gone');
  const kept = countWords(pieces, 'kept');
  if (kept <= gone || kept <= countWords(pieces, 'new')) {
    return h('div', {}, name, old ? h('p', { class: 'text-old' }, ...marked(old)) : null,
      h('p', { class: 'text-new' }, ...marked(change.text || 'This line goes.')), lossNote(gone, kept));
  }
  return h('div', {}, name, h('p', { class: 'text-new' }, ...pieces.flatMap(pieceText)), lossNote(gone, kept));
}

const FATE_TAG: Record<Fate, string> = { kept: 'span', gone: 'del', new: 'ins' };

function pieceText(piece: Piece): Child[] {
  return [h(FATE_TAG[piece.fate], {}, ...marked(piece.text)), ' '];
}

/** lossNote warns when a large part of the old line would be gone. */
function lossNote(gone: number, kept: number): HTMLElement | null {
  if (gone < 5 || gone * 3 < gone + kept) return null;
  return h('p', { class: 'text-loss', text: `This takes out ${gone} of the ${gone + kept} words that stand there now.` });
}

export function questionCard(question: Question, questions: Question[], typed: string): HTMLElement {
  const number = questions.indexOf(question) + 1;
  const head = [
    h('div', { class: 'ui-tile-note', text: `Question ${number} of ${questions.length} · ${KIND_WORD[question.kind] ?? question.kind}` }),
    h('h2', { class: 'question-text' }, ...marked(question.problem)),
  ];
  const card = h('section', { class: 'ui-card', attrs: { 'data-question': question.id, 'data-state': question.state } }, ...head);
  card.append(...(question.state === 'open' ? openBody(question, questions, typed) : settledBody(question)));
  return card;
}

function openBody(question: Question, questions: Question[], typed: string): HTMLElement[] {
  const out = [...unchangedLines(question)];
  if (question.changes.length > 0) {
    out.push(h('p', { text: "I'd write it like this. Is that what you mean?" }));
    for (const change of question.changes) out.push(changeText(question, change));
  }
  const accept = question.changes.length > 0 ? symbolButton('approve', 'Yes, write it like that', 'accept', { word: 'Yes', primary: true }) : null;
  const later = openQuestions(questions).length > 1 ? symbolButton('next', 'Later', 'later') : null;
  out.push(h('div', { class: 'ui-modal-actions' }, later, symbolButton('cancel', 'Leave the lines as they are', 'keep', { word: 'Leave it as it is' }), accept));
  const own = h('textarea', { class: 'ui-modal-input', attrs: { 'data-keep': ownWordsKey(question.id), placeholder: 'Or say it your way', 'aria-label': 'Or say it your way' } }) as HTMLTextAreaElement;
  own.value = typed;
  out.push(own, h('div', { class: 'ui-modal-actions' }, symbolButton('send', 'Send', 'own-words', { primary: question.changes.length === 0 })));
  return out;
}

/** unchangedLines are the quoted lines that the proposal does not touch: the other half of a contradiction. */
function unchangedLines(question: Question): HTMLElement[] {
  const out: HTMLElement[] = [];
  for (const line of question.lines) {
    let touched = false;
    for (const change of question.changes) if (change.requirement === line.requirement) touched = true;
    if (!touched) out.push(quote(line));
  }
  return out;
}

function settledBody(question: Question): HTMLElement[] {
  if (question.state === 'rewording') return [h('p', { text: `Writing it the way you said: “${question.answer ?? ''}”` })];
  if (question.state === 'left') return [h('p', { text: 'You left these lines as they are.' }), ...question.lines.map(quote)];
  const out = [h('p', { text: 'Agreed. It now says:' })];
  for (const change of question.changes) out.push(changeText(question, change));
  return out;
}

const MARK: Record<Question['state'], string> = { open: '', rewording: '…', agreed: '✓', left: '✓' };

export function questionList(questions: Question[], current: number): HTMLElement {
  const list = h('div', { class: 'question-list' });
  let number = 0;
  for (const question of questions) {
    number++;
    const mark = MARK[question.state];
    list.appendChild(h('button', { class: 'ui-queue-row', attrs: { type: 'button', 'data-do': 'question', 'data-id': question.id, 'aria-current': question.id === current ? 'true' : undefined } },
      h('span', { class: mark === '✓' ? 'mark mark-ok' : 'mark', text: mark || String(number) }), h('span', { class: 'ui-queue-name' }, ...marked(question.problem))));
  }
  return list;
}

/** changedLines are the numbers of the lines that answers have changed. */
export function changedLines(questions: Question[]): Set<string> {
  const out = new Set<string>();
  for (const question of questions) {
    if (question.state !== 'agreed') continue;
    for (const change of question.changes) out.add(change.requirement);
  }
  return out;
}

/** documentPane shows the requirements with the lines in question marked. */
export function documentPane(frd: FrdDocument, questions: Question[], current: Question | undefined): HTMLElement {
  const changed = changedLines(questions);
  const cited = new Set<string>();
  for (const line of current?.lines ?? []) cited.add(line.requirement);
  const pane = h('section', { class: 'ui-card document-pane' });
  for (const group of frd.groups ?? []) {
    pane.appendChild(h('h4', { text: `${group.id}. ${group.title}` }));
    for (const line of frd.requirements ?? []) {
      if (line.group !== group.id) continue;
      const mark = cited.has(line.id) ? 'cited' : changed.has(line.id) ? 'changed' : '';
      pane.appendChild(h('p', { class: mark }, h('b', { text: `${line.id} ` }), ...marked(line.description)));
    }
  }
  return pane;
}

/** changesBody lists every line the answers have changed. */
export function changesBody(questions: Question[]): HTMLElement {
  const parts: Child[] = [];
  for (const question of questions) {
    if (question.state !== 'agreed') continue;
    for (const change of question.changes) parts.push(changeText(question, change));
  }
  return h('div', {}, ...(parts.length > 0 ? parts : [h('p', { text: 'Nothing has changed.' })]));
}
