import { test, run, eq, ok, installFakeDom, FakeEl, asEl, byAttr } from './testkit';
import { SeatPanel, seatLabel, seatsHeading } from './seats';
import type { SeatStage } from './api';

installFakeDom();

const seat = (over: Partial<SeatStage> = {}): SeatStage => ({
  stage: 42, project: 'demo', effort: 3, task: 'T001', role: 'worker', backend: 'fb', api_type: 'freebuff_seat',
  model: 'freebuff', attach: 'tmux attach -t af-demo-3-T001-42', ...over,
});

test('a terminal seat shows its attach command', async () => {
  const host = new FakeEl('DIV');
  const p = new SeatPanel(asEl(host), { seats: async () => [seat()], answerSeat: async () => ({ stage: 42, answered: true }), cancelSeat: async () => ({ stage: 42, cancelled: true }) });
  await p.load();
  ok(!host.hasAttribute('hidden'), 'shown');
  ok(host.textContent.includes('tmux attach -t af-demo-3-T001-42'), host.textContent);
  ok(host.textContent.includes('One seat is working'), host.textContent);
});

test('a waiting seat shows what it waits on; the panel hides with no seats', async () => {
  const host = new FakeEl('DIV');
  const list = [seat({ waiting: { stage: 42, kind: 'seat_question', message: 'The seat asks: tabs or spaces?', since: '' } })];
  const p = new SeatPanel(asEl(host), { seats: async () => list, answerSeat: async () => ({ stage: 42, answered: true }), cancelSeat: async () => ({ stage: 42, cancelled: true }) });
  await p.load();
  ok(host.textContent.includes('tabs or spaces?'), host.textContent);
  list.length = 0;
  await p.load();
  ok(host.hasAttribute('hidden'), 'hidden');
});

test('the heading says a seat is waiting, not that it is working', () => {
  const asked = seat({ waiting: { stage: 42, kind: 'seat_question', message: 'The seat asks: tabs?', since: '' } });
  eq(seatsHeading([asked]), 'A seat is waiting for you:');
  eq(seatsHeading([asked, seat({ stage: 43 })]), 'A seat is waiting for you. One seat is working:');
  eq(seatsHeading([seat(), seat({ stage: 43 })]), '2 seats are working:');
});

test('a question is asked in plain words and answered with one press', async () => {
  const host = new FakeEl('DIV');
  const sent: string[] = [];
  const files = [{ path: 'static/style.css', reason: 'the swatches need a colour' }];
  const list = [seat({ waiting: { stage: 42, kind: 'seat_question', message: 'The seat asks: may I?', question: 'May I change the stylesheet?', files, since: '' } })];
  const p = new SeatPanel(asEl(host), { seats: async () => list, answerSeat: async (_stage, text) => { sent.push(text); return { stage: 42, answered: true }; }, cancelSeat: async () => ({ stage: 42, cancelled: true }) });
  await p.load();
  for (const want of ['T001 is stopped until you reply', 'May I change the stylesheet?', 'static/style.css', 'the swatches need a colour']) ok(host.textContent.includes(want), `${want} in ${host.textContent}`);
  const yes = byAttr(host, 'data-role', 'seat-yes')[0];
  ok(!yes.hasAttribute('hidden'), 'yes is offered');
  yes.click();
  byAttr(host, 'data-role', 'seat-no')[0].click();
  eq(sent[0], 'Yes, go ahead: you may change static/style.css. Keep it small, then finish the task.');
  ok(sent[1].startsWith('No.'), sent[1]);
});

test('the label names where the stage sits', () => {
  eq(seatLabel(seat()), 'demo, effort 3, T001 — worker on fb (stage 42)');
});

test('seat updates leave the live answer control attached and preserve its draft', async () => {
  const host = new FakeEl('DIV');
  const list = [seat()];
  const p = new SeatPanel(asEl(host), { seats: async () => list, answerSeat: async () => ({ stage: 42, answered: true }), cancelSeat: async () => ({ stage: 42, cancelled: true }) });
  await p.load();
  const input = byAttr(host, 'data-role', 'seat-answer')[0];
  input.value = 'continue with the current save';
  list.push(seat({stage: 43}));
  list[0] = seat({waiting: {stage: 42, kind: 'seat_question', message: 'Ready?', since: ''}});
  await p.load();
  ok(byAttr(host, 'data-role', 'seat-answer')[0] === input, 'typing stays attached');
  eq(input.value, 'continue with the current save');
  ok(host.textContent.includes('Ready?'), 'new status is shown');
});

void run('agentflow-seats');
