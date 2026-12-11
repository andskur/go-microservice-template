-- Store user timestamps as timestamptz (absolute instants) instead of
-- timestamp without time zone. Existing values were written in UTC.
ALTER TABLE users
    ALTER COLUMN created_at TYPE timestamptz USING created_at AT TIME ZONE 'UTC',
    ALTER COLUMN updated_at TYPE timestamptz USING updated_at AT TIME ZONE 'UTC';
