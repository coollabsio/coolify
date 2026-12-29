package webshell

// Files are directories of the PHP application.
type Files struct{ Root, Storage, Public string }

// Directories are set before the first request.
var Directories Files
