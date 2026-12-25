-- +goose Up
CREATE TABLE samples_5m (
    series_id INTEGER NOT NULL REFERENCES series(id) ON DELETE CASCADE,
    bucket INTEGER NOT NULL,
    sum_val REAL NOT NULL,
    count_val INTEGER NOT NULL,
    min_val REAL NOT NULL,
    max_val REAL NOT NULL,
    PRIMARY KEY (series_id, bucket)
) WITHOUT ROWID;

CREATE TABLE samples_1h (
    series_id INTEGER NOT NULL REFERENCES series(id) ON DELETE CASCADE,
    bucket INTEGER NOT NULL,
    sum_val REAL NOT NULL,
    count_val INTEGER NOT NULL,
    min_val REAL NOT NULL,
    max_val REAL NOT NULL,
    PRIMARY KEY (series_id, bucket)
) WITHOUT ROWID;

INSERT INTO samples_5m(series_id, bucket, sum_val, count_val, min_val, max_val)
SELECT series_id, (timestamp / 300) * 300, SUM(value), COUNT(*), MIN(value), MAX(value)
FROM samples
GROUP BY series_id, (timestamp / 300) * 300;

INSERT INTO samples_1h(series_id, bucket, sum_val, count_val, min_val, max_val)
SELECT series_id, (bucket / 3600) * 3600, SUM(sum_val), SUM(count_val), MIN(min_val), MAX(max_val)
FROM samples_5m
GROUP BY series_id, (bucket / 3600) * 3600;

DROP INDEX IF EXISTS idx_samples_timestamp;

-- +goose Down
CREATE INDEX IF NOT EXISTS idx_samples_timestamp ON samples(timestamp);
DROP TABLE IF EXISTS samples_1h;
DROP TABLE IF EXISTS samples_5m;
