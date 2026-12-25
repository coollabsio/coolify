-- a failure undoes this file, as in PHP
-- no transaction
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_activity_type_uuid_created_at ON activity_log ((properties->>'type_uuid'), created_at DESC);
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_activity_properties_status ON activity_log ((properties->>'status'));
