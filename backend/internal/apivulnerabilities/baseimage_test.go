package apivulnerabilities

import "testing"

// The images are those of DockerfileBaseImage::finalStage().
func TestBaseImageOfTheFinalStage(t *testing.T) {
	for _, c := range []struct{ dockerfile, target, want string }{
		{"FROM node:20 AS build\nRUN x\nFROM nginx:1.27\nCOPY --from=build a b", "", "nginx:1.27"},
		{"FROM node:20 AS build\nRUN x\nFROM nginx:1.27\nCOPY --from=build a b", "build", "node:20"},
		{"FROM a AS final\nFROM b AS last", "FINAL", "a"},
		{"FROM node:20", "missing", ""},
		{"FROM --platform=linux/amd64 node:20 as X\nFROM x", "", "node:20"},
		{"FROM \\\n  node:20 \\\n# comment\n  AS b\nFROM b", "", "node:20"},
		{"# escape=`\nFROM `\n node:21", "", "node:21"},
		{"FROM a\nRUN <<EOF\nFROM b\nEOF", "", "a"},
		{"ARG V=20\nFROM node:${V}", "", ""},
		{"FROM scratch", "", ""},
		{"FROM a\r\nFROM b\r\n", "", "b"},
	} {
		if got := BaseImage(c.dockerfile, c.target); got != c.want {
			t.Errorf("BaseImage(%q, %q) = %q, want %q", c.dockerfile, c.target, got, c.want)
		}
	}
}
