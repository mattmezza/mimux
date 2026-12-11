CREATE TABLE calendar_hidden_declines (
    account TEXT NOT NULL REFERENCES accounts(name) ON DELETE CASCADE,
    uid TEXT NOT NULL,
    recurrence_id TEXT NOT NULL,
    organizer TEXT NOT NULL,
    attendee TEXT NOT NULL,
    sequence INTEGER NOT NULL,
    stamp INTEGER NOT NULL,
    PRIMARY KEY (account, uid, recurrence_id, organizer, attendee)
);
