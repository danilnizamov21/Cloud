-- Меняем CHECK без пересоздания folders и каскадного изменения дочерних записей.
ALTER TABLE folders RENAME COLUMN upload_policy TO old_upload_policy;
ALTER TABLE folders ADD COLUMN upload_policy TEXT NOT NULL DEFAULT 'owner'
    CHECK (upload_policy IN ('owner', 'members', 'selected'));
UPDATE folders SET upload_policy = old_upload_policy;
ALTER TABLE folders DROP COLUMN old_upload_policy;

CREATE TABLE folder_uploaders (
    folder_id TEXT NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (folder_id, user_id)
);

DROP INDEX idx_folder_photos;
CREATE INDEX idx_folder_media ON media_items(folder_id, created_at DESC, id)
    WHERE deleted_at IS NULL;
