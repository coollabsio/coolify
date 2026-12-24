package webauth

import (
	"io"
	"log"
	"strings"
	"testing"
)

type channel chan string

func (c channel) Write(text []byte) (int, error) { c <- string(text); return len(text), nil }

func TestAPanicAfterTheAnswerDoesNotEndTheProgram(t *testing.T) {
	lines := make(channel, 1)
	log.SetOutput(lines)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	Background("send an email", func() { panic("lost") })
	if line := <-lines; !strings.Contains(line, "send an email: panic: lost") {
		t.Errorf("the log has %q", line)
	}
}
