package migrations

import "context"

func encryptExistingPrivateKeys(ctx context.Context) error {
	r := newRun(ctx)
	return r.change("private_keys", "private_key", "", func(key row) changes {
		return changes{"private_key": r.encrypt(key.text("private_key"))}
	})
}
