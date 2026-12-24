// limitfields.ts — the settings a project may have its own value for (CF2).

export interface LimitField {
  key: string;
  label: string;
  hint: string;
}

/** LIMIT_FIELDS are the settings a project may override, in display order. */
export const LIMIT_FIELDS: LimitField[] = [
  { key: 'max_attempts', label: 'Max attempts', hint: 'Whole number, 2 to 50' },
  { key: 'stuck_threshold', label: 'Stuck threshold', hint: 'Identical failures before a task is stuck; at most max attempts' },
  { key: 'max_infra_retries', label: 'Max infra retries', hint: 'Whole number, 0 to 50' },
  { key: 'plan_max_rounds', label: 'Plan max rounds', hint: 'How often a plan may go back to the planner, 1 to 50' },
  { key: 'acceptance_rounds', label: 'Acceptance rounds', hint: 'How many times a finished effort is checked against its FRD, with gaps turned into follow-up tasks; 0 turns the check off, 2 by default' },
  { key: 'review_panel', label: 'Review panel', hint: 'How many different reviewer models must each pass a task before it merges; 1 to 3, 1 by default' },
  { key: 'stall_minutes', label: 'Stall minutes', hint: 'Minutes a stage may say nothing, or a running effort sit idle, before it counts as stalled; 0 to 100, 0 disables, 10 by default' },
  { key: 'worker_timeout', label: 'Worker timeout', hint: 'A duration such as 30m or 1h' },
  { key: 'review_timeout', label: 'Review timeout', hint: 'A duration such as 15m' },
  { key: 'plan_timeout', label: 'Plan timeout', hint: 'A duration such as 20m' },
  { key: 'verify_timeout', label: 'Verify timeout', hint: 'A duration such as 20m' },
  { key: 'merger_timeout', label: 'Merger timeout', hint: 'A duration such as 30m, for one merge-conflict resolution' },
  { key: 'rulings_file', label: 'Rulings file', hint: 'Project-relative path to RULINGS.md; blank inherits the global value, "off" disables' },
  { key: 'rulings_file_area_map', label: 'Rulings file area map', hint: 'JSON object mapping path prefixes to area tags; blank inherits, "off" disables' },
];
