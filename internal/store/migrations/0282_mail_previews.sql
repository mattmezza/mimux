ALTER TABLE messages ADD COLUMN preview_checked INTEGER NOT NULL DEFAULT 0;

CREATE INDEX idx_messages_pending_structure ON messages(folder_id, structure_known, id DESC)
    WHERE structure_known=0 OR (snippet='' AND preview_checked=0);
