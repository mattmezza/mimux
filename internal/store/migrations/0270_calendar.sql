CREATE TABLE calendar_sources (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('local', 'caldav', 'ics')),
    endpoint TEXT NOT NULL DEFAULT '',
    collection TEXT NOT NULL DEFAULT '',
    username TEXT NOT NULL DEFAULT '',
    password TEXT NOT NULL DEFAULT '',
    writable INTEGER NOT NULL DEFAULT 0,
    automation INTEGER NOT NULL DEFAULT 0,
    auto_schedule INTEGER NOT NULL DEFAULT 0,
    scheduling_addresses TEXT NOT NULL DEFAULT '',
    sync_token TEXT NOT NULL DEFAULT '',
    last_synced INTEGER NOT NULL DEFAULT 0,
    sync_error TEXT NOT NULL DEFAULT '',
    UNIQUE (kind, endpoint, collection, username)
);

INSERT INTO calendar_sources (id, name, kind, writable) VALUES (1, 'Personal', 'local', 1);

CREATE TABLE calendar_defaults (
    account TEXT PRIMARY KEY,
    calendar_id INTEGER NOT NULL REFERENCES calendar_sources(id) ON DELETE CASCADE
);

CREATE TABLE calendar_objects (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    calendar_id INTEGER NOT NULL REFERENCES calendar_sources(id) ON DELETE CASCADE,
    href TEXT NOT NULL,
    etag TEXT NOT NULL DEFAULT '',
    data TEXT NOT NULL,
    UNIQUE (calendar_id, href)
);

CREATE TABLE calendar_entries (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    object_id INTEGER NOT NULL REFERENCES calendar_objects(id) ON DELETE CASCADE,
    uid TEXT NOT NULL,
    recurrence_id TEXT NOT NULL DEFAULT '',
    mail_account TEXT NOT NULL DEFAULT '',
    attendee TEXT NOT NULL DEFAULT '',
    message_id INTEGER NOT NULL DEFAULT 0,
    response TEXT NOT NULL DEFAULT '',
    revision INTEGER NOT NULL DEFAULT 1,
    UNIQUE (object_id, uid, recurrence_id)
);

CREATE INDEX idx_calendar_entry_uid ON calendar_entries(uid, recurrence_id);
CREATE INDEX idx_calendar_entry_account ON calendar_entries(mail_account, uid, recurrence_id);

CREATE TABLE calendar_scheduling (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    operation TEXT NOT NULL UNIQUE,
    event_id INTEGER NOT NULL,
    calendar_id INTEGER NOT NULL,
    account TEXT NOT NULL,
    sender TEXT NOT NULL,
    recipients TEXT NOT NULL,
    method TEXT NOT NULL,
    subject TEXT NOT NULL,
    data TEXT NOT NULL,
    state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'sending', 'sent', 'failed', 'uncertain')),
    last_error TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_calendar_scheduling_event ON calendar_scheduling(event_id, id DESC);
