CREATE TABLE calendar_email_reminders (
    event_id INTEGER NOT NULL REFERENCES calendar_entries(id) ON DELETE CASCADE,
    occurrence TEXT NOT NULL DEFAULT '',
    account TEXT NOT NULL,
    recipient TEXT NOT NULL,
    days INTEGER NOT NULL CHECK (days BETWEEN 0 AND 365),
    time_zone TEXT NOT NULL,
    enabled_at INTEGER NOT NULL,
    PRIMARY KEY (event_id, occurrence)
);

CREATE TABLE calendar_email_reminder_deliveries (
    event_id INTEGER NOT NULL REFERENCES calendar_entries(id) ON DELETE CASCADE,
    occurrence TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL CHECK (state IN ('sending', 'sent', 'retry', 'uncertain')),
    next_attempt INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (event_id, occurrence)
);
