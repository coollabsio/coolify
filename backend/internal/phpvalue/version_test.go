package phpvalue

import "testing"

func TestCompareVersionsByNumber(t *testing.T) {
	if CompareVersions("0.9.9", "0.10.0") >= 0 || CompareVersions("0.10.0", "0.9.9") <= 0 || CompareVersions("1.2.3", "1.2.3") != 0 {
		t.Error("versions are not compared by number")
	}
}
