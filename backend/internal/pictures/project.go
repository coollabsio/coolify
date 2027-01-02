package pictures

import (
	"errors"
	"regexp"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/models"
)

var pathSegment = regexp.MustCompile(`\A[a-zA-Z0-9_-]+\z`)

func storageID(project *models.Project) any {
	if project.IconS3StorageID == nil {
		return nil
	}
	return *project.IconS3StorageID
}

// ProjectIcon is projectContents(). It is nil when the project has no icon, or when the file does not exist.
func ProjectIcon(u *apiwrite.Unit, project *models.Project) ([]byte, error) {
	path := phpvalue.OrEmpty(project.IconPath)
	if path == "" {
		return nil, nil
	}
	d, err := open(u, phpvalue.OrEmpty(project.IconStorageType), storageID(project))
	if err != nil {
		return nil, err
	}
	return d.get(path)
}

// StoreProjectIcon is storeProjectContents(): it saves an icon that is already a compressed JPEG.
func StoreProjectIcon(u *apiwrite.Unit, project *models.Project, contents []byte) error {
	target, kind, storage, err := current(u)
	if err != nil {
		return err
	}
	// The uuid is a path segment, so it must not leave the project-icons directory.
	if !pathSegment.MatchString(project.UUID) {
		return errors.New("Unable to store the project icon: the project UUID is not valid.")
	}
	path := "project-icons/" + project.UUID + "/icon.jpg"
	if err := target.put(path, contents); err != nil {
		return errors.New("Unable to store the project icon.")
	}
	oldKind, oldStorage, oldPath := phpvalue.OrEmpty(project.IconStorageType), storageID(project), phpvalue.OrEmpty(project.IconPath)
	if err := models.Update(u.Ctx, project, apiwrite.M("icon_path", path, "icon_storage_type", kind, "icon_s3_storage_id", storage)); err != nil {
		return err
	}
	return removeOld(u, oldKind, oldStorage, oldPath, kind, storage)
}
