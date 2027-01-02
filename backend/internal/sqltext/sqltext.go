// Package sqltext has a type for the text of SQL statements, and the database handles that accept only this type. The compiler
// refuses a string variable as SQL, so a value of a request can only be an argument of a statement.
package sqltext

import (
	"regexp"
	"strconv"
	"strings"
)

// SQL is the text of a statement or a part of it. Go changes a constant into SQL automatically. internal/sqlcheck refuses
// a conversion of other text.
type SQL string

// Param is the placeholder of the argument with this number, which starts at 1.
func Param(n int) SQL { return SQL("$" + strconv.Itoa(n)) }

// Int is a number in the text of a statement, for example of a LIMIT.
func Int[N ~int | ~int64](n N) SQL { return SQL(strconv.FormatInt(int64(n), 10)) }

var name = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)

// Name is the name of a table or a column that comes from data, for example from the description of a model. Other text
// becomes one quoted name that does not exist, so the statement fails.
func Name(text string) SQL {
	if !name.MatchString(text) {
		return Ident(text)
	}
	return SQL(text)
}

// Ident is a name in quotes, for a column that can have the name of an SQL keyword.
func Ident(text string) SQL { return SQL(`"` + strings.ReplaceAll(text, `"`, `""`) + `"`) }

// Quote is a text value inside a statement. Prefer an argument: it is for a list of statements that share their arguments.
func Quote(text string) SQL { return SQL("'" + strings.ReplaceAll(text, "'", "''") + "'") }

// Join is strings.Join.
func Join(parts []SQL, separator SQL) SQL {
	var out strings.Builder
	for i, part := range parts {
		if i > 0 {
			out.WriteString(string(separator))
		}
		out.WriteString(string(part))
	}
	return SQL(out.String())
}

// Replace is strings.ReplaceAll, for a text with a placeholder of its own.
func Replace(text, old, new SQL) SQL {
	return SQL(strings.ReplaceAll(string(text), string(old), string(new)))
}

// Fields is strings.Fields, for a long list of columns.
func Fields(text SQL) []SQL {
	var out []SQL
	for field := range strings.FieldsSeq(string(text)) {
		out = append(out, SQL(field))
	}
	return out
}
