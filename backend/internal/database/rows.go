package database

import (
	"context"
	"database/sql/driver"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
)

type column struct{ name, kind string }

// columns are the tables of the file. The translation needs them for a whole row as JSON, and for the type of a JSON value.
type columns struct {
	tables map[string][]column
	kinds  map[string]string // The kind of each column name that has the same kind in all tables.
}

func (c *columns) add(table string, one column) {
	c.tables[table] = append(c.tables[table], one)
	if kind, ok := c.kinds[one.name]; ok && kind != one.kind {
		one.kind = ""
	}
	c.kinds[one.name] = one.kind
}

// texts are the translated statements of one file, until its tables change.
type texts struct {
	mu      sync.Mutex
	columns *columns
	known   sync.Map // text to outcome
}

func (t *texts) forget() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.columns = nil
	t.known.Clear()
}

// load reads the tables with the connection that needs them first.
func (t *texts) load(ctx context.Context, from remote) (*columns, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.columns != nil {
		return t.columns, nil
	}
	rows, err := from.QueryContext(ctx, `SELECT m.name, p.name, p.type FROM sqlite_master m JOIN pragma_table_info(m.name) p WHERE m.type = 'table' ORDER BY m.name, p.cid`, nil)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := &columns{map[string][]column{}, map[string]string{}}
	for row := make([]driver.Value, 3); ; {
		if err := rows.Next(row); errors.Is(err, io.EOF) {
			t.columns = found
			return found, nil
		} else if err != nil {
			return nil, err
		}
		kind, _, _ := strings.Cut(strings.ToUpper(str(row[2])), "(")
		found.add(str(row[0]), column{str(row[1]), kind})
	}
}

// field is a column of a row that becomes JSON.
type field struct {
	name  string
	value []token
	kind  string
}

// inline replaces JOIN LATERAL (SELECT a, b) v, which has no FROM, by its columns.
func (t *translation) inline() error {
	for i := 0; i < len(t.list); i++ {
		if !t.at(i).is("lateral") || !t.at(i-1).is("join") || !t.at(i+1).op("(") || !t.at(i+2).is("select") {
			continue
		}
		end := t.closing(i + 1)
		if t.find(i+3, end, "from") >= 0 {
			continue
		}
		fields, err := t.fields(i+2, end)
		if err != nil {
			return err
		}
		next := end + 1
		if t.at(next).is("as") {
			next++
		}
		alias, start := t.at(next).lower, i-1
		if t.at(start-1).is("cross", "left", "inner") {
			start--
		}
		if next++; t.at(next).is("on") && t.at(next+1).is("true") {
			next += 2
		}
		t.replace(start, next, nil)
		for j := 0; j < len(t.list); j++ {
			if t.at(j).lower != alias || t.at(j-1).op(".") {
				continue
			}
			if t.at(j + 1).op(".") {
				at := slices.IndexFunc(fields, func(f field) bool { return f.name == unquoted(t.at(j+2)) })
				if at < 0 {
					return errors.New("unknown column " + t.at(j+2).text)
				}
				with := slices.Concat([]token{sign("(")}, fields[at].value, []token{sign(")")})
				with[0].spaced = t.at(j).spaced
				t.replace(j, j+3, with)
				j += len(with) - 1
			} else if t.at(j-1).op("(") && t.at(j-2).is("row_to_json", "to_json", "to_jsonb") {
				with := object(fields)
				t.replace(j-2, j+2, with)
				j += len(with) - 3
			}
		}
		i = -1 // The columns can have such a join too.
	}
	return nil
}

// wholeRows writes row_to_json(v) with the names of the columns of v, and gives values in JSON their types.
func (t *translation) wholeRows() error {
	for i := 0; i < len(t.list); i++ {
		if !t.at(i+1).op("(") || t.at(i-1).op(".") {
			continue
		}
		switch end := t.closing(i + 1); {
		case t.at(i).is("row_to_json", "to_json", "to_jsonb", "json_agg", "jsonb_agg"):
			arguments := i + 2
			if t.at(arguments).kind == word && (arguments+1 == end || t.at(arguments+1).is("order")) {
				fields, err := t.source(i, t.at(arguments).lower)
				if err != nil {
					return err
				}
				if fields != nil {
					start, stop := i, end+1
					if t.at(i).is("json_agg", "jsonb_agg") {
						start, stop = arguments, arguments+1
					}
					t.replace(start, stop, object(fields))
					continue
				}
			}
			if t.at(i).is("row_to_json") {
				return errors.New("unknown row in row_to_json")
			}
			stop := end
			if order := t.find(arguments, end, "order"); order >= 0 {
				stop = order
			}
			t.replace(arguments, stop, t.typed(i, t.list[arguments:stop]))
			if t.at(i).is("to_json") {
				t.list[i] = token{kind: word, text: "pg_to_json", lower: "pg_to_json", spaced: t.at(i).spaced}
			}
		case t.at(i).is("json_build_object", "jsonb_build_object", "json_build_array", "jsonb_build_array"):
			var out []token
			for n, argument := range t.split(i+2, end) {
				if n > 0 {
					out = append(out, sign(","))
				}
				out = append(out, t.typed(i, argument)...)
			}
			t.replace(i+2, end, out)
		}
	}
	return nil
}

