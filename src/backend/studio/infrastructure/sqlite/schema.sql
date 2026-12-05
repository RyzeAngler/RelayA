PRAGMA foreign_keys = ON;
PRAGMA journal_mode = WAL;

-- 1. 本地项目
CREATE TABLE projects (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    root_path TEXT NOT NULL UNIQUE,           -- 规范化项目目录路径
    git_branch TEXT NOT NULL DEFAULT '',
    budget_limit_usd REAL NOT NULL DEFAULT 0, -- P2: 0 表示不限制
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    is_git_repo INTEGER NOT NULL DEFAULT 0
);

-- 2. 聊天室
CREATE TABLE rooms (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    next_seq INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    active_session_id TEXT NOT NULL DEFAULT '',
    session_start_seq INTEGER NOT NULL DEFAULT 0,
    host_agent_id TEXT NOT NULL DEFAULT '',
    host_provider_session_id TEXT NOT NULL DEFAULT '',
    always_use_host INTEGER NOT NULL DEFAULT 0 CHECK (always_use_host IN (0, 1))
);

-- 3. 聊天室内受管协作 Agent（1 聊天室 × 1 Agent = 1 固定原生会话）
CREATE TABLE room_agents (
    id TEXT PRIMARY KEY,
    room_id TEXT NOT NULL REFERENCES rooms(id) ON DELETE CASCADE,
    agent_type TEXT NOT NULL,                 -- 'codex' | 'antigravity' | 'deepseek-harness'
    display_name TEXT NOT NULL,
    model_name TEXT NOT NULL DEFAULT '',
    reasoning_effort TEXT NOT NULL DEFAULT '',
    fast_mode INTEGER NOT NULL DEFAULT 0 CHECK (fast_mode IN (0, 1)),
    display_order INTEGER NOT NULL DEFAULT 0 CHECK (display_order >= 0),
    protocol_session_id TEXT NOT NULL DEFAULT '',
    provider_session_id TEXT NOT NULL DEFAULT '', -- 首次调用固定，后续全部 resume 复用，直至用户主动“开启新会话”
    native_storage_hint TEXT NOT NULL DEFAULT '', -- 原应用查看/恢复提示（如 ~/.codex/sessions/ 或 DSH_HOME）
    active_checkpoint_id TEXT,                    -- 生效的“开启新会话”交接摘要
    last_synced_seq INTEGER NOT NULL DEFAULT 0,
    last_cumulative_input_tokens INTEGER NOT NULL DEFAULT 0,
    last_cumulative_output_tokens INTEGER NOT NULL DEFAULT 0,
    active_pid INTEGER NOT NULL DEFAULT 0,
    context_limit_tokens INTEGER NOT NULL DEFAULT 0,
    last_context_tokens INTEGER NOT NULL DEFAULT 0,
    context_occupancy_status TEXT NOT NULL DEFAULT 'unknown'
        CHECK (context_occupancy_status IN ('exact', 'unknown')),
    last_error TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL
);

-- 4. 原子“开启新会话”交接检查点（固化 covered_through_seq，杜绝游标归零重灌）
CREATE TABLE agent_rollover_checkpoints (
    id TEXT PRIMARY KEY,
    room_agent_id TEXT NOT NULL REFERENCES room_agents(id) ON DELETE CASCADE,
    previous_session_id TEXT NOT NULL,
    covered_through_seq INTEGER NOT NULL,
    summary_file TEXT NOT NULL,
    created_at TEXT NOT NULL
);

-- 5. 本机后台常驻服务配置与运行记录（智能体页统一启停，如 Pi / dsh 后台服务）
CREATE TABLE background_services (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,                -- 例如 'Pi' | 'DeepSeek Harness Web'
    command TEXT NOT NULL,
    args_json TEXT NOT NULL DEFAULT '[]',
    working_dir TEXT NOT NULL DEFAULT '',
    port_hint INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'stopped'
        CHECK (status IN ('stopped', 'starting', 'running', 'stopping', 'crashed')),
    pid INTEGER NOT NULL DEFAULT 0,
    pgid INTEGER NOT NULL DEFAULT 0,
    started_at TEXT,
    last_error TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL
);

