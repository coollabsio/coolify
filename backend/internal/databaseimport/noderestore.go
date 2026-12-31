package databaseimport

// StoragePath is storage_path("app/<parts>").
func StoragePath(parts ...string) string { return storage(parts...) }

// MakeFolder creates a directory below storage/app and gives it to the owner of the storage directory.
func MakeFolder(parts ...string) (string, error) { return makeFolder(parts...) }

// GiveToPHP gives a new file or directory to the owner of the storage directory.
func GiveToPHP(path string) { giveToPHP(path) }

// HasAllowedExtension tells whether a file name has one of the backup extensions of DatabaseBackupFileValidator.
func HasAllowedExtension(name string) bool { return extensionOf(name) != "" }

// FileRunsPrograms is DatabaseBackupFileValidator::fileContainsPostgresqlProgramExecution().
func FileRunsPrograms(path string) (bool, error) { return fileRunsPrograms(path) }
