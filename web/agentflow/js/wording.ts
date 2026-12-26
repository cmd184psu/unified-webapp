// wording.ts — what a new wording takes out of a line and what it adds.

export type Fate = 'kept' | 'gone' | 'new';

/** Piece is a run of words of the same fate. */
export interface Piece {
  fate: Fate;
  text: string;
}

function wordsOf(text: string): string[] {
  return text.trim().split(/\s+/).filter(Boolean);
}

/** commonLengths[i][j] is how many words the texts have in common, in order, from word i of one and word j of the other. */
function commonLengths(before: string[], after: string[]): number[][] {
  const table: number[][] = [];
  for (let i = 0; i <= before.length; i++) table.push(new Array<number>(after.length + 1).fill(0));
  for (let i = before.length - 1; i >= 0; i--) {
    for (let j = after.length - 1; j >= 0; j--) {
      table[i][j] = before[i] === after[j] ? table[i + 1][j + 1] + 1 : Math.max(table[i + 1][j], table[i][j + 1]);
    }
  }
  return table;
}

function add(pieces: Piece[], fate: Fate, word: string): void {
  const last = pieces[pieces.length - 1];
  if (last?.fate === fate) last.text += ` ${word}`;
  else pieces.push({ fate, text: word });
}

/** compareWording gives the words of both texts in order, each one kept, gone or new. */
export function compareWording(old: string, text: string): Piece[] {
  const before = wordsOf(old);
  const after = wordsOf(text);
  const common = commonLengths(before, after);
  const pieces: Piece[] = [];
  let i = 0;
  let j = 0;
  while (i < before.length || j < after.length) {
    if (i < before.length && j < after.length && before[i] === after[j]) {
      add(pieces, 'kept', before[i]);
      i++;
      j++;
    } else if (i < before.length && (j === after.length || common[i + 1][j] >= common[i][j + 1])) {
      add(pieces, 'gone', before[i]);
      i++;
    } else {
      add(pieces, 'new', after[j]);
      j++;
    }
  }
  return pieces;
}

/** countWords counts the words of one fate. */
export function countWords(pieces: Piece[], fate: Fate): number {
  let n = 0;
  for (const piece of pieces) if (piece.fate === fate) n += wordsOf(piece.text).length;
  return n;
}
