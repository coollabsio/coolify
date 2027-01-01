package databaseimport

import (
	"errors"
	"fmt"
	"testing"

	"app/internal/backupstorage"
)

func TestHelperFailureOnlyShowsTheUnreachableStorageAddress(t *testing.T) {
	unreachable := &backupstorage.S3Unreachable{Host: "storage.example.com", Port: 9000}
	const fallback = "Unable to start the S3 restore helper."
	const want = "The server cannot connect to the S3 storage at storage.example.com:9000. Check the network and the firewall between them."
	for err, expected := range map[error]string{
		fmt.Errorf("sensitive context: %w", unreachable): want,
		errors.New("mc: invalid credentials"):            fallback,
	} {
		if got := helperFailureMessage(err, fallback); got != expected {
			t.Errorf("got %q, want %q", got, expected)
		}
	}
}
