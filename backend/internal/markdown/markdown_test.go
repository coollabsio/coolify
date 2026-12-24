package markdown

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Pieces that have a meaning in Markdown, and text of real emails.
var pieces = []string{
	"a", "foo bar", "é", "日本", " ", "  ", "    ", "\t", "\n", "\n\n", "\n", "\r\n", "- ", "* ", "+ ", "1. ", "2) ", "10. ", "> ", ">", "# ", "## ", " ##", "###",
	"---", "***", "===", "- - -", "```", "~~~", "`", "``", "\\", "\\*", "\\`", "\\\n", "*", "**", "***", "_", "__", "[", "]", "![", "(", ")", "](", "](/url)", "](/url \"title\")",
	"[a]", "[a]: /ref", "[a]: <b c> 'x'", "[foo bar]: /x (t\nu)", "[é]", "[É]: /e", "<", ">", "<b>", "</b>", "<div>", "</div>", "<!-- c -->", "<!--", "-->", "<br/>", "<a href=\"x\">", "<?php ?>", "<!X>",
	"<https://a.test/?q=1&b=ü>", "<me@a.test>", "javascript:x", "](javascript:x)", "](data:image/png;x)", "](file:/x)", "&amp;", "&lt;", "&quot;", "&copy;", "&notit;", "&#39;", "&#039;", "&#x41;", "&#0;", "&nbsp;", "&x;",
	"|", " | ", "|---|", "| :-- | --: | :-: |", "a | b", "\\|", "--|--", ":", ".", ",", "%20", "%", "\"", "'", "script", "<script>", "</script>", "<pre>", "</pre>", "language-x", "\x00", "\f",
	"Reason: exit 1", "docker: Error response from daemon: conflict", "2026-03-04 05:06:07 [INFO] step 1/3", "#1 [internal] load", " => [2/3] RUN x", "$ make -j4",
}

var texts = []string{
	"", "\n", "Hello\n\nThis *is* `x`", "> a\nb\n\n> c", "- a\n- b\n\n  c\n- d", "1. a\n2. b\n   - c\n   - d", "| a | b |\n|---|:-:|\n| 1 | `x\\|y` |\n| 2 |\n\nend",
	"text\n| a | b |\n|---|---|\n| 1 | 2 | 3 |\nlazy", "[Contact Support](https://coolify.io/docs/contact)", "---", "```sh\nls &amp; <b>\n```\nafter", "    code\n\n      more\n\nend",
	"[a]: /url 'title'\n[b]:\n/url2\n\"multi\nline\"\n\n[a] [x][b] [B]", "***a** b*", "**a*b**c*", "*a _b* c_", "a  \nb\\\nc", "<div>\n*x*\n\n*y*\n</div>", "- [a]: /x\n- b", "> - a\n>\n> - b",
	"#### What's `new` & <b>É</b> @home_x\n\n#### \n\n```bash {1}\n+ a\n```",
}

func random(r *rand.Rand) string {
	var out strings.Builder
	for range 1 + r.IntN(24) {
		out.WriteString(pieces[r.IntN(len(pieces))])
		if r.IntN(5) == 0 {
			out.WriteByte('\n')
		}
	}
	return out.String()
}

func TestRenderIsTheSameAsInLaravel(t *testing.T) { compare(t, "mail", Render) }

func TestRenderPageIsTheSameAsInLaravel(t *testing.T) { compare(t, "page", RenderPage) }

func compare(t *testing.T, renderer string, render func(string) string) {
	if _, err := os.Stat("../../../vendor/autoload.php"); os.IsNotExist(err) {
		t.Skip("requires Composer dependencies")
	}
	seed, count := uint64(1), 4000
	if raw := os.Getenv("MARKDOWN_SEED"); raw != "" {
		seed, _ = strconv.ParseUint(raw, 10, 64)
		count = 40000
	}
	r := rand.New(rand.NewPCG(seed, 1))
	cases := slices.Clone(texts)
	for range count {
		cases = append(cases, random(r))
	}
	input, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("php", "-d", "memory_limit=1G", "testdata/render.php", renderer)
	command.Stdin, command.Stderr = bytes.NewReader(input), os.Stderr
	output, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	if err := json.Unmarshal(output, &want); err != nil || len(want) != len(cases) {
		t.Fatal(err, len(want))
	}
	failed := 0
	for i, text := range cases {
		if got := render(text); got != want[i] {
			if failed++; failed <= 5 {
				t.Errorf("%q\n got %q\nwant %q", text, got, want[i])
			}
		}
	}
	if failed > 0 {
		t.Errorf("%d of %d texts differ", failed, len(cases))
	}
}
