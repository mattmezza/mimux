ALTER TABLE calendar_mail ADD COLUMN recurrence_data TEXT;
ALTER TABLE workspace_changes ADD COLUMN series_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE workspace_changes ADD COLUMN occurrence TEXT NOT NULL DEFAULT '';
