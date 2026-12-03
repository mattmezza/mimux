CREATE TABLE google_contact_accounts (
    subject TEXT PRIMARY KEY,
    client_id TEXT NOT NULL,
    client_secret TEXT NOT NULL,
    access_token TEXT NOT NULL,
    refresh_token TEXT NOT NULL,
    expiry INTEGER NOT NULL
);

-- A portable backup restores the connection without the OAuth grant.
ALTER TABLE contact_connections ADD COLUMN google_account TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX contact_connections_google_account
    ON contact_connections(google_account) WHERE google_account <> '';

ALTER TABLE contact_books ADD COLUMN sync_token TEXT NOT NULL DEFAULT '';

-- Google assigns the contact UID on creation. Remember the UID supplied by
-- each vCard import so repeating it does not create a second remote contact.
ALTER TABLE contacts ADD COLUMN import_uid TEXT NOT NULL DEFAULT '';
CREATE INDEX contacts_import_uid ON contacts(book_id, import_uid) WHERE import_uid <> '';
