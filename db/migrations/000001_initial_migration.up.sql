-- update trigger function
-- Note: the schema_migrations table is owned by golang-migrate itself and must
-- not be created or dropped by migrations.
CREATE OR REPLACE FUNCTION update_updated_at_column()
  RETURNS TRIGGER AS $$
BEGIN
  NEW.updated_at = now();
  RETURN NEW;
END;
$$ LANGUAGE 'plpgsql';
