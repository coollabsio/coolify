package redaction

import (
	"strings"
	"testing"

	"app/internal/remote"
)

func TestAValueWithAQuoteIsHiddenInCommands(t *testing.T) {
	for _, flags := range []variable{{}, {literal: true}, {multiline: true}} {
		v := variable{key: "K", value: "AAAA'secret", locked: true, literal: flags.literal, multiline: flags.multiline}
		values, err := (&Resource{Model: "Service"}).logValues(v)
		if err != nil {
			t.Fatal(err)
		}
		command := "nixpacks plan --env " + remote.Quote("K="+v.value)
		for _, text := range []string{command, "docker exec helper bash -c " + remote.Quote(command), "value is " + v.value} {
			if got := remote.Redact(text, nil, values); strings.Contains(got, "secret") {
				t.Errorf("%+v: %s", flags, got)
			}
		}
	}
}
