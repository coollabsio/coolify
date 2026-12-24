package compose

// DatabaseTypeOfImage is ServiceDatabase::databaseTypeOfImage().
func DatabaseTypeOfImage(image string) string { return "standalone-" + databaseType(image) }
