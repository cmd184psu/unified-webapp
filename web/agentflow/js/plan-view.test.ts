// The Plan part of "Tasks and history": the plan, its reviews and earlier plans, drawn from made-up answers.
import { test, run, eq, ok, installFakeDom, FakeEl, asEl, byAttr, button, flush } from './testkit';
import { PlanTab, planBody, planHeadline } from './plan-view';
import { elapsedText } from './bits';
import { forgetEfforts } from './current';
import type { EffortView } from './api';
import type { PlanView } from './workapi';

installFakeDom();
(FakeEl.prototype as unknown as { querySelector: () => null }).querySelector = () => null;

const asked: string[] = [];
let answers: Record<string, unknown> = {};

function fakeFetch(path: string): Promise<unknown> {
  asked.push(path);
  const found = path in answers;
  return Promise.resolve({ ok: found, status: found ? 200 : 404, statusText: 'not in the test', json: givesAnswer.bind(null, answers[path] ?? {}) });
}

function givesAnswer(answer: unknown): Promise<unknown> {
  return Promise.resolve(answer);
}
(globalThis as unknown as { fetch: unknown }).fetch = fakeFetch;

async function settle(): Promise<void> {
  for (let n = 0; n < 8; n++) await flush();
}

function effort(over: Partial<EffortView>): EffortView {
  return {
    id: 7, project: 'shelf', title: 'Alpha', status: 'running', run_state: 'running', integration_branch: '', base_commit: '', yolo: false,
    deliberate: false, created: 0, updated: 0, frd: { latest: 1, approved: 1 }, plan: { latest: 2, approved: 2 }, queue: null, ...over,
  };
}

function view(over: Partial<PlanView>): PlanView {
  return {
    status: 'running', revision: 2,
    plan: {
      approach: 'Two files.',
      tasks: [{ id: 'T1', title: 'Loans', prompt: 'Write `loans.go`.', files_touched: ['loans.go', 'loans_test.go'], depends_on: ['T0'], acceptance: ['go vet passes'] }],
      tests: [{ requirement: '3.1', task: 'T1', file: 'loans_test.go', name: 'TestLoanLength', shows: 'it is due after 7 days' },
        { requirement: '9.9', task: 'T1', cannot_test: 'it is about how the page looks' }],
    },
    reviews: [
      { plan_revision: 1, verdict: 'revise', summary: 'One fault.', issues: [{ requirement: '3.1', quote: '7 days', problem: '<script>alert(1)</script>', fix: 'Say 7 days.' }] },
      { plan_revision: 2, verdict: 'approve', summary: 'Good.', issues: [] },
    ],
    warnings: [], ...over,
  };
}

const plans = '/api/projects/shelf/efforts/7/plan';

async function shown(over: Partial<PlanView> = {}): Promise<{ tab: PlanTab; host: FakeEl }> {
  forgetEfforts();
  asked.length = 0;
  answers = {
    '/api/projects/shelf/efforts': [effort({})],
    [plans]: view(over),
    [`${plans}/revisions`]: [{ revision: 1, created_by: 'stage 4', created: 0, approved: false }, { revision: 2, created_by: 'stage 6', created: 0, approved: true }],
    [`${plans}/revisions/1`]: { revision: 1, created_by: 'stage 4', created: 0, approved: false, json: { principles: ['Keep it small'], phases: [{ id: 'PH1', name: 'Build', tasks_description: 'do it' }] } },
  };
  const host = new FakeEl('DIV');
  const tab = new PlanTab('shelf');
  tab.mount(asEl(host));
  await settle();
  return { tab, host };
}

test('the plan shows its tasks with the tests that prove them, and asks for nothing the server no longer has', async () => {
  const { tab, host } = await shown();
  const text = host.textContent;
  ok(text.includes('Plan 2 passed its review.'), text);
  ok(text.includes('Two files.') && text.includes('T1 Loans') && text.includes('loans.go, loans_test.go') && text.includes('after T0'), text);
  ok(text.includes('3.1: TestLoanLength shows it is due after 7 days') && text.includes('9.9: no test, it is about how the page looks'), text);
  ok(!asked.some(isRemoved), asked.join(' '));
  tab.dispose();
});

function isRemoved(path: string): boolean {
  return /plan\/(rounds|approve|reopen)/.test(path);
}

test('what a review said is shown as text, with the line it is about', async () => {
  const { tab, host } = await shown();
  ok(host.textContent.includes('Review of plan 1: 1 fault') && host.textContent.includes('<script>alert(1)</script>') && host.textContent.includes('Say 7 days.'), host.textContent);
  eq(byAttr(host, 'src', 'x').length, 0);
  tab.dispose();
});

test('an earlier plan in the old form can still be read', async () => {
  const { tab, host } = await shown();
  tab.handleEvent({ type: 'click', target: asEl(byAttr(host, 'data-revision', '1')[0]) } as unknown as Event);
  await settle();
  ok(host.textContent.includes('Keep it small') && host.textContent.includes('PH1 Build'), host.textContent);
  tab.handleEvent({ type: 'click', target: asEl(button(host, 'Close')) } as unknown as Event);
  await settle();
  ok(!host.textContent.includes('Keep it small'), 'the earlier plan is closed again');
  tab.dispose();
});

test('a page that was left while it loaded draws nothing', async () => {
  const host = new FakeEl('DIV');
  const tab = new PlanTab('shelf');
  tab.mount(asEl(host));
  tab.dispose();
  await settle();
  ok(!host.textContent.includes('T1 Loans'), host.textContent);
});

test('the headline says how the plan stands', () => {
  eq(planHeadline(view({ plan: undefined, revision: 0 })), 'There is no plan yet.');
  eq(planHeadline(view({ reviews: [] })), 'Plan 2 has not been reviewed.');
  eq(planHeadline(view({ status: 'planning', reviews: [{ plan_revision: 2, verdict: 'revise', issues: [{ problem: 'a' }, { problem: 'b' }] }] })), 'Plan 2 went back with 2 faults.');
  eq(planHeadline(view({ reviews: [{ plan_revision: 2, verdict: 'revise', issues: [{ problem: 'a' }] }] })), 'Plan 2 is built, although its last review found 1 fault.');
  ok(planBody({ approach: '', tasks: [] }).textContent !== null, 'an empty plan is drawn');
});

test('elapsed time in words', () => {
  eq(elapsedText(42_000), '42s');
  eq(elapsedText(185_000), '3m 05s');
});

void run('agentflow-plan');
