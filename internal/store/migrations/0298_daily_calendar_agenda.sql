CREATE TABLE calendar_agenda_deliveries (
    day TEXT PRIMARY KEY,
    state TEXT NOT NULL CHECK (state IN ('sending', 'sent', 'retry', 'uncertain')),
    next_attempt INTEGER NOT NULL DEFAULT 0
);
