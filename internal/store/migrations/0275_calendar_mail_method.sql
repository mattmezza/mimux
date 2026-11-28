ALTER TABLE calendar_mail ADD COLUMN method TEXT NOT NULL DEFAULT '';

-- Reclassify previously indexed invitations and retry messages that failed
-- while the method column was missing. This recovers older cancellation rows.
UPDATE calendar_mail
SET state='queued', attempts=0, next_attempt=0
WHERE uid<>'' OR attempts>0;
