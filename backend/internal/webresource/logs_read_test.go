package webresource

import "testing"

func TestAMergedStreamKeepsOnlyWhatTheAnswerShows(t *testing.T) {
	var rows logRows
	var left bool
	for _, label := range []string{"b", "a", "c"} {
		for _, stamp := range []string{"3", "1", "2"} {
			rows = append(rows, logRow{stamp, label, label + stamp + "345678"})
		}
		if rows, left = rows.first(30); label != "b" && !left {
			t.Error("the stream is longer than the answer")
		}
		if len(rows) > 4 {
			t.Errorf("%d rows of 9 bytes stay for an answer of 30 bytes", len(rows))
		}
	}
	got := ""
	for _, row := range rows {
		got += row.text[:2] + " "
	}
	if want := "a1 b1 c1 a2 "; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
