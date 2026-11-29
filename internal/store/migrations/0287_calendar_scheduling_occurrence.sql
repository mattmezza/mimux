ALTER TABLE calendar_scheduling ADD COLUMN series_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE calendar_scheduling ADD COLUMN occurrence TEXT NOT NULL DEFAULT '';
