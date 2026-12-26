import type {
  BurnDownChart,
  Epic,
  Story,
  Tag,
  Team,
} from "../types";

export function BurndownChartForm(_props: {
  chart?: BurnDownChart;
  teams: Team[];
  tags: Tag[];
  stories: Story[];
  epics: Epic[];
  onSave(body: Partial<BurnDownChart>): void;
  onCancel(): void;
  error?: string;
}) {
  return null;
}
