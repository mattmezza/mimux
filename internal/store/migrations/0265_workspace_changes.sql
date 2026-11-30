CREATE TABLE workspace_changes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    event TEXT NOT NULL,
    source_id INTEGER NOT NULL,
    resource_id INTEGER NOT NULL,
    origin TEXT NOT NULL,
    occurred_at INTEGER NOT NULL DEFAULT (unixepoch())
);
