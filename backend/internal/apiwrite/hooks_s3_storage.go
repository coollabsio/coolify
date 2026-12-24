package apiwrite

import "strings"

func init() {
	RegisterHook("s3_storage", "saving", trimS3Keys)
}

// trimS3Keys removes whitespace that a user pasted with the keys.
func trimS3Keys(_ *Unit, rec *Record) error {
	const whitespace = " \t\n\r\x00\v"
	if rec.Raw("key") != nil {
		if err := rec.Set("key", strings.Trim(rec.Text("key"), whitespace)); err != nil {
			return err
		}
	}
	return rec.Set("secret", strings.Trim(rec.Text("secret"), whitespace))
}
