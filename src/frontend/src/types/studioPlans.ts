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
export interface PlanDraftInput {
  delivery_mode?: DeliveryMode;
  outputs?: DeliverySpec[];
  room_id: string;
  session_id: string;
  always_use_host: boolean;
  encoded_text: string;
  temporary_host_agent_id?: string;
  mentions: MentionToken[];
  client_submission_id: string;
}

export interface PlanNode {
  native_completed?: boolean;
  candidates?: string[];
  delivery_mode?: DeliveryMode;
  outputs?: DeliverySpec[];
  deliveries?: DeliveryRef[];
  id: string;
  title: string;
  agent_id: string;
  role: string;
  task: string;
  depends_on: string[] | null;
  input_files: string[] | null;
  output_file: string;
  on_needs_fix?: { return_to_node_id: string; max_rounds: number };
  status:
    | "pending"
    | "ready"
    | "running"
    | "completed"
    | "failed"
    | "blocked"
    | "skipped";
  round: number;
  verdict?: string;
  error_text?: string;
  message_id?: string;
}

export interface ExecutionPlan {
  id: string;
  revision: number;
  room_id: string;
  session_id: string;
  plan_seq: number;
  source_msg_id: string;
  created_by_host: boolean;
  summary: string;
  status: "draft" | "running" | "paused" | "completed" | "canceled";
  nodes: PlanNode[];
  updated_at: string;
}
