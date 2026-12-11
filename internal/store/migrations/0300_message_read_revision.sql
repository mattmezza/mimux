ALTER TABLE messages ADD COLUMN read_revision INTEGER NOT NULL DEFAULT 0;

-- Existing messages can keep the empty key. Every later insert gets a fresh
-- key, so reuse of a deleted SQLite id is distinguishable after an upgrade.
ALTER TABLE messages ADD COLUMN instance_key TEXT NOT NULL DEFAULT '';
