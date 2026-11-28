-- Older invitations used to be marked done without preserving their
-- meeting identity when a newer version had already been indexed.
UPDATE calendar_mail
SET state='queued', attempts=0, next_attempt=0
WHERE state='done' AND uid='' AND attempts=0
  AND message_id IN (SELECT id FROM messages WHERE unixepoch(date)>=unixepoch()-45*86400);
