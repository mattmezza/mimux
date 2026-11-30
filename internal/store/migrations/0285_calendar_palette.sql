ALTER TABLE calendar_sources ADD COLUMN palette_color INTEGER NOT NULL DEFAULT 0 CHECK (palette_color BETWEEN 0 AND 12);
