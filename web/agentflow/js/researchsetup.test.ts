import { test, run, eq, ok, installFakeDom, FakeEl, asEl, byField, allByField, button, findAll } from './testkit';
import { ApiError } from './api';
import { FormErrors } from './forms';
import { ResearchSetupEditor } from './researchsetup';

installFakeDom();

let changes = 0;
function counted(): void {
  changes++;
}

function mounted(editor: ResearchSetupEditor, errors = new FormErrors()): FakeEl {
  const host = new FakeEl('DIV');
  host.appendChild(editor.render(errors) as unknown as FakeEl);
  return host;
}

const ghidra = { name: 'Ghidra', use: 'ask.sh FILE functions', show: 'ask.sh "$FILE" show $ADDRESSES' };

test('N11: a project shows its tools and folders, and gives them back unchanged', () => {
  const setup = { tools: [ghidra], read: ['/srv/original'], barred: ['/srv/private'] };
  const editor = new ResearchSetupEditor(setup, counted);
  const host = mounted(editor);
  eq(byField(host, 'research_tool_name').value, 'Ghidra');
  eq(byField(host, 'research_read').value, '/srv/original');
  eq(editor.read(), setup);
});

test('N11: a tool is added row by row, and empty rows are left out', () => {
  changes = 0;
  const editor = new ResearchSetupEditor(undefined, counted);
  const host = mounted(editor);
  button(host, 'Add tool').click();
  button(host, 'Add tool').click();
  allByField(host, 'research_tool_name')[0].value = ' strings ';
  allByField(host, 'research_tool_use')[0].value = 'strings FILE';
  button(host, 'Add folder to read').click();
  allByField(host, 'research_read')[0].value = ' /srv/original ';
  button(host, 'Add barred folder').click();
  eq(editor.read(), { tools: [{ name: 'strings', use: 'strings FILE', show: '' }], read: ['/srv/original'], barred: [] });
  eq(changes, 4);
});

test('N11: a refused folder is named beside the list it stands in', () => {
  const errors = new FormErrors();
  const host = mounted(new ResearchSetupEditor(undefined, counted), errors);
  errors.show(new ApiError(400, '/srv/gone does not exist', 'research.read[0]'));
  const shown = findAll(host, isShownError);
  eq(shown.length, 1);
  ok(shown[0].textContent.includes('/srv/gone'), shown[0].textContent);
});

function isShownError(el: FakeEl): boolean {
  return el.className === 'field-error' && el.textContent !== '';
}

void run('agentflow-researchsetup');
