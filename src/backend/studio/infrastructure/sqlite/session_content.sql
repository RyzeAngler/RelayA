
CREATE TABLE studio_memory_entries (
    session_id TEXT NOT NULL,
    request_id TEXT NOT NULL,
    revision INTEGER NOT NULL CHECK(revision>=1),
    file_offset INTEGER NOT NULL,
    byte_length INTEGER NOT NULL,
    digest TEXT NOT NULL,
    deleted INTEGER NOT NULL CHECK(deleted IN(0,1)),
    PRIMARY KEY(session_id,request_id),
    FOREIGN KEY(session_id,request_id) REFERENCES studio_memory_appends(session_id,request_id) ON DELETE CASCADE
);

CREATE TABLE studio_memory_rewrites (
    session_id TEXT NOT NULL,
    operation_id TEXT NOT NULL,
    request_id TEXT NOT NULL,
    expected_revision INTEGER NOT NULL,
    kind TEXT NOT NULL CHECK(kind IN('edit','delete')),
    request_digest TEXT NOT NULL,
    before_digest TEXT NOT NULL,
    after_digest TEXT NOT NULL,
    line_digest TEXT NOT NULL,
    byte_length INTEGER NOT NULL,
    committed INTEGER NOT NULL CHECK(committed IN(0,1)),
    PRIMARY KEY(session_id,operation_id),
    FOREIGN KEY(session_id,request_id) REFERENCES studio_memory_entries(session_id,request_id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX idx_memory_rewrite_pending ON studio_memory_rewrites(session_id) WHERE committed=0;

CREATE TABLE studio_reported_files (
    turn_id TEXT NOT NULL REFERENCES turns(id) ON DELETE CASCADE,
    path TEXT NOT NULL,
    error_text TEXT NOT NULL DEFAULT '',
    PRIMARY KEY(turn_id,path)
);

CREATE TABLE studio_legacy_artifact_turns (
    turn_id TEXT NOT NULL PRIMARY KEY REFERENCES turns(id) ON DELETE CASCADE
);
