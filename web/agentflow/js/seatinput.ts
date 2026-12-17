// seatinput.ts: how a line typed in the send bar reaches the seat's program.
//
// A full-screen program (Freebuff) reads a burst of bytes as one pasted chunk, and then the
// Enter at the end of it is text, not a keypress: the line sits in the input box, never sent.
// So the line is typed first and Enter follows as its own write, a moment later.

/** The pause between the typed line and its Enter, in milliseconds. */
export const ENTER_GAP_MS = 250;

/**
 * sendLinePaced types text with send, then presses Enter with a second send gapMs later.
 * `later` schedules the Enter; the default is setTimeout, and a test passes its own.
 */
export function sendLinePaced(
  send: (data: string) => void,
  text: string,
  gapMs: number = ENTER_GAP_MS,
  later: (fn: () => void, ms: number) => void = (fn, ms) => void setTimeout(fn, ms),
): void {
  if (text !== "") send(text);
  later(() => send("\r"), gapMs);
}