-- 6. 聊天室消息流（记录每轮改动文件与重叠冲突提醒）
CREATE TABLE room_messages (
    id TEXT PRIMARY KEY,
    room_id TEXT NOT NULL REFERENCES rooms(id) ON DELETE CASCADE,
    seq INTEGER NOT NULL,
    sender_kind TEXT NOT NULL CHECK (sender_kind IN ('user', 'agent', 'system')),
    sender_agent_id TEXT,
    content_markdown TEXT NOT NULL,
    trace_steps_json TEXT NOT NULL DEFAULT '[]',
    touched_files_json TEXT NOT NULL DEFAULT '[]', -- 本轮实际修改的文件路径列表
    conflict_alert_json TEXT NOT NULL DEFAULT '',  -- 与并行 Agent 改到同一文件时的冲突提醒明细
    git_diff_stat TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'completed'
        CHECK (status IN ('queued','streaming','completed','failed','cancelled','skipped')),
    created_at TEXT NOT NULL,
    reply_to_message_id TEXT NOT NULL DEFAULT '',
    request_digest TEXT NOT NULL DEFAULT '',
    live_body_digest TEXT NOT NULL DEFAULT '',
    UNIQUE(room_id, seq)
);

-- 7. 项目共识条目
CREATE TABLE project_consensus_items (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    category TEXT NOT NULL CHECK (category IN ('goal', 'decision', 'constraint', 'file_change')),
    title TEXT NOT NULL,
    content TEXT NOT NULL,
    source_message_id TEXT,
    pinned INTEGER NOT NULL DEFAULT 1,
    revision INTEGER NOT NULL DEFAULT 1,
    updated_at TEXT NOT NULL
);

-- 8. P2 用量观测记录（归一化单轮增量）
CREATE TABLE usage_records (
    id TEXT PRIMARY KEY,
    execution_id TEXT NOT NULL,
    project_id TEXT NOT NULL,
    room_id TEXT NOT NULL,
    room_agent_id TEXT NOT NULL,
    message_id TEXT,
    provider TEXT NOT NULL,
    model TEXT NOT NULL,
    data_source TEXT NOT NULL CHECK (data_source IN ('cli_stream', 'local_quota_poll', 'optional_observer')),
    usage_granularity TEXT NOT NULL CHECK (usage_granularity IN ('single_request', 'turn_aggregate', 'session_delta')),
    uncached_input_tokens INTEGER NOT NULL DEFAULT 0,
    cached_input_tokens INTEGER NOT NULL DEFAULT 0,
    cache_write_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    reasoning_tokens INTEGER NOT NULL DEFAULT 0,
    last_request_context_tokens INTEGER,
    estimated_cost_usd REAL NOT NULL DEFAULT 0,
    pricing_kind TEXT NOT NULL DEFAULT 'subscription_reference'
        CHECK (pricing_kind IN ('api_estimated', 'subscription_reference', 'unknown')),
    latency_ms INTEGER NOT NULL DEFAULT 0,
    ttft_ms INTEGER NOT NULL DEFAULT 0,
    tps REAL NOT NULL DEFAULT 0,
    context_breakdown_json TEXT NOT NULL DEFAULT '', -- 10 类上下文构成 JSON（无底层数据源时为空）
    created_at TEXT NOT NULL
);

-- 9. P2 Tools / Skills / MCPs 细粒度调用明细（严格归属到对应 Agent）
CREATE TABLE usage_capability_events (
    id TEXT PRIMARY KEY,
    usage_record_id TEXT REFERENCES usage_records(id) ON DELETE CASCADE,
    project_id TEXT NOT NULL,
    agent_type TEXT NOT NULL,                     -- 'codex' | 'antigravity' | 'deepseek-harness'
    room_agent_id TEXT NOT NULL,
    capability_kind TEXT NOT NULL CHECK (capability_kind IN ('tool', 'mcp', 'skill', 'rule')),
    server_or_namespace TEXT NOT NULL DEFAULT '', -- 例如 MCP Server 名或 Skill 所属插件
    name TEXT NOT NULL,                           -- 例如 read_file / team_delegate / antigravity-guide
    call_count INTEGER NOT NULL DEFAULT 1,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    estimated_tokens INTEGER NOT NULL DEFAULT 0,  -- 工具返回/技能加载估算 Token（无数据时 0）
    created_at TEXT NOT NULL
);

