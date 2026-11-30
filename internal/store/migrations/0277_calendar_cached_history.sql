-- Older versions are available only when their message body is still local.
-- The worker treats requests outside the normal age window as cache-only.
UPDATE calendar_mail
SET state='queued', attempts=0, next_attempt=0
WHERE state='done' AND uid='' AND attempts=0
  AND message_id IN (SELECT message_id FROM message_bodies)
  AND message_id IN (SELECT id FROM messages WHERE unixepoch(date)<unixepoch()-45*86400);
