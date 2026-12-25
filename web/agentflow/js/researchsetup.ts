// researchsetup.ts — what the research tasks of a project may use (N11): its tools, the folders they may read,
// and the folders that no task may read.

import type { ResearchSetup, ResearchTool } from './api.js';
import { h } from './dom.js';
import { FormErrors, RowsEditor, fieldRow, textInput, type RowCtl } from './forms.js';

/** ToolRow edits one tool. */
class ToolRow implements RowCtl<ResearchTool> {
  readonly el: HTMLElement;
  private readonly name: HTMLInputElement;
  private readonly use: HTMLInputElement;
  private readonly show: HTMLInputElement;

  constructor(tool: ResearchTool) {
    this.name = textInput('research_tool_name', tool.name, { placeholder: 'Name' });
    this.use = textInput('research_tool_use', tool.use, { placeholder: 'How a worker runs it' });
    this.show = textInput('research_tool_show', tool.show ?? '', { placeholder: 'How AgentFlow shows $ADDRESSES of $FILE' });
    this.el = h('div', { class: 'wizard-field' }, this.name, this.use, this.show);
  }

  read(): ResearchTool {
    return { name: this.name.value.trim(), use: this.use.value.trim(), show: this.show.value.trim() };
  }
}

/** PathRow edits one folder of a list. */
export class PathRow implements RowCtl<string> {
  readonly el: HTMLInputElement;

  constructor(field: string, path: string, example = '/full/path') {
    this.el = textInput(field, path, { placeholder: example });
  }

  read(): string {
    return this.el.value.trim();
  }
}

export class ResearchSetupEditor {
  private readonly tools: RowsEditor<ResearchTool>;
  private readonly folders: RowsEditor<string>;
  private readonly barred: RowsEditor<string>;

  constructor(setup: ResearchSetup | undefined, changed: () => void) {
    this.tools = new RowsEditor(toolRow, setup?.tools ?? [], noTool, 'Add tool', changed);
    this.folders = new RowsEditor(readRow, setup?.read ?? [], noPath, 'Add folder to read', changed);
    this.barred = new RowsEditor(barredRow, setup?.barred ?? [], noPath, 'Add barred folder', changed);
  }

  /** render draws the three lists; what the server refuses is shown beside the list it names. */
  render(errors: FormErrors): HTMLElement {
    return h('div', {},
      errors.add('research.tools', fieldRow('Research tools', this.tools.el,
        'Programs a research task may run, such as Ghidra. The last box is the command AgentFlow uses to look up a cited address itself; leave it empty when the tool has none')).el,
      errors.add('research.read', fieldRow('Folders to read', this.folders.el,
        'Folders outside the project that its tasks may read, never write. On Linux also the folder of a tool itself')).el,
      errors.add('research.barred', fieldRow('Barred folders', this.barred.el,
        'Folders that no task of this project may read')).el);
  }

  /** read is the setup without its empty rows. */
  read(): ResearchSetup {
    return { tools: this.tools.read().filter(isTool), read: this.folders.read().filter(Boolean), barred: this.barred.read().filter(Boolean) };
  }
}

function toolRow(tool: ResearchTool): ToolRow {
  return new ToolRow(tool);
}

function readRow(path: string): PathRow {
  return new PathRow('research_read', path);
}

function barredRow(path: string): PathRow {
  return new PathRow('research_barred', path);
}

function noTool(): ResearchTool {
  return { name: '', use: '', show: '' };
}

export function noPath(): string {
  return '';
}

function isTool(tool: ResearchTool): boolean {
  return Boolean(tool.name || tool.use || tool.show);
}