CREATE INDEX idx_usage_cap_agent ON usage_capability_events(agent_type, capability_kind, created_at DESC);

-- 10. P2 本地配额池快照（参考 antigravity-usage-monitor）
CREATE TABLE quota_snapshots (
    id TEXT PRIMARY KEY,
    provider TEXT NOT NULL,
    pool_name TEXT NOT NULL,
    remaining_percent REAL,
    reset_at TEXT,
    stale INTEGER NOT NULL DEFAULT 0,
    source_note TEXT NOT NULL DEFAULT '',
    observed_at TEXT NOT NULL,
    UNIQUE(provider, pool_name)
);

-- Query and foreign-key access paths; part of the strict current schema.
CREATE INDEX idx_projects_updated ON projects(updated_at DESC, id);
CREATE INDEX idx_rooms_project_updated ON rooms(project_id, updated_at DESC, id);
CREATE INDEX idx_room_agents_room ON room_agents(room_id, id);
CREATE INDEX idx_rollover_agent_created ON agent_rollover_checkpoints(room_agent_id, created_at DESC);
CREATE INDEX idx_room_messages_committed ON room_messages(room_id, seq) WHERE status NOT IN ('queued','streaming');
CREATE INDEX idx_consensus_project_order ON project_consensus_items(project_id, pinned DESC, updated_at DESC, id);
CREATE INDEX idx_usage_records_agent_scope ON usage_records(provider, project_id, room_agent_id, created_at DESC);
CREATE INDEX idx_usage_records_execution ON usage_records(execution_id COLLATE NOCASE);
CREATE INDEX idx_usage_cap_scope ON usage_capability_events(agent_type, project_id, room_agent_id, capability_kind);
CREATE INDEX idx_usage_cap_record ON usage_capability_events(usage_record_id);

CREATE UNIQUE INDEX idx_rooms_active_session ON rooms(active_session_id);

CREATE TABLE runs (
    id TEXT PRIMARY KEY,
    room_id TEXT NOT NULL REFERENCES rooms(id) ON DELETE CASCADE,
    session_id TEXT NOT NULL,
    trigger_msg_id TEXT NOT NULL UNIQUE REFERENCES room_messages(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL
);
CREATE INDEX idx_runs_room ON runs(room_id,session_id,created_at);
CREATE TABLE turns (
    id TEXT PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    seq INTEGER NOT NULL,
    agent_id TEXT NOT NULL,
    submission_id TEXT NOT NULL DEFAULT '',
    message_id TEXT NOT NULL UNIQUE REFERENCES room_messages(id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    task TEXT NOT NULL,
    input_files TEXT NOT NULL,
    output_file TEXT NOT NULL,
    delivery_mode TEXT NOT NULL,
    outputs TEXT NOT NULL,
    deliveries TEXT NOT NULL DEFAULT '[]',
    status TEXT NOT NULL CHECK (status IN ('pending','queued','running','completed','failed','cancelled','skipped')),
    blocked_by TEXT NOT NULL DEFAULT '',
    error_text TEXT NOT NULL DEFAULT '',
    started_at INTEGER,
    finished_at INTEGER,
    UNIQUE(run_id,id),
    UNIQUE(run_id,seq)
);
CREATE INDEX idx_turns_agent_run ON turns(agent_id,run_id);
CREATE INDEX idx_turns_run_status ON turns(run_id,status);
CREATE TABLE turn_edges (
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    from_turn_id TEXT NOT NULL,
    to_turn_id TEXT NOT NULL,
    PRIMARY KEY(run_id,from_turn_id,to_turn_id),
    FOREIGN KEY(run_id,from_turn_id) REFERENCES turns(run_id,id) ON DELETE CASCADE,
    FOREIGN KEY(run_id,to_turn_id) REFERENCES turns(run_id,id) ON DELETE CASCADE,
    CHECK(from_turn_id <> to_turn_id)
);
CREATE INDEX idx_edges_to ON turn_edges(run_id,to_turn_id);

CREATE TABLE studio_member_directories (
    room_id TEXT NOT NULL REFERENCES rooms(id) ON DELETE CASCADE,
    member_id TEXT PRIMARY KEY,
    directory TEXT COLLATE NOCASE NOT NULL,
    UNIQUE(room_id,directory)
);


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
