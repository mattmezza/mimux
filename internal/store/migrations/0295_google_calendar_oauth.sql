CREATE TABLE google_calendar_accounts (
    subject TEXT PRIMARY KEY,
    client_id TEXT NOT NULL,
    client_secret TEXT NOT NULL,
    access_token TEXT NOT NULL,
    refresh_token TEXT NOT NULL,
    expiry INTEGER NOT NULL
);

-- A portable backup retains the connection but requires Google authorization
-- again, so this reference can exist without a matching credential row.
ALTER TABLE calendar_sources ADD COLUMN google_account TEXT NOT NULL DEFAULT '';
CREATE INDEX idx_calendar_google_account ON calendar_sources(google_account) WHERE google_account <> '';
