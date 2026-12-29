-- +goose NO TRANSACTION
-- +goose Up
-- +goose StatementBegin
PRAGMA foreign_keys = OFF;
BEGIN;

CREATE TABLE library_new (
    id                     TEXT PRIMARY KEY NOT NULL,
    name                   TEXT NOT NULL,
    path                   TEXT NOT NULL UNIQUE,
    type                   TEXT NOT NULL DEFAULT 'doujinshi'
                                  CHECK (type IN ('doujinshi', 'audio', 'imageset')),
    created_at             DATETIME NOT NULL DEFAULT (datetime('now')),
    updated_at             DATETIME NOT NULL DEFAULT (datetime('now')),
    scan_interval_minutes  INTEGER NOT NULL DEFAULT 0,
    watch_enabled          INTEGER NOT NULL DEFAULT 1,
    last_scanned_at        DATETIME,
    default_audio_folder   TEXT NOT NULL DEFAULT ''
);

INSERT INTO library_new (
    id, name, path, type, created_at, updated_at,
    scan_interval_minutes, watch_enabled, last_scanned_at, default_audio_folder
)
SELECT
    id, name, path, type, created_at, updated_at,
    scan_interval_minutes, watch_enabled, last_scanned_at, default_audio_folder
FROM library;

DROP TABLE library;
ALTER TABLE library_new RENAME TO library;

