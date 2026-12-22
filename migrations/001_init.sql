CREATE TABLE users (
    id TEXT PRIMARY KEY NOT NULL,
    email TEXT UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,
    display_name TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE TABLE folders (
    id TEXT PRIMARY KEY NOT NULL,
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    parent_id TEXT REFERENCES folders(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    visibility TEXT NOT NULL DEFAULT 'all' CHECK (visibility IN ('all', 'restricted')),
    created_at TEXT NOT NULL
);

CREATE TABLE folder_permissions (
    folder_id TEXT NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    PRIMARY KEY (folder_id, user_id)
);

CREATE TABLE media_items (
    id TEXT PRIMARY KEY NOT NULL,
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    folder_id TEXT REFERENCES folders(id) ON DELETE SET NULL,
    storage_key TEXT UNIQUE NOT NULL,
    thumb_key TEXT,
    original_name TEXT NOT NULL,
    mime_type TEXT NOT NULL,
    media_type TEXT NOT NULL CHECK (media_type IN ('image', 'video')),
    size_bytes INTEGER NOT NULL CHECK (size_bytes > 0),
    taken_at TEXT,
    year_group INTEGER,
    visibility TEXT NOT NULL DEFAULT 'all' CHECK (visibility IN ('all', 'restricted')),
    deleted_at TEXT,
    created_at TEXT NOT NULL
);

CREATE TABLE media_permissions (
    media_id TEXT NOT NULL REFERENCES media_items(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    PRIMARY KEY (media_id, user_id)
);

CREATE INDEX idx_folders_owner ON folders(owner_id);
CREATE INDEX idx_folders_parent ON folders(parent_id);
CREATE INDEX idx_media_owner ON media_items(owner_id);
CREATE INDEX idx_media_folder ON media_items(folder_id);
CREATE INDEX idx_media_year_active ON media_items(year_group) WHERE deleted_at IS NULL;
CREATE INDEX idx_media_trash_ttl ON media_items(deleted_at) WHERE deleted_at IS NOT NULL;
