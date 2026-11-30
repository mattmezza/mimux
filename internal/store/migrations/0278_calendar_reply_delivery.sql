ALTER TABLE calendar_scheduling ADD COLUMN sent_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE calendar_scheduling ADD COLUMN reply_subject TEXT NOT NULL DEFAULT '';
ALTER TABLE calendar_scheduling ADD COLUMN in_reply_to TEXT NOT NULL DEFAULT '';
ALTER TABLE calendar_scheduling ADD COLUMN mail_references TEXT NOT NULL DEFAULT '';
ALTER TABLE calendar_entries ADD COLUMN provider_responded_at INTEGER NOT NULL DEFAULT 0;