CREATE TABLE imageset (
    id           TEXT PRIMARY KEY NOT NULL,
    library_id   TEXT NOT NULL REFERENCES library (id) ON DELETE CASCADE,
    title        TEXT NOT NULL,
    summary      TEXT,
    language     TEXT,
    category     TEXT,
    release_date DATETIME,
    page_count   INTEGER NOT NULL DEFAULT 0,
    file_path    TEXT UNIQUE NOT NULL,
    file_size    INTEGER NOT NULL,
    mod_time     DATETIME NOT NULL,
    cover_page   INTEGER NOT NULL DEFAULT 0,
    artists      TEXT NOT NULL DEFAULT '[]',
    tags         TEXT NOT NULL DEFAULT '[]',
    parodies     TEXT NOT NULL DEFAULT '[]',
    circles      TEXT NOT NULL DEFAULT '[]',
    characters   TEXT NOT NULL DEFAULT '[]',
    urls         TEXT NOT NULL DEFAULT '[]',
    created_at   DATETIME NOT NULL DEFAULT (datetime('now')),
    updated_at   DATETIME NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX idx_imageset_library ON imageset (library_id);
CREATE INDEX idx_imageset_title ON imageset (title);

CREATE VIRTUAL TABLE imageset_fts USING fts5(
    imageset_id UNINDEXED,
    title,
    summary,
    artists,
    tags,
    parodies,
    circles,
    characters,
    category,
    tokenize = 'trigram'
);

CREATE TRIGGER imageset_fts_imageset_ai AFTER INSERT ON imageset BEGIN
    INSERT INTO imageset_fts (
        imageset_id, title, summary, artists, tags, parodies, circles, characters, category
    )
    VALUES (
        NEW.id, NEW.title, NEW.summary, NEW.artists, NEW.tags, NEW.parodies,
        NEW.circles, NEW.characters, NEW.category
    );
END;

CREATE TRIGGER imageset_fts_imageset_au AFTER UPDATE OF
    title, summary, artists, tags, parodies, circles, characters, category ON imageset BEGIN
    UPDATE imageset_fts SET
        title = NEW.title,
        summary = NEW.summary,
        artists = NEW.artists,
        tags = NEW.tags,
        parodies = NEW.parodies,
        circles = NEW.circles,
        characters = NEW.characters,
        category = NEW.category
    WHERE imageset_id = NEW.id;
END;

CREATE TRIGGER imageset_fts_imageset_ad AFTER DELETE ON imageset BEGIN
    DELETE FROM imageset_fts WHERE imageset_id = OLD.id;
END;

CREATE TABLE imageset_progress (
    imageset_id TEXT NOT NULL REFERENCES imageset (id) ON DELETE CASCADE,
    user_id     TEXT NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    page        INTEGER NOT NULL DEFAULT 0,
    completed   BOOLEAN NOT NULL DEFAULT FALSE,
    last_read   DATETIME NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (user_id, imageset_id)
);

CREATE TABLE imageset_favorite (
    imageset_id TEXT NOT NULL REFERENCES imageset (id) ON DELETE CASCADE,
    user_id     TEXT NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    favorited_at DATETIME NOT NULL,
    PRIMARY KEY (imageset_id, user_id)
);

CREATE TABLE imageset_rating (
    imageset_id TEXT NOT NULL REFERENCES imageset (id) ON DELETE CASCADE,
    user_id     TEXT NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    rating      INTEGER NOT NULL CHECK (rating BETWEEN 1 AND 5),
    rated_at    DATETIME NOT NULL,
    PRIMARY KEY (imageset_id, user_id)
);

CREATE TABLE imageset_favorite_page (
    imageset_id TEXT NOT NULL REFERENCES imageset (id) ON DELETE CASCADE,
    user_id     TEXT NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    page_index  INTEGER NOT NULL CHECK (page_index >= 0),
    favorited_at DATETIME NOT NULL,
    PRIMARY KEY (imageset_id, user_id, page_index)
);

CREATE TABLE reading_list_imageset (
    list_id     TEXT NOT NULL REFERENCES reading_list (id) ON DELETE CASCADE,
    imageset_id TEXT NOT NULL REFERENCES imageset (id) ON DELETE CASCADE,
    added_at    DATETIME NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (list_id, imageset_id)
);

CREATE INDEX idx_imageset_progress_user ON imageset_progress (user_id);
CREATE INDEX idx_imageset_favorite_user ON imageset_favorite (user_id);
CREATE INDEX idx_imageset_rating_user ON imageset_rating (user_id);
CREATE INDEX idx_imageset_favorite_page_user ON imageset_favorite_page (user_id);
CREATE INDEX idx_reading_list_imageset_imageset ON reading_list_imageset (imageset_id);

COMMIT;
PRAGMA foreign_keys = ON;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
PRAGMA foreign_keys = OFF;
BEGIN;

DROP TRIGGER IF EXISTS imageset_fts_imageset_ad;
DROP TRIGGER IF EXISTS imageset_fts_imageset_au;
DROP TRIGGER IF EXISTS imageset_fts_imageset_ai;
DROP TABLE IF EXISTS imageset_fts;
DROP INDEX IF EXISTS idx_reading_list_imageset_imageset;
DROP TABLE IF EXISTS reading_list_imageset;
DROP INDEX IF EXISTS idx_imageset_favorite_page_user;
DROP TABLE IF EXISTS imageset_favorite_page;
DROP INDEX IF EXISTS idx_imageset_rating_user;
DROP TABLE IF EXISTS imageset_rating;
DROP INDEX IF EXISTS idx_imageset_favorite_user;
DROP TABLE IF EXISTS imageset_favorite;
DROP INDEX IF EXISTS idx_imageset_progress_user;
DROP TABLE IF EXISTS imageset_progress;
DROP INDEX IF EXISTS idx_imageset_title;
DROP INDEX IF EXISTS idx_imageset_library;
DROP TABLE IF EXISTS imageset;

CREATE TABLE library_old (
    id                     TEXT PRIMARY KEY NOT NULL,
    name                   TEXT NOT NULL,
    path                   TEXT NOT NULL UNIQUE,
    type                   TEXT NOT NULL DEFAULT 'doujinshi'
                                  CHECK (type IN ('doujinshi', 'audio')),
    created_at             DATETIME NOT NULL DEFAULT (datetime('now')),
    updated_at             DATETIME NOT NULL DEFAULT (datetime('now')),
    scan_interval_minutes  INTEGER NOT NULL DEFAULT 0,
    watch_enabled          INTEGER NOT NULL DEFAULT 1,
    last_scanned_at        DATETIME,
    default_audio_folder   TEXT NOT NULL DEFAULT ''
);

INSERT INTO library_old (
    id, name, path, type, created_at, updated_at,
    scan_interval_minutes, watch_enabled, last_scanned_at, default_audio_folder
)
SELECT
    id, name, path,
    CASE WHEN type = 'imageset' THEN 'doujinshi' ELSE type END,
    created_at, updated_at,
    scan_interval_minutes, watch_enabled, last_scanned_at, default_audio_folder
FROM library;

DROP TABLE library;
ALTER TABLE library_old RENAME TO library;

COMMIT;
PRAGMA foreign_keys = ON;
-- +goose StatementEnd
