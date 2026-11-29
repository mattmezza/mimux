ALTER TABLE messages ADD COLUMN star_dirty INTEGER NOT NULL DEFAULT 0;
CREATE INDEX messages_star_dirty ON messages(account, folder_id, is_starred, id) WHERE star_dirty = 1 AND pending_move = 0;
