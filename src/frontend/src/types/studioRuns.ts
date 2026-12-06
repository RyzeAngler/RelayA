export interface MentionToken {
  agent_id: string;
  display_name: string;
  start: number;
  end: number;
  in_leading_prefix: boolean;
}

export type DeliveryMode = "auto" | "chat" | "files";
export interface DeliverySpec {
  path: string;
  format: "stage-markdown" | "raw" | "json";
}
export interface DeliveryRef {
  path: string;
  sha256: string;
  bytes: number;
}
export interface RunInput {
  delivery_mode?: DeliveryMode;
  outputs?: DeliverySpec[];
  room_id: string;
  session_id: string;
  content_markdown: string;
  temporary_host_agent_id?: string;
  mentions: MentionToken[];
  client_submission_id: string;
}

export type TurnStatus =
  | "pending"
  | "queued"
  | "running"
  | "completed"
  | "failed"
  | "cancelled"
  | "skipped";
export interface Turn {
  id: string;
  run_id: string;
  agent_id: string;
  message_id: string;
  title: string;
  task: string;
  status: TurnStatus;
  blocked_by?: string;
  error_text?: string;
  started_at?: string;
  finished_at?: string;
  outputs?: DeliverySpec[];
  deliveries?: DeliveryRef[];
  reported_files?: { path: string; error?: string }[];
}
export interface TurnEdge {
  from_turn_id: string;
  to_turn_id: string;
}
export interface Run {
  id: string;
  room_id: string;
  session_id: string;
  trigger_msg_id: string;
  created_at: string;
  turns: Turn[];
  edges: TurnEdge[];
}
