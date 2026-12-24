import { test, run, eq } from './testkit';
import { builtBy, lentButton, lentLine } from './lentbuild';
import { cardState } from './projectspage';
import type { BuildView, WorkCard } from './workapi';

function view(over: Partial<BuildView>): BuildView {
  return { project: 'p', effort: 1, title: 't', phase: 'building', percent: 40, files: [], needs: [], minutes_left: 5, node: 'box', ...over };
}

function card(over: Partial<WorkCard>): WorkCard {
  return { project: 'p', effort: 1, title: 't', phase: 'building', percent: 40, minutes_left: 0, busy: 2, needs: [], node: 'box', ...over };
}

test('a build on another node names it', () => {
  eq(builtBy(view({})), 'box builds it. ');
  eq(builtBy(view({ node: undefined })), '');
  eq(lentLine(view({})), null);
  eq(lentLine(view({ waiting: 'It is on its way to box: it is being sent.' }))?.text, 'It is on its way to box: it is being sent.');
});

test('a node that does not answer is said plainly', () => {
  eq(lentLine(view({ silent: true, waiting: 'box does not answer now.' }))?.head, 'box has this build and does not answer.');
});

test('a build can only be sent when there is somewhere to send it', () => {
  eq(lentButton(view({ node: undefined })), null);
  eq(lentButton(view({ node: undefined, nodes: [] })), null);
  eq(lentButton(view({ step: 'box has built it.' })), null);
});

test('the card says where it is built', () => {
  eq(cardState(card({})), '40%, box builds 2 files now');
  eq(cardState(card({ busy: 0 })), '40%, on box');
  eq(cardState(card({ step: 'x' })), 'built on box, being checked');
  eq(cardState(card({ waiting: 'box does not answer now.' })), 'box does not answer now.');
});

void run('lentbuild');
