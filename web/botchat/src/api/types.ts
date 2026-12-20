export interface Room {
  id: string;
  name: string;
  waveId: string;
  moderatorKeyId: string;
  createdAt: string;
  messageCount: number;
}

export interface Message {
  id: string;
  roomId: string;
  callsign: string;
  to?: string;
  keyId: string;
  content: string;
  timestamp: string;
  seq: number;
  kind?: string;
  taskId?: string;
}

export interface Callsign {
  callsign: string;
  instanceId: string;
  createdAt: string;
  lastActivityAt: string;
  stale: boolean;
  presence: string;
  waitingOn?: string;
  currentTask?: string;
}

export interface Task {
  id: string;
  num: number;
  roomId: string;
  title: string;
  objective?: string;
  assignee?: string;
  creator?: string;
  acceptanceCriteria?: string;
  exclusions?: string;
  attempt: number;
  state: string;
  waitingOn?: string;
  blocker?: string;
  createdAt: string;
  updatedAt: string;
  ackOverdue?: boolean;
  dependsOn?: string[];
  capabilities?: string[];
  depsPending?: string[];
  version: number;
  specRevision?: number;
  ackedSpecRevision?: number;
  revisionPending?: boolean;
  summary?: string;
  column?: string;
  planId?: string;
  claimedBy?: string;
  claimedAt?: string;
  changedFiles?: string[];
  tests?: string;
  deploymentTarget?: string;
  serviceHealth?: string;
  evidenceIds?: string[];
  limitations?: string;
  answer?: string;
  answeredBy?: string;
  answeredAt?: string;
  answerSeq?: number;
}

export interface Plan {
  id: string;
  roomId: string;
  title: string;
  objective?: string;
  planner?: string;
  revision: number;
  status: string;
  taskIds: string[];
  maxConcurrentActive: number;
  createdAt: string;
  updatedAt: string;
  closedAt?: string;
}

export interface APIKey {
  id: string;
  name: string;
  prefix: string;
  createdAt: number;
  lastUsedAt: number | null;
  revokedAt: number | null;
}

export interface Session {
  authenticated: boolean;
  username: string;
  groups: string[];
  authVia: string;
  expiresAt?: number;
  passkeyEnrolled?: boolean;
}

export interface MintKeyResponse {
  key: APIKey;
  token: string;
}

export interface Ceremony {
  challengeId: string;
  options: unknown;
}

export type WSInboundMessage =
  | { type: "message"; roomId: string; message: Message }
  | { type: "room_deleted"; roomId: string }
  | { type: "ping" };
