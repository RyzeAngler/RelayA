-- Additive metadata for file sessions, installed atomically for compatible workspaces.
CREATE TABLE studio_member_directories (
    room_id TEXT NOT NULL REFERENCES rooms(id) ON DELETE CASCADE,
    member_id TEXT PRIMARY KEY,
    directory TEXT COLLATE NOCASE NOT NULL,
    UNIQUE(room_id,directory)
);


ALTER TABLE studio_plan_nodes ADD COLUMN artifact_contract TEXT NOT NULL DEFAULT '{}';
DROP INDEX idx_studio_plan_artifact;
CREATE UNIQUE INDEX idx_studio_plan_artifact ON studio_plan_nodes(output_file COLLATE NOCASE) WHERE output_file<>'';

CREATE TABLE studio_memory_appends (
    room_id TEXT NOT NULL REFERENCES rooms(id) ON DELETE CASCADE,
    session_id TEXT NOT NULL,
    request_id TEXT NOT NULL,
    retry_ids TEXT NOT NULL DEFAULT '[]',
    created_at TEXT NOT NULL,
    agent TEXT NOT NULL,
    file_offset INTEGER NOT NULL,
    byte_length INTEGER NOT NULL,
    digest TEXT NOT NULL,
    committed INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(session_id,request_id)
);
CREATE UNIQUE INDEX idx_memory_pending ON studio_memory_appends(session_id) WHERE committed=0;

ALTER TABLE agent_rollover_checkpoints ADD COLUMN summary_file TEXT NOT NULL DEFAULT '';

ALTER TABLE room_messages ADD COLUMN live_body_digest TEXT NOT NULL DEFAULT '';
