-- a failure undoes this file, as in PHP
ALTER TABLE activity_log ALTER COLUMN properties TYPE jsonb USING properties::jsonb;
CREATE INDEX idx_activity_type_uuid ON activity_log USING GIN (properties jsonb_path_ops);
