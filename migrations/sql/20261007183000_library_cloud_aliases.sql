-- +goose Up
-- Maps logical library identity to optional local archive vs cloud (GCS fuse) paths.
-- Playback prefers local when both exist and are readable.
CREATE TABLE library_cloud_aliases (
    dedupe_key   text PRIMARY KEY,
    local_path   text,
    cloud_path   text,
    gcs_object   text,
    updated_at   timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX library_cloud_aliases_local_path_idx
    ON library_cloud_aliases (local_path)
    WHERE local_path IS NOT NULL;

CREATE INDEX library_cloud_aliases_cloud_path_idx
    ON library_cloud_aliases (cloud_path)
    WHERE cloud_path IS NOT NULL;

-- +goose Down
DROP TABLE IF EXISTS library_cloud_aliases;
