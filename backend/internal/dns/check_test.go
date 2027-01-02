package dns

import (
	"slices"
	"testing"
)

func TestParseAnswersSurvivesHostileAnswers(t *testing.T) {
	question := "\x04host\x04test\x00\x00\x01\x00\x01"
	record := func(name, data string) string {
		return name + "\x00\x01\x00\x01\x00\x00\x00\x3c\x00" + string(rune(len(data))) + data
	}
	header := func(questions, answers byte) string {
		return "\x00\x01\x81\x80\x00" + string([]byte{questions}) + "\x00" + string([]byte{answers}) + "\x00\x00\x00\x00"
	}
	for name, c := range map[string]struct {
		raw  string
		want []string
	}{
		"address":              {header(1, 1) + question + record("\xc0\x0c", "\x0a\x00\x00\x01"), []string{"10.0.0.1"}},
		"pointer to itself":    {header(1, 1) + question + record("\xc0\x1b", "\x0a\x00\x00\x01"), []string{"10.0.0.1"}},
		"address of 3 bytes":   {header(1, 1) + question + record("\xc0\x0c", "\x0a\x00\x00"), nil},
		"cut inside a record":  {header(1, 2) + question + record("\xc0\x0c", "\x0a\x00\x00\x01") + "\xc0\x0c\x00\x01", []string{"10.0.0.1"}},
		"no record":            {header(1, 9) + question, nil},
		"reserved label":       {header(1, 1) + "\x80abc", nil},
		"name without an end":  {header(1, 1) + "\x3fabc", nil},
		"short header":         {"\x00\x01", nil},
		"more questions":       {header(9, 1) + question, nil},
		"name of only 1 bytes": {header(0, 1) + string(slices.Repeat([]byte("\x01a"), 400)), nil},
	} {
		var got []string
		for _, ip := range parseAnswers([]byte(c.raw), 1) {
			got = append(got, ip.String())
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
}
