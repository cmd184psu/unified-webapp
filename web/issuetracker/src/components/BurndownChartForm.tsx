import { useEffect, useState } from "react";
import type {
  BurnDownChart,
  Epic,
  Story,
  Tag,
  Team,
} from "../types";

const BURNDOWN_CHART_FORM_LINE_KEYS = [
  "open",
  "urgentRaw",
  "urgentReal",
  "highRaw",
  "highReal",
  "bugs",
  "mustFix",
  "gateActive",
  "gateParked",
  "gateSplit",
  "ideal",
];

interface ChurnRow {
  tagId: string;
  nature: string;
}

interface FormState {
  name: string;
  teamId: string;
  includeTagIds: string[];
  includeMode: string;
  excludeTagIds: string[];
  storyId: string | null;
  epicId: string | null;
  seedDate: string;
  startDate: string;
  dueDate: string;
  parkTagIds: string[];
  gateTagId: string;
  gateSplitTagId: string;
  gateHoldTagId: string;
  churn: ChurnRow[];
  lines: string[];
}

function burndownChartFormState(
  chart: BurnDownChart | undefined,
  teams: Team[]
): FormState {
  if (!chart) {
    return {
      name: "",
      teamId: teams[0]?.id ?? "",
      includeTagIds: [],
      includeMode: "all",
      excludeTagIds: [],
      storyId: null,
      epicId: null,
      seedDate: "",
      startDate: "",
      dueDate: "",
      parkTagIds: [],
      gateTagId: "",
      gateSplitTagId: "",
      gateHoldTagId: "",
      churn: [],
      lines: [],
    };
  }
  return {
    name: chart.name,
    teamId: chart.teamId,
    includeTagIds: [...chart.includeTagIds],
    includeMode: chart.includeMode || "all",
    excludeTagIds: [...chart.excludeTagIds],
    storyId: chart.storyId,
    epicId: chart.epicId,
    seedDate: chart.seedDate,
    startDate: chart.startDate,
    dueDate: chart.dueDate,
    parkTagIds: [...chart.parkTagIds],
    gateTagId: chart.gateTagId,
    gateSplitTagId: chart.gateSplitTagId,
    gateHoldTagId: chart.gateHoldTagId,
    churn: chart.churn.map((row) => ({ tagId: row.tagId, nature: row.nature })),
    lines: [...chart.lines],
  };
}

function burndownChartFormToggle(ids: string[], id: string): string[] {
  return ids.includes(id) ? ids.filter((item) => item !== id) : [...ids, id];
}

/** burndownChartFormMissingTags lists saved tag ids that no tag matches, in first-seen order. */
function burndownChartFormMissingTags(
  state: FormState,
  tags: Tag[]
): string[] {
  const known = new Set(tags.map((tag) => tag.id));
  const missing: string[] = [];
  const consider = (id: string) => {
    if (id && !known.has(id) && !missing.includes(id)) missing.push(id);
  };
  state.includeTagIds.forEach(consider);
  state.excludeTagIds.forEach(consider);
  state.parkTagIds.forEach(consider);
  consider(state.gateTagId);
  consider(state.gateSplitTagId);
  consider(state.gateHoldTagId);
  state.churn.forEach((row) => consider(row.tagId));
  return missing;
}

/** burndownChartFormDropTag removes a deleted tag id from every tag field. */
function burndownChartFormDropTag(state: FormState, id: string): FormState {
  return {
    ...state,
    includeTagIds: state.includeTagIds.filter((item) => item !== id),
    excludeTagIds: state.excludeTagIds.filter((item) => item !== id),
    parkTagIds: state.parkTagIds.filter((item) => item !== id),
    gateTagId: state.gateTagId === id ? "" : state.gateTagId,
    gateSplitTagId: state.gateSplitTagId === id ? "" : state.gateSplitTagId,
    gateHoldTagId: state.gateHoldTagId === id ? "" : state.gateHoldTagId,
    churn: state.churn.filter((row) => row.tagId !== id),
  };
}

