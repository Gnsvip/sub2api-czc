-- Private, per-site content. Never include these rows in public settings.
CREATE TABLE IF NOT EXISTS personal_menu_items (
    id BIGSERIAL PRIMARY KEY,
    title VARCHAR(40) NOT NULL CHECK (btrim(title) <> ''),
    icon VARCHAR(24) NOT NULL,
    audience VARCHAR(16) NOT NULL CHECK (audience IN ('all', 'standard', 'svip')),
    mode VARCHAR(16) NOT NULL CHECK (mode IN ('page', 'popup', 'link')),
    sort_order INTEGER NOT NULL DEFAULT 0 CHECK (sort_order BETWEEN 0 AND 9999),
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    content TEXT NOT NULL DEFAULT '' CHECK (char_length(content) <= 30000),
    url VARCHAR(2048) NOT NULL DEFAULT '',
    copy_text VARCHAR(256) NOT NULL DEFAULT '',
    image_data TEXT NOT NULL DEFAULT '' CHECK (octet_length(image_data) <= 1398127),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (
        (mode = 'link' AND url <> '' AND content = '' AND copy_text = '' AND image_data = '')
        OR
        (mode IN ('page', 'popup') AND url = '' AND (content <> '' OR copy_text <> '' OR image_data <> ''))
    )
);
