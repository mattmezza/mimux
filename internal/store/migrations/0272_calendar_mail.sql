CREATE TABLE calendar_mail (
    message_id INTEGER PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
    state TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'pending', 'done')),
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt INTEGER NOT NULL DEFAULT 0,
    account TEXT NOT NULL DEFAULT '',
    uid TEXT NOT NULL DEFAULT '',
    recurrence_id TEXT NOT NULL DEFAULT '',
    organizer TEXT NOT NULL DEFAULT '',
    method TEXT NOT NULL DEFAULT '',
    sequence INTEGER NOT NULL DEFAULT 0,
    stamp INTEGER NOT NULL DEFAULT 0,
    title TEXT NOT NULL DEFAULT '',
    starts INTEGER NOT NULL DEFAULT 0,
    ends INTEGER NOT NULL DEFAULT 0,
    all_day INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX calendar_mail_queue ON calendar_mail(next_attempt, message_id) WHERE state='queued';
CREATE INDEX calendar_mail_invitation ON calendar_mail(account, uid, recurrence_id, organizer);