func object(fields []field) []token {
	out := []token{name("json_object"), sign("(")}
	for i, f := range fields {
		if i > 0 {
			out = append(out, sign(","))
		}
		out = append(out, token{kind: literalText, text: "'" + strings.ReplaceAll(f.name, "'", "''") + "'"}, sign(","))
		out = append(out, asJSON(f.value, f.kind)...)
	}
	return append(out, sign(")"))
}

// asJSON gives a value the type that it has in the JSON of PostgreSQL.
func asJSON(value []token, kind string) []token {
	if kind != "" && len(value) > 0 {
		value = slices.Clone(value)
		value[0].spaced = true
	}
	switch kind {
	case "BOOLEAN":
		return call("json", slices.Concat([]token{name("CASE")}, value, []token{name("WHEN"), {kind: number, text: "1", spaced: true}, name("THEN"), {kind: literalText, text: "'true'", spaced: true},
			name("WHEN"), {kind: number, text: "0", spaced: true}, name("THEN"), {kind: literalText, text: "'false'", spaced: true}, name("END")}))
	case "JSON TEXT":
		return call("json", value)
	case "NUMERIC":
		return call("pg_number", value)
	case "TIMESTAMP":
		return call("replace", value, []token{{kind: literalText, text: "' '"}}, []token{{kind: literalText, text: "'T'"}})
	}
	return value
}

func (t *translation) typed(at int, value []token) []token {
	value = slices.Clone(value)
	return asJSON(value, t.kindOf(at, value))
}

func unquoted(w token) string {
	if w.kind == quoted {
		return strings.ReplaceAll(strings.Trim(w.text, `"`), `""`, `"`)
	}
	return w.lower
}

// kindOf is the kind of a value in the statement at this place, or empty for a text or a number.
func (t *translation) kindOf(at int, value []token) string {
	in := translation{list: value, columns: t.columns}
	for len(value) > 2 && value[0].op("(") && in.closing(0) == len(value)-1 {
		if value[1].is("select") {
			if fields, err := in.fields(1, len(value)-1); err == nil && len(fields) == 1 {
				return fields[0].kind
			}
			return ""
		}
		value = value[1 : len(value)-1]
		in.list = value
	}
	last := len(value) - 1
	switch {
	case last < 0:
		return ""
	case last == 0 && value[0].is("true", "false"):
		return "BOOLEAN"
	case last == 0 && (value[0].kind == word || value[0].kind == quoted):
		return t.columns.kinds[unquoted(value[0])]
	case last == 0:
		return ""
	case last == 2 && value[1].op("."):
		column := unquoted(value[2])
		if fields, err := t.source(at, value[0].lower); err == nil {
			for _, f := range fields {
				if f.name == column {
					return f.kind
				}
			}
		}
		return t.columns.kinds[column]
	case value[0].is("case"):
		for i := 1; i < last; i++ {
			if value[i].is("then", "else") {
				end := i + 1
				for depth := 0; end < last && (depth > 0 || !value[end].is("when", "else")); end++ {
					if value[end].is("case") {
						depth++
					} else if value[end].is("end") {
						depth--
					}
				}
				if kind := t.kindOf(at, value[i+1:end]); kind != "" {
					return kind
				}
				i = end - 1
			}
		}
		return ""
	}
	var top []int // The places outside of brackets and CASE.
	for i := 0; i <= last; i++ {
		top = append(top, i)
		if value[i].op("(", "[") {
			i = in.closing(i)
		} else if value[i].is("case") {
			i = in.after(i) - 1
		}
	}
	for _, i := range top {
		if value[i].op("=", "<>", "!=", "<", ">", "<=", ">=", "@>") || value[i].is("and", "or", "not", "is", "in", "like", "ilike", "exists", "between") {
			return "BOOLEAN"
		}
	}
	if value[last-1].op("::") {
		switch {
		case value[last].is("json", "jsonb"):
			return "JSON TEXT"
		case value[last].is("bool", "boolean"):
			return "BOOLEAN"
		case value[last].is("timestamp"):
			return "TIMESTAMP"
		case value[last].is("float8", "numeric", "real", "double"):
			return "NUMERIC"
		}
		return ""
	}
	for _, i := range slices.Backward(top) {
		if i < last && value[i].op("-") && value[i+1].kind == literalText {
			return "JSON TEXT"
		} else if value[i].op("->", "#>", "||", "->>", "#>>") {
			if value[i].op("->", "#>") || value[i].op("||") && (t.kindOf(at, value[:i]) == "JSON TEXT" || t.kindOf(at, value[i+1:]) == "JSON TEXT") {
				return "JSON TEXT"
			}
			return ""
		}
	}
	if value[1].op("(") && in.closing(1) == last {
		switch {
		case value[0].is("bool_or", "bool_and"):
			return "BOOLEAN"
		case value[0].is("coalesce", "nullif", "max", "min"):
			for _, argument := range in.split(2, last) {
				if kind := t.kindOf(at, argument); kind != "" {
					return kind
				}
			}
		case strings.HasPrefix(value[0].lower, "json") && !strings.HasSuffix(value[0].lower, "_length") && !strings.HasSuffix(value[0].lower, "typeof"), value[0].is("row_to_json", "to_json", "to_jsonb"):
			return "JSON TEXT"
		}
	}
	return ""
}

