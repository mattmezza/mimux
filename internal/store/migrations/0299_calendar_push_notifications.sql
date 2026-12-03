ALTER TABLE calendar_email_reminders RENAME TO calendar_reminders;
ALTER TABLE calendar_reminders ADD COLUMN push INTEGER NOT NULL DEFAULT 0 CHECK (push IN (0, 1));

ALTER TABLE calendar_email_reminder_deliveries RENAME TO calendar_reminder_deliveries;

ALTER TABLE calendar_agenda_deliveries RENAME TO calendar_agenda_email_deliveries;
CREATE TABLE calendar_agenda_deliveries (
    day TEXT NOT NULL,
    channel TEXT NOT NULL CHECK (channel IN ('email', 'push')),
    state TEXT NOT NULL CHECK (state IN ('sending', 'sent', 'retry', 'uncertain')),
    next_attempt INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (day, channel)
);

INSERT INTO calendar_agenda_deliveries (day, channel, state, next_attempt)
SELECT day, 'email', state, next_attempt FROM calendar_agenda_email_deliveries;

DROP TABLE calendar_agenda_email_deliveries;
