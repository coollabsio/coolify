package databaseimport

// Move moves an uploaded file into the storage directory and gives it to the owner of the PHP processes. The file can be on
// another file system.
func Move(file, target string) error { return move(file, target) }