// find is the first place of a word outside of brackets, or -1.
func (t *translation) find(start, end int, words ...string) int {
	for i := start; i < end; i++ {
		if t.at(i).op("(", "[") {
			i = t.closing(i)
		} else if t.at(i).is(words...) && !t.at(i-1).op(".") {
			return i
		}
	}
	return -1
}

// split returns the parts between the commas outside of brackets.
func (t *translation) split(start, end int) [][]token {
	var out [][]token
	from := start
	for i := start; i < end; i++ {
		if t.at(i).op("(", "[") {
			i = t.closing(i)
		} else if t.at(i).op(",") {
			out, from = append(out, slices.Clone(t.list[from:i])), i+1
		}
	}
	return append(out, slices.Clone(t.list[from:end]))
}

// source returns the columns of a table or a query with this alias, seen from the place at. It is nil without such an alias.
func (t *translation) source(at int, alias string) ([]field, error) {
	for at >= 0 {
		start, depth := at, 0
		for ; start >= 0; start-- {
			if t.at(start).op(")", "]") {
				depth++
			} else if t.at(start).op("(", "[") {
				if depth--; depth < 0 {
					break
				}
			}
		}
		end := len(t.list)
		if start >= 0 {
			end = t.closing(start)
		}
		first := start + 1
		for from := first; ; { // Only this part of a UNION.
			union := t.find(from, end, "union", "except", "intersect")
			if union > at {
				end = union
			}
			if union < 0 || union > at {
				break
			}
			first, from = union+1, union+1
		}
		if fields, err := t.sourceIn(first, end, alias); fields != nil || err != nil {
			return fields, err
		}
		at = start - 1
	}
	return nil, nil
}

func (t *translation) sourceIn(start, end int, alias string) ([]field, error) {
	for i := start; i < end; i++ {
		if t.at(i).op("(", "[") {
			i = t.closing(i)
			continue
		}
		if t.at(i).kind != word || t.at(i).lower != alias || t.at(i-1).op(".") || t.at(i+1).op(".", "(") {
			continue
		}
		before := i - 1
		if t.at(before).is("as") {
			before--
		}
		prefix := make([]token, 2)
		prefix[0], prefix[1] = t.at(i), sign(".")
		prefix[0].spaced = true
		switch {
		case t.at(before).op(")") && before > start:
			open := t.opening(before)
			if t.at(open + 1).is("select") {
				return t.outer(open+1, before, prefix)
			}
		case t.at(before).kind == word && t.at(before-1).is("from", "join", "update", "into"):
			return t.table(t.at(before).lower, prefix)
		case t.at(before).is("from", "join"):
			return t.table(alias, prefix)
		}
	}
	return nil, nil
}

// table returns the columns of a table, or of a query in WITH.
func (t *translation) table(table string, prefix []token) ([]field, error) {
	for i := range t.list {
		if t.at(i).is(table) && t.at(i+1).is("as") && t.at(i+2).op("(") && t.at(i+3).is("select") {
			return t.outer(i+3, t.closing(i+2), prefix)
		}
	}
	list := t.columns.tables[table]
	if list == nil {
		return nil, errors.New("unknown table " + table)
	}
	out := make([]field, len(list))
	for i, c := range list {
		out[i] = field{c.name, append(slices.Clone(prefix), token{kind: quoted, text: `"` + c.name + `"`}), c.kind}
	}
	return out, nil
}

// outer returns the columns of the query from start to end, as the query around it sees them.
func (t *translation) outer(start, end int, prefix []token) ([]field, error) {
	fields, err := t.fields(start, end)
	for i := range fields {
		fields[i].value = append(slices.Clone(prefix), token{kind: quoted, text: `"` + fields[i].name + `"`})
	}
	return fields, err
}

// fields returns the columns of the query from start to end.
func (t *translation) fields(start, end int) ([]field, error) {
	if stop := t.find(start+1, end, "from", "union", "where"); stop >= 0 {
		end = stop
	}
	var out []field
	for _, value := range t.split(start+1, end) {
		last := len(value) - 1
		if last < 0 {
			return nil, errors.New("a query without columns")
		}
		if value[last].op("*") {
			if last != 2 {
				return nil, errors.New("only alias.* is supported in a row as JSON")
			}
			all, err := t.source(end, value[0].lower)
			if err != nil {
				return nil, err
			}
			out = append(out, all...)
			continue
		}
		f := field{name: unquoted(value[last]), value: value}
		if last > 1 && value[last-1].is("as") {
			f.value = value[:last-1]
		} else if last > 1 && value[last-1].op("::") {
			f.name = unquoted(value[last-2])
		} else if value[last].op(")") {
			f.name = value[0].lower
		}
		f.kind = t.kindOf(end, f.value)
		out = append(out, f)
	}
	return out, nil
}
