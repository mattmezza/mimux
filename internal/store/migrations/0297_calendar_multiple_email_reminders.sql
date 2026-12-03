ALTER TABLE calendar_email_reminders RENAME TO calendar_email_reminders_single;
ALTER TABLE calendar_email_reminder_deliveries RENAME TO calendar_email_reminder_deliveries_single;

CREATE TABLE calendar_email_reminders (
    event_id INTEGER NOT NULL REFERENCES calendar_entries(id) ON DELETE CASCADE,
    occurrence TEXT NOT NULL DEFAULT '',
    account TEXT NOT NULL,
    recipient TEXT NOT NULL,
    days INTEGER NOT NULL CHECK (days BETWEEN 0 AND 365),
    time_zone TEXT NOT NULL,
    enabled_at INTEGER NOT NULL,
    PRIMARY KEY (event_id, occurrence, days, account)
);

CREATE TABLE calendar_email_reminder_deliveries (
    event_id INTEGER NOT NULL REFERENCES calendar_entries(id) ON DELETE CASCADE,
    occurrence TEXT NOT NULL DEFAULT '',
    days INTEGER NOT NULL,
    account TEXT NOT NULL,
    recipient TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('sending', 'sent', 'retry', 'uncertain')),
    next_attempt INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (event_id, occurrence, days, account, recipient)
);

INSERT INTO calendar_email_reminders
SELECT * FROM calendar_email_reminders_single;

INSERT INTO calendar_email_reminder_deliveries
    (event_id, occurrence, days, account, recipient, state, next_attempt)
SELECT d.event_id, d.occurrence, r.days, r.account, r.recipient, d.state, d.next_attempt
FROM calendar_email_reminder_deliveries_single d
JOIN calendar_email_reminders_single r
    ON d.event_id = r.event_id AND r.occurrence = COALESCE(
        (SELECT occurrence FROM calendar_email_reminders_single
         WHERE event_id = d.event_id AND occurrence = d.occurrence), '')
WHERE r.days > 0;

DROP TABLE calendar_email_reminder_deliveries_single;
DROP TABLE calendar_email_reminders_single;
