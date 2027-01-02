package notify

// StorageError is emails.s3-connection-error: Coolify cannot connect to a backup storage.
func StorageError(name, url, reason string) Mail {
	return Mail{
		Subject: "Coolify: Backup Storage Connection Error",
		HTML:    layout("Connection could not be established with one of your backup storages (" + e(name) + "). Please fix it [here](" + e(url) + ").\n\n" + e(reason)),
	}
}
