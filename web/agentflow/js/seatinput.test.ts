import { test, run, eq, ok } from "./testkit";
import { sendLinePaced } from "./seatinput";

// A full-screen program reads a burst of bytes as one pasted chunk, and then the Enter at the
// end of it is text, not a keypress: the line sits in the input box unsent. The send bar types
// the text, and presses Enter as a separate write a moment later.
test("the line is typed first and Enter follows as its own, later write", () => {
  const sent: string[] = [];
  const queued: { fn: () => void; ms: number }[] = [];
  sendLinePaced((d) => sent.push(d), "status please", 250, (fn, ms) => { queued.push({ fn, ms }); });
  eq(sent, ["status please"], "only the text goes out at first, with no Enter in it");
  eq(queued.length, 1, "Enter is scheduled, not sent");
  eq(queued[0].ms, 250, "Enter waits the gap");
  queued[0].fn();
  eq(sent, ["status please", "\r"], "Enter is its own write");
});

test("an empty line still presses Enter, as a bare Enter does", () => {
  const sent: string[] = [];
  const queued: (() => void)[] = [];
  sendLinePaced((d) => sent.push(d), "", 250, (fn) => { queued.push(fn); });
  ok(sent.every((s) => s === ""), "no text is sent for an empty line");
  queued[0]();
  ok(sent.includes("\r"), "Enter goes out");
});

run("seatinput");
