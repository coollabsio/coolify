package operator

import (
	"context"
	"strings"
	"testing"
)

func TestParseInput(t *testing.T) {
	const signature = "{email : The address} {other?} {--days=60 : Days} {--from=} {--force}"
	for _, test := range []struct {
		args, email, other, days, from string
		force                          bool
		err                            string
	}{
		{args: "a@example.com", email: "a@example.com", days: "60"},
		{args: "--force a b --days=5 --from x", email: "a", other: "b", days: "5", from: "x", force: true},
		{args: "a --from --force", email: "a", days: "60", force: true},
		{args: "a -n --no-ansi -q", email: "a", days: "60"},
		{args: "-- --force", email: "--force", days: "60"},
		{args: "", err: `missing: "email"`},
		{args: "a b c", err: "too many arguments"},
		{args: "a --nothing", err: `"--nothing" option does not exist`},
		{args: "a -x", err: `"-x" option does not exist`},
		{args: "a --force=1", err: "does not accept a value"},
	} {
		in, err := parseInput(signature, strings.Fields(test.args))
		if test.err != "" {
			if err == nil || !strings.Contains(err.Error(), test.err) {
				t.Errorf("%q gives the error %v, want %q", test.args, err, test.err)
			}
			continue
		}
		if err != nil || in.Text("email") != test.email || in.Text("other") != test.other || in.Text("days") != test.days || in.Text("from") != test.from || in.Flag("force") != test.force {
			t.Errorf("%q gives %v, %v", test.args, in, err)
		}
	}
}

func TestQuestions(t *testing.T) {
	console := func(answers string) (*Console, *strings.Builder) {
		out := &strings.Builder{}
		return &Console{Context: context.Background(), In: strings.NewReader(answers), Out: out}, out
	}
	c, out := console("9\nb\n")
	if key, err := c.Select("Which?", []Choice{{"1", "a"}, {"2", "b"}}); key != "2" || err != nil || !strings.Contains(out.String(), `"9" is invalid`) {
		t.Errorf("Select gives %q, %v and prints %q", key, err, out)
	}
	c, _ = console("\nno\ny\n")
	for _, want := range []bool{true, false, true} {
		if yes, err := c.Confirm("Continue?", true); yes != want || err != nil {
			t.Errorf("Confirm gives %v, %v, want %v", yes, err, want)
		}
	}
	if _, err := c.Confirm("Continue?", true); err == nil {
		t.Error("Confirm takes the end of the input as consent")
	}
	if _, err := c.Password("New password"); err == nil {
		t.Error("Password takes the end of the input as an empty password")
	}
}
