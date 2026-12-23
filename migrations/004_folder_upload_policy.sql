ALTER TABLE folders ADD COLUMN upload_policy TEXT NOT NULL DEFAULT 'owner'
    CHECK (upload_policy IN ('owner', 'members'));

CREATE INDEX idx_folder_photos ON media_items(folder_id, created_at DESC, id)
    WHERE deleted_at IS NULL AND media_type = 'image';