export function BurndownChartForm({
  chart,
  teams,
  tags,
  stories,
  epics,
  onSave,
  onCancel,
  error,
}: {
  chart?: BurnDownChart;
  teams: Team[];
  tags: Tag[];
  stories: Story[];
  epics: Epic[];
  onSave(body: Partial<BurnDownChart>): void;
  onCancel(): void;
  error?: string;
}) {
  const [state, setState] = useState<FormState>(() =>
    burndownChartFormState(chart, teams)
  );

  // Load the saved definition once per edited chart; never reset on a failed save.
  useEffect(() => {
    setState(burndownChartFormState(chart, teams));
  }, [chart?.id]);

  const projectStories = stories.filter((story) => story.teamId === state.teamId);
  const projectEpics = epics.filter((epic) => epic.teamId === state.teamId);
  const missingTags = burndownChartFormMissingTags(state, tags);
  const missingStory =
    state.storyId !== null &&
    !stories.some((story) => story.id === state.storyId)
      ? state.storyId
      : null;
  const missingEpic =
    state.epicId !== null && !epics.some((epic) => epic.id === state.epicId)
      ? state.epicId
      : null;

  const changeProject = (teamId: string) => {
    setState((cur: FormState) => ({
      ...cur,
      teamId,
      storyId:
        cur.storyId !== null &&
        stories.some(
          (story) => story.id === cur.storyId && story.teamId === teamId
        )
          ? cur.storyId
          : null,
      epicId:
        cur.epicId !== null &&
        epics.some((epic) => epic.id === cur.epicId && epic.teamId === teamId)
          ? cur.epicId
          : null,
    }));
  };

  const changeStory = (storyId: string) => {
    setState((cur: FormState) => ({
      ...cur,
      storyId: storyId === "" ? null : storyId,
      epicId: storyId === "" ? cur.epicId : null,
    }));
  };

  const changeEpic = (epicId: string) => {
    setState((cur: FormState) => ({
      ...cur,
      epicId: epicId === "" ? null : epicId,
      storyId: epicId === "" ? cur.storyId : null,
    }));
  };

  const addChurnRow = () => {
    setState((cur: FormState) => ({
      ...cur,
      churn: [...cur.churn, { tagId: tags[0]?.id ?? "", nature: "" }],
    }));
  };

  const changeChurnRow = (index: number, patch: Partial<ChurnRow>) => {
    setState((cur: FormState) => ({
      ...cur,
      churn: cur.churn.map((row, i) =>
        i === index ? { ...row, ...patch } : row
      ),
    }));
  };

  const removeChurnRow = (index: number) => {
    setState((cur: FormState) => ({
      ...cur,
      churn: cur.churn.filter((_, i) => i !== index),
    }));
  };

  const save = () => {
    const lines = BURNDOWN_CHART_FORM_LINE_KEYS.filter((key) =>
      state.lines.includes(key)
    );
    const body: Partial<BurnDownChart> = {
      name: state.name,
      teamId: state.teamId,
      includeTagIds: state.includeTagIds,
      includeMode: state.includeMode,
      excludeTagIds: state.excludeTagIds,
      storyId: state.storyId,
      epicId: state.epicId,
      seedDate: state.seedDate,
      startDate: state.startDate,
      dueDate: state.dueDate,
      parkTagIds: state.parkTagIds,
      gateTagId: state.gateTagId,
      gateSplitTagId: state.gateSplitTagId,
      gateHoldTagId: state.gateHoldTagId,
      churn: state.churn.map((row) => ({
        tagId: row.tagId,
        nature: row.nature,
      })),
      lines,
    };
    onSave(body);
  };

  return (
    <form
      className="burndown-chart-form"
      onSubmit={(e) => {
        e.preventDefault();
        save();
      }}
    >
      {error && (
        <div role="alert" aria-label="Form error" className="login-error">
          {error}
        </div>
      )}

      <div className="field">
        <label htmlFor="bd-name">Name</label>
        <input
          id="bd-name"
          value={state.name}
          onInput={(e) =>
            setState((cur: FormState) => ({
              ...cur,
              name: (e.target as HTMLInputElement).value,
            }))
          }
        />
      </div>

      <div className="field">
        <label htmlFor="bd-project">Project</label>
        <select
          id="bd-project"
          value={state.teamId}
          onChange={(e) => changeProject(e.target.value)}
        >
          {teams.map((team) => (
            <option key={team.id} value={team.id}>
              {team.name}
            </option>
          ))}
        </select>
      </div>

      <div className="field">
        <label htmlFor="bd-include-mode">Include mode</label>
        <select
          id="bd-include-mode"
          value={state.includeMode}
          onChange={(e) =>
            setState((cur: FormState) => ({ ...cur, includeMode: e.target.value }))
          }
        >
          <option value="all">All</option>
          <option value="any">Any</option>
        </select>
      </div>

      <div className="field" role="group" aria-label="Include tags">
        <span>Include tags</span>
        <div className="row-wrap">
          {tags.map((tag) => (
            <label key={tag.id}>
              <input
                type="checkbox"
                aria-label={tag.name}
                checked={state.includeTagIds.includes(tag.id)}
                onChange={() =>
                  setState((cur: FormState) => ({
                    ...cur,
                    includeTagIds: burndownChartFormToggle(cur.includeTagIds, tag.id),
                  }))
                }
              />
              {tag.name}
            </label>
          ))}
        </div>
      </div>

      <div className="field" role="group" aria-label="Exclude tags">
        <span>Exclude tags</span>
        <div className="row-wrap">
          {tags.map((tag) => (
            <label key={tag.id}>
              <input
                type="checkbox"
                aria-label={tag.name}
                checked={state.excludeTagIds.includes(tag.id)}
                onChange={() =>
                  setState((cur: FormState) => ({
                    ...cur,
                    excludeTagIds: burndownChartFormToggle(cur.excludeTagIds, tag.id),
                  }))
                }
              />
              {tag.name}
            </label>
          ))}
        </div>
      </div>

      <div className="field">
        <label htmlFor="bd-story">Story</label>
        <select
          id="bd-story"
          value={state.storyId ?? ""}
          onChange={(e) => changeStory(e.target.value)}
        >
          <option value="">None</option>
          {projectStories.map((story) => (
            <option key={story.id} value={story.id}>
              {story.title}
            </option>
          ))}
        </select>
      </div>

      <div className="field">
        <label htmlFor="bd-epic">Epic</label>
        <select
          id="bd-epic"
          value={state.epicId ?? ""}
          onChange={(e) => changeEpic(e.target.value)}
        >
          <option value="">None</option>
          {projectEpics.map((epic) => (
            <option key={epic.id} value={epic.id}>
              {epic.title}
            </option>
          ))}
        </select>
      </div>

      <div className="field">
        <label htmlFor="bd-seed-date">Seed date</label>
        <input
          id="bd-seed-date"
          type="date"
          value={state.seedDate}
          onInput={(e) =>
            setState((cur: FormState) => ({
              ...cur,
              seedDate: (e.target as HTMLInputElement).value,
            }))
          }
        />
      </div>

      <div className="field">
        <label htmlFor="bd-start-date">Start date</label>
        <input
          id="bd-start-date"
          type="date"
          value={state.startDate}
          onInput={(e) =>
            setState((cur: FormState) => ({
              ...cur,
              startDate: (e.target as HTMLInputElement).value,
            }))
          }
        />
      </div>

      <div className="field">
        <label htmlFor="bd-due-date">Due date</label>
        <input
          id="bd-due-date"
          type="date"
          value={state.dueDate}
          onInput={(e) =>
            setState((cur: FormState) => ({
              ...cur,
              dueDate: (e.target as HTMLInputElement).value,
            }))
          }
        />
      </div>

      <div className="field" role="group" aria-label="Park tags">
        <span>Park tags</span>
        <div className="row-wrap">
          {tags.map((tag) => (
            <label key={tag.id}>
              <input
                type="checkbox"
                aria-label={tag.name}
                checked={state.parkTagIds.includes(tag.id)}
                onChange={() =>
                  setState((cur: FormState) => ({
                    ...cur,
                    parkTagIds: burndownChartFormToggle(cur.parkTagIds, tag.id),
                  }))
                }
              />
              {tag.name}
            </label>
          ))}
        </div>
      </div>

      <div className="field">
        <label htmlFor="bd-gate-tag">Gate tag</label>
        <select
          id="bd-gate-tag"
          value={state.gateTagId}
          onChange={(e) =>
            setState((cur: FormState) => ({ ...cur, gateTagId: e.target.value }))
          }
        >
          <option value="">None</option>
          {tags.map((tag) => (
            <option key={tag.id} value={tag.id}>
              {tag.name}
            </option>
          ))}
        </select>
      </div>

      <div className="field">
        <label htmlFor="bd-gate-split-tag">Gate split tag</label>
        <select
          id="bd-gate-split-tag"
          value={state.gateSplitTagId}
          onChange={(e) =>
            setState((cur: FormState) => ({ ...cur, gateSplitTagId: e.target.value }))
          }
        >
          <option value="">None</option>
          {tags.map((tag) => (
            <option key={tag.id} value={tag.id}>
              {tag.name}
            </option>
          ))}
        </select>
      </div>

      <div className="field">
        <label htmlFor="bd-gate-hold-tag">Gate hold tag</label>
        <select
          id="bd-gate-hold-tag"
          value={state.gateHoldTagId}
          onChange={(e) =>
            setState((cur: FormState) => ({ ...cur, gateHoldTagId: e.target.value }))
          }
        >
          <option value="">None</option>
          {tags.map((tag) => (
            <option key={tag.id} value={tag.id}>
              {tag.name}
            </option>
          ))}
        </select>
      </div>

      {missingTags.map((id) => (
        <div key={id} role="group" aria-label={`Deleted tag ${id}`}>
          <span>Tag {id} is deleted.</span>
          <button
            type="button"
            className="btn ghost"
            aria-label={`Remove deleted tag ${id}`}
            onClick={() => setState((cur: FormState) => burndownChartFormDropTag(cur, id))}
          >
            Remove
          </button>
        </div>
      ))}

      {missingStory && (
        <div role="group" aria-label={`Deleted story ${missingStory}`}>
          <span>Story {missingStory} is deleted.</span>
          <button
            type="button"
            className="btn ghost"
            aria-label={`Remove deleted story ${missingStory}`}
            onClick={() => setState((cur: FormState) => ({ ...cur, storyId: null }))}
          >
            Remove
          </button>
        </div>
      )}

      {missingEpic && (
        <div role="group" aria-label={`Deleted epic ${missingEpic}`}>
          <span>Epic {missingEpic} is deleted.</span>
          <button
            type="button"
            className="btn ghost"
            aria-label={`Remove deleted epic ${missingEpic}`}
            onClick={() => setState((cur: FormState) => ({ ...cur, epicId: null }))}
          >
            Remove
          </button>
        </div>
      )}

      <div className="field">
        <span>Churn</span>
        {state.churn.map((row, index) => (
          <div key={index} className="row-wrap">
            <label htmlFor={`bd-churn-tag-${index}`}>Churn tag</label>
            <select
              id={`bd-churn-tag-${index}`}
              value={row.tagId}
              onChange={(e) => changeChurnRow(index, { tagId: e.target.value })}
            >
              {tags.map((tag) => (
                <option key={tag.id} value={tag.id}>
                  {tag.name}
                </option>
              ))}
            </select>
            <label htmlFor={`bd-churn-label-${index}`}>Churn label</label>
            <input
              id={`bd-churn-label-${index}`}
              value={row.nature}
              onInput={(e) =>
                changeChurnRow(index, {
                  nature: (e.target as HTMLInputElement).value,
                })
              }
            />
            <button
              type="button"
              className="btn ghost"
              aria-label="Remove churn row"
              onClick={() => removeChurnRow(index)}
            >
              ×
            </button>
          </div>
        ))}
        <button type="button" className="btn ghost" onClick={addChurnRow}>
          Add churn row
        </button>
      </div>

      <div className="field" role="group" aria-label="Lines to draw">
        <span>Lines to draw</span>
        <div className="row-wrap">
          {BURNDOWN_CHART_FORM_LINE_KEYS.map((key) => (
            <label key={key}>
              <input
                type="checkbox"
                aria-label={key}
                checked={state.lines.includes(key)}
                onChange={() =>
                  setState((cur: FormState) => ({
                    ...cur,
                    lines: burndownChartFormToggle(cur.lines, key),
                  }))
                }
              />
              {key}
            </label>
          ))}
        </div>
      </div>

      <div className="actions">
        <button type="button" className="btn ghost" onClick={onCancel}>
          Cancel
        </button>
        <button type="button" className="btn primary" onClick={save}>
          Save chart
        </button>
      </div>
    </form>
  );
}
