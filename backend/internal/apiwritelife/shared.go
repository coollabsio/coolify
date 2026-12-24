package apiwritelife

import "app/internal/apiwrite"

// ImagesOf is GetRollbackImages. current is nil or the tag that runs. Each image is a map with tag, created_at, is_current and source.
func ImagesOf(u *apiwrite.Unit, app *apiwrite.Record) (current any, images []any, err error) {
	return rollbackImages(u, app)
}

// AllowsRollbackTo is GetRollbackImages::allowsRollbackTo().
func AllowsRollbackTo(u *apiwrite.Unit, app *apiwrite.Record, tag string) (bool, error) {
	return allowsRollback(u, app, tag)
}
