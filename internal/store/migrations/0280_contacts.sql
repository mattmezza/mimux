CREATE TABLE contact_connections (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    url TEXT NOT NULL,
    username TEXT NOT NULL DEFAULT '',
    password TEXT NOT NULL DEFAULT '',
    UNIQUE (url, username)
);

CREATE TABLE contact_books (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    connection_id INTEGER REFERENCES contact_connections(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('local', 'carddav')),
    writable INTEGER NOT NULL DEFAULT 1,
    automation INTEGER NOT NULL DEFAULT 0,
    remote_path TEXT NOT NULL DEFAULT '',
    vcard_version TEXT NOT NULL DEFAULT '3.0',
    last_synced TEXT NOT NULL DEFAULT '',
    sync_error TEXT NOT NULL DEFAULT '',
    UNIQUE (connection_id, remote_path)
);

INSERT INTO contact_books (id, name, kind) VALUES (1, 'Personal', 'local');

CREATE TABLE contacts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    book_id INTEGER NOT NULL REFERENCES contact_books(id) ON DELETE CASCADE,
    uid TEXT NOT NULL,
    name TEXT NOT NULL,
    search_key TEXT NOT NULL,
    fields TEXT NOT NULL,
    raw TEXT NOT NULL DEFAULT '',
    remote_path TEXT NOT NULL DEFAULT '',
    etag TEXT NOT NULL DEFAULT '',
    revision INTEGER NOT NULL DEFAULT 1,
    UNIQUE (book_id, uid)
);

CREATE UNIQUE INDEX contacts_remote_path ON contacts (book_id, remote_path) WHERE remote_path <> '';
CREATE INDEX contacts_by_book_name ON contacts (book_id, name COLLATE NOCASE, id);
