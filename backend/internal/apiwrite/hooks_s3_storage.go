package apiwrite

import "app/internal/phpvalue"

func init() {
	RegisterHook("s3_storage", "saving", trimS3Keys)
}

// trimS3Keys removes whitespace that a user pasted with the keys.
func trimS3Keys(_ *Unit, rec *Record) error {
	const whitespace = " \t\n\r\x00\v"
	if rec.Raw("key") != nil {
		if err := rec.Set("key", phpvalue.Trim(rec.Text("key"))); err != nil {
			return err
		}
	}
	return rec.Set("secret", phpvalue.Trim(rec.Text("secret")))
}
