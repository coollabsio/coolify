package apibackups

import "testing"

func TestVolumeMessagesSuppressAmbiguousValues(t *testing.T) {
	const suppressed = "[LOG SUPPRESSED: REDACTION FAILED]"
	for _, tc := range []struct{ input, want string }{
		{"Upload completed.", "Upload completed."},
		{"upload failed password=fixture", "upload failed password=<REDACTED>"},
		{"user=sample, key=fixture", "user=<REDACTED>, key=<REDACTED>"},
		{"token=\"two words\"", suppressed},
		{"Bearer sample", suppressed},
		{"-----BEGIN PRIVATE KEY-----", suppressed},
		{"user@example.test", suppressed},
	} {
		if got := maskVolumeMessage(tc.input); got != tc.want {
			t.Errorf("maskVolumeMessage(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}
