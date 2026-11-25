PRAGMA foreign_keys = ON;

CREATE TABLE IF NOT EXISTS persons (
    id TEXT PRIMARY KEY,
    display_name TEXT NOT NULL,
    avatar_uri TEXT NOT NULL DEFAULT '',
    timezone TEXT NOT NULL DEFAULT 'UTC',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS local_profile (
    person_id TEXT NOT NULL,
    device_id TEXT NOT NULL,
    hub_id TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS devices (
    id TEXT PRIMARY KEY,
    person_id TEXT NOT NULL REFERENCES persons(id),
    name TEXT NOT NULL,
    hostname TEXT NOT NULL,
    os TEXT NOT NULL,
    arch TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS hubs (
    id TEXT PRIMARY KEY,
    device_id TEXT NOT NULL UNIQUE REFERENCES devices(id),
    name TEXT NOT NULL DEFAULT 'RelayA',
    address TEXT NOT NULL DEFAULT '',
    port INTEGER NOT NULL DEFAULT 0,
    app_version TEXT NOT NULL,
    protocol_version TEXT NOT NULL,
    status TEXT NOT NULL,
    network_status TEXT NOT NULL DEFAULT 'disconnected',
    latency_ms INTEGER NOT NULL DEFAULT 0,
    last_seen_at TEXT,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS agents (
    id TEXT PRIMARY KEY,
    device_id TEXT NOT NULL REFERENCES devices(id),
    provider TEXT NOT NULL,
    display_name TEXT NOT NULL,
    command TEXT NOT NULL,
    version TEXT NOT NULL,
    default_cwd TEXT NOT NULL,
    status TEXT NOT NULL,
    shared INTEGER NOT NULL DEFAULT 0,
    capabilities_json TEXT NOT NULL,
    last_heartbeat_at TEXT,
    probe_latency_ms INTEGER NOT NULL DEFAULT 0,
    is_default INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS tasks (
    id TEXT PRIMARY KEY,
    trace_id TEXT NOT NULL,
    origin_person_id TEXT NOT NULL,
    origin_device_id TEXT NOT NULL,
    origin_agent_id TEXT,
    origin_session_id TEXT,
    target_person_id TEXT NOT NULL,
    target_device_id TEXT NOT NULL,
    preferred_provider TEXT,
    preferred_agent_id TEXT,
    assigned_agent_id TEXT,
    assignment_mode TEXT,
    current_attempt_id TEXT,
    title TEXT NOT NULL,
    description TEXT NOT NULL,
    expected_output TEXT NOT NULL,
    execution_json TEXT NOT NULL,
    context_bundle_id TEXT NOT NULL,
    result_bundle_id TEXT,
    status TEXT NOT NULL,
    revision INTEGER NOT NULL,
    failure_code TEXT NOT NULL DEFAULT '',
    failure_message TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    received_at TEXT,
    updated_at TEXT NOT NULL,
    accepted_at TEXT,
    started_at TEXT,
    completed_at TEXT,
    cancel_requested_at TEXT
);

CREATE INDEX IF NOT EXISTS idx_tasks_target_status ON tasks(target_person_id, status);
CREATE INDEX IF NOT EXISTS idx_tasks_origin_updated ON tasks(origin_person_id, updated_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_tasks_active_agent ON tasks(assigned_agent_id)
    WHERE assigned_agent_id IS NOT NULL AND status IN ('starting', 'running');

CREATE TABLE IF NOT EXISTS task_attempts (
    id TEXT PRIMARY KEY,
    task_id TEXT NOT NULL REFERENCES tasks(id),
    number INTEGER NOT NULL,
    mode TEXT NOT NULL,
    agent_id TEXT,
    local_working_dir TEXT NOT NULL DEFAULT '',
    session_id TEXT,
    status TEXT NOT NULL,
    failure_code TEXT NOT NULL DEFAULT '',
    failure_message TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    started_at TEXT,
    ended_at TEXT,
    UNIQUE(task_id, number)
);

CREATE TABLE IF NOT EXISTS agent_sessions (
    id TEXT PRIMARY KEY,
    agent_id TEXT NOT NULL REFERENCES agents(id),
    provider_session_id TEXT NOT NULL,
    pid INTEGER NOT NULL DEFAULT 0,
    cwd TEXT NOT NULL,
    status TEXT NOT NULL,
    started_at TEXT NOT NULL,
    last_event_at TEXT NOT NULL,
    ended_at TEXT
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_task_attempts_session ON task_attempts(session_id) WHERE session_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_agent_sessions_status ON agent_sessions(status, last_event_at);
CREATE UNIQUE INDEX IF NOT EXISTS idx_agent_sessions_provider_identity ON agent_sessions(agent_id, provider_session_id) WHERE provider_session_id <> '';

CREATE TABLE IF NOT EXISTS execution_leases (
    attempt_id TEXT PRIMARY KEY REFERENCES task_attempts(id),
    owner_id TEXT NOT NULL,
    acquired_at TEXT NOT NULL,
    heartbeat_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_execution_leases_heartbeat ON execution_leases(heartbeat_at);

CREATE TABLE IF NOT EXISTS context_bundles (
    id TEXT PRIMARY KEY,
    summary TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS context_items (
    id TEXT PRIMARY KEY,
    bundle_id TEXT NOT NULL REFERENCES context_bundles(id),
    ordinal INTEGER NOT NULL,
    kind TEXT NOT NULL,
    title TEXT NOT NULL,
    text TEXT NOT NULL,
    uri TEXT NOT NULL,
    artifact_id TEXT,
    metadata_json TEXT NOT NULL,
    UNIQUE(bundle_id, ordinal)
);

CREATE TABLE IF NOT EXISTS result_bundles (
    id TEXT PRIMARY KEY,
    attempt_id TEXT NOT NULL UNIQUE,
    summary TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS result_items (
    id TEXT PRIMARY KEY,
    bundle_id TEXT NOT NULL REFERENCES result_bundles(id),
    ordinal INTEGER NOT NULL,
    kind TEXT NOT NULL,
    title TEXT NOT NULL,
    content TEXT NOT NULL,
    artifact_id TEXT,
    UNIQUE(bundle_id, ordinal)
);

CREATE TABLE IF NOT EXISTS artifacts (
    id TEXT PRIMARY KEY,
    owner_person_id TEXT NOT NULL,
    task_id TEXT,
    name TEXT NOT NULL,
    mime_type TEXT NOT NULL,
    size_bytes INTEGER NOT NULL,
    sha256 TEXT NOT NULL,
    path TEXT NOT NULL,
    status TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_artifacts_task ON artifacts(task_id, status);

CREATE TABLE IF NOT EXISTS messages (
    id TEXT PRIMARY KEY,
    task_id TEXT,
    from_person_id TEXT NOT NULL,
    from_agent_id TEXT,
    to_person_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    content TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS task_events (
    id TEXT PRIMARY KEY,
    task_id TEXT NOT NULL REFERENCES tasks(id),
    trace_id TEXT NOT NULL,
    revision INTEGER NOT NULL,
    type TEXT NOT NULL,
    actor_type TEXT NOT NULL,
    actor_id TEXT NOT NULL,
    payload TEXT NOT NULL,
    created_at TEXT NOT NULL,
    UNIQUE(task_id, revision)
);

CREATE TABLE IF NOT EXISTS wire_messages (
    id TEXT PRIMARY KEY,
    peer_hub_id TEXT NOT NULL,
    stream_key TEXT NOT NULL,
    direction TEXT NOT NULL,
    type TEXT NOT NULL,
    aggregate_id TEXT NOT NULL,
    aggregate_revision INTEGER NOT NULL,
    payload TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending', 'sent', 'acknowledged', 'failed', 'received', 'superseded')),
    attempts INTEGER NOT NULL DEFAULT 0,
    next_retry_at TEXT,
    created_at TEXT NOT NULL,
    acknowledged_at TEXT
);

CREATE INDEX IF NOT EXISTS idx_wire_pending ON wire_messages(status, next_retry_at, created_at);
CREATE INDEX IF NOT EXISTS idx_wire_stream_head ON wire_messages(peer_hub_id, stream_key, aggregate_revision, created_at, id);

CREATE TABLE IF NOT EXISTS inbound_acks (
    message_id TEXT PRIMARY KEY,
    status TEXT NOT NULL,
    aggregate_revision INTEGER NOT NULL,
    error_code TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS app_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    relaya_name TEXT NOT NULL DEFAULT 'RelayA',
    default_agent_id TEXT,
    data_directory TEXT NOT NULL DEFAULT '',
    file_directory TEXT NOT NULL DEFAULT '',
    notify_task_received INTEGER NOT NULL DEFAULT 1,
    notify_task_completed INTEGER NOT NULL DEFAULT 1,
    timezone TEXT NOT NULL DEFAULT 'UTC',
    connection_key TEXT NOT NULL DEFAULT '',
    connection_revision INTEGER NOT NULL DEFAULT 1,
    identity_private_key BLOB NOT NULL DEFAULT X'',
    identity_public_key BLOB NOT NULL DEFAULT X'',
    revision INTEGER NOT NULL DEFAULT 1,
    last_saved_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS peer_identities (
    hub_id TEXT PRIMARY KEY,
    public_key BLOB NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS peer_snapshot_revisions (
    hub_id TEXT PRIMARY KEY,
    revision INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS local_snapshot_revisions (
    hub_id TEXT PRIMARY KEY,
    revision INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS media (
    id TEXT PRIMARY KEY,
    owner_person_id TEXT REFERENCES persons(id),
    kind TEXT NOT NULL,
    mime_type TEXT NOT NULL,
    size_bytes INTEGER NOT NULL,
    sha256 TEXT NOT NULL,
    content BLOB NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS idempotency_keys (
    key TEXT PRIMARY KEY,
    method TEXT NOT NULL,
    path TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    state TEXT NOT NULL,
    http_status INTEGER NOT NULL,
    response_json TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS desktop_events (
    sequence INTEGER PRIMARY KEY AUTOINCREMENT,
    id TEXT NOT NULL UNIQUE,
    type TEXT NOT NULL,
    resource_type TEXT NOT NULL,
    resource_id TEXT NOT NULL,
    revision INTEGER NOT NULL DEFAULT 0,
    payload TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_desktop_events_created ON desktop_events(created_at);

-- Local client routing and result delivery never leave this Hub.
CREATE TABLE IF NOT EXISTS client_bindings (
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL UNIQUE REFERENCES tasks(id),
 client_kind TEXT NOT NULL,
 thread_id TEXT NOT NULL,
 call_id TEXT NOT NULL,
 profile_ref TEXT NOT NULL,
 mode TEXT NOT NULL,
 reason TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS mcp_task_creations (
 scope TEXT NOT NULL,
 business_key TEXT NOT NULL,
 request_hash TEXT NOT NULL,
 task_id TEXT NOT NULL REFERENCES tasks(id),
 PRIMARY KEY(scope,business_key)
);
CREATE TABLE IF NOT EXISTS return_outbox (
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES tasks(id),
 terminal_revision INTEGER NOT NULL,
 binding_id TEXT NOT NULL REFERENCES client_bindings(id),
 state TEXT NOT NULL,
 submission_id TEXT NOT NULL DEFAULT '',
 reason TEXT NOT NULL DEFAULT '',
 attempts INTEGER NOT NULL DEFAULT 0,
 next_attempt_at TEXT NOT NULL,
 UNIQUE(task_id,terminal_revision,binding_id)
);
CREATE INDEX IF NOT EXISTS idx_return_outbox_due ON return_outbox(state,next_attempt_at);
