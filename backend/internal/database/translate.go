package database

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
)

// statement is a statement in the words of SQLite.
type statement struct {
	text string
	// writes is true when the statement changes rows or locks them.
	writes bool
	// changesTables is true when the translated texts are old after it.
	changesTables bool
}

type outcome struct {
	statement *statement
	err       error
}

// translated keeps each result, because the program has a limited number of texts.
func (t *texts) translated(ctx context.Context, text string, from remote) (*statement, error) {
	if found, ok := t.known.Load(text); ok {
		return found.(outcome).statement, found.(outcome).err
	}
	columns, err := t.load(ctx, from)
	if err != nil {
		return nil, err
	}
	s, err := translate(text, columns)
	if err != nil {
		err = fmt.Errorf("SQLite cannot run this statement: %w in: %s", err, text)
		log.Print("database: ", err)
	}
	t.known.Store(text, outcome{s, err})
	return s, err
}

type tokenKind int

const (
	word tokenKind = iota // A name or a keyword.
	quoted
	literalText
	number
	parameter
	operator
)

type token struct {
	kind   tokenKind
	text   string
	lower  string // The text of a word in lower case.
	spaced bool   // White space comes before it.
}

func (t token) is(words ...string) bool { return t.kind == word && slices.Contains(words, t.lower) }

func (t token) op(texts ...string) bool { return t.kind == operator && slices.Contains(texts, t.text) }

var operators = []string{"!~*", "->>", "#>>", "::", "->", "#>", "@>", "<@", "||", "<>", "!=", "<=", ">=", "=>", "~*", "!~"}

func tokens(text string) ([]token, error) {
	var out []token
	spaced := false
	for i := 0; i < len(text); {
		start, c := i, text[i]
		add := func(kind tokenKind, end int) {
			t := token{kind: kind, text: text[start:end], spaced: spaced}
			if kind == word {
				t.lower = strings.ToLower(t.text)
			}
			out, i, spaced = append(out, t), end, false
		}
		until := func(quote byte) int {
			for j := i + 1; j < len(text); j++ {
				if text[j] == quote {
					if j+1 < len(text) && text[j+1] == quote {
						j++
						continue
					}
					return j + 1
				}
			}
			return -1
		}
		switch {
		case c == ' ' || c == '\n' || c == '\t' || c == '\r':
			i, spaced = i+1, true
		case strings.HasPrefix(text[i:], "--"):
			end := strings.IndexByte(text[i:], '\n')
			if end < 0 {
				return out, nil
			}
			i, spaced = i+end, true
		case c == '\'' || c == '"':
			end := until(c)
			if end < 0 {
				return nil, errors.New("a quote does not end")
			}
			kind := literalText
			if c == '"' {
				kind = quoted
			}
			add(kind, end)
		case c == '$' || c >= '0' && c <= '9':
			end, kind := i+1, number
			if c == '$' {
				kind = parameter
			}
			for end < len(text) && (text[end] >= '0' && text[end] <= '9' || kind == number && text[end] == '.') {
				end++
			}
			add(kind, end)
		case isLetter(c):
			end := i + 1
			for end < len(text) && (isLetter(text[end]) || text[end] >= '0' && text[end] <= '9') {
				end++
			}
			add(word, end)
		default:
			end := i + 1
			for _, known := range operators {
				if strings.HasPrefix(text[i:], known) {
					end = i + len(known)
					break
				}
			}
			add(operator, end)
		}
	}
	return out, nil
}

func isLetter(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// text joins the tokens again.
func text(list []token) string {
	var out strings.Builder
	for i, t := range list {
		if t.spaced && i > 0 {
			out.WriteByte(' ')
		}
		out.WriteString(t.text)
	}
	return out.String()
}

func name(text string) token {
	return token{kind: word, text: text, lower: strings.ToLower(text), spaced: true}
}

func sign(text string) token { return token{kind: operator, text: text} }

// call writes f(a,b).
func call(function string, arguments ...[]token) []token {
	out := []token{name(function), sign("(")}
	for i, argument := range arguments {
		if i > 0 {
			out = append(out, sign(","))
		}
		out = append(out, argument...)
	}
	return append(out, sign(")"))
}

// translation changes the list of tokens step by step.
type translation struct {
	list    []token
	s       statement
	columns *columns
}

func (t *translation) at(i int) token {
	if i < 0 || i >= len(t.list) {
		return token{kind: operator}
	}
	return t.list[i]
}

func (t *translation) replace(start, end int, with []token) {
	t.list = slices.Replace(t.list, start, end, with...)
}

// opening is the bracket for the closing one at i, and closing the other way round.
func (t *translation) opening(i int) int {
	depth := 0
	for ; i >= 0; i-- {
		if t.at(i).op(")", "]") {
			depth++
		} else if t.at(i).op("(", "[") {
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return 0
}

func (t *translation) closing(i int) int {
	depth := 0
	for ; i < len(t.list); i++ {
		if t.at(i).op("(", "[") {
			depth++
		} else if t.at(i).op(")", "]") {
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return len(t.list) - 1
}

// These words can come before a bracket or a value, and are no part of it.
var notFunctions = strings.Fields("select where and or not in on then else when case as by from any all exists values set between like ilike is having limit offset returning distinct union using filter over join with")

// before is the start of the operand that ends at i.
func (t *translation) before(i int) int {
	switch {
	case t.at(i).is("end"):
		for depth := 0; i >= 0; i-- {
			if t.at(i).is("end") {
				depth++
			} else if t.at(i).is("case") {
				if depth--; depth == 0 {
					return i
				}
			}
		}
	case t.at(i).op(")", "]"):
		i = t.opening(i)
		if p := t.at(i - 1); p.kind == word && !p.is(notFunctions...) {
			i--
		}
	}
	for t.at(i - 1).op(".") {
		i -= 2
	}
	return i
}

// after is the end of the operand that starts at i: the index behind it.
func (t *translation) after(i int) int {
	if t.at(i).op("-", "+") {
		i++
	}
	if t.at(i).is("case") {
		for depth := 0; i < len(t.list); i++ {
			if t.at(i).is("case") {
				depth++
			} else if t.at(i).is("end") {
				if depth--; depth == 0 {
					return i + 1
				}
			}
		}
	}
	if t.at(i).op("(") {
		return t.closing(i) + 1
	}
	for i++; t.at(i).op("."); {
		i += 2
	}
	if t.at(i).op("(", "[") {
		return t.closing(i) + 1
	}
	return i
}

func translate(source string, columns *columns) (*statement, error) {
	list, err := tokens(source)
	if err != nil {
		return nil, err
	}
	t := &translation{list: list, columns: columns}
	for _, step := range []func() error{t.columnLists, t.laterals, t.inline, t.wholeRows, t.words, t.aggregates, t.aliases, t.locks, t.casts, t.intervals, t.lists, t.jsonOperators, t.jsonJoins, t.patterns, t.sets, t.limits, t.orders, t.refuse} {
		if err := step(); err != nil {
			return nil, err
		}
	}
	t.s.writes = t.s.writes || t.changes()
	t.s.changesTables = t.at(0).is("create", "alter", "drop")
	t.s.text = text(t.list)
	return &t.s, nil
}

// changes tells if the statement can write.
func (t *translation) changes() bool {
	if t.at(0).is("with") {
		return slices.ContainsFunc(t.list, func(w token) bool { return w.is("insert", "update", "delete") })
	}
	return !t.at(0).is("select", "values", "explain", "pragma") && !t.at(0).op("(")
}

var renamed = map[string]string{
	"jsonb_build_object": "json_object", "json_build_object": "json_object", "jsonb_build_array": "json_array", "json_build_array": "json_array",
	"jsonb_agg": "json_group_array", "json_agg": "json_group_array", "array_agg": "json_group_array", "string_agg": "group_concat",
	"bool_or": "max", "bool_and": "min", "btrim": "trim", "strpos": "instr", "char_length": "length", "cardinality": "json_array_length",
	"jsonb_array_length": "json_array_length", "jsonb_typeof": "pg_json_type", "json_typeof": "pg_json_type", "jsonb_set": "pg_json_set",
	"greatest": "pg_greatest", "least": "pg_least", "left": "pg_left", "right": "pg_right", "to_jsonb": "pg_to_json",
}

// words replaces names that differ, and the parameters.
func (t *translation) words() error {
	for i := 0; i < len(t.list); i++ {
		w := &t.list[i]
		isCall := t.at(i + 1).op("(")
		switch {
		case w.kind == parameter:
			w.text = "?" + w.text[1:]
		case w.kind != word:
		case t.at(i-1).op(".") && w.lower == "ctid" || w.lower == "ctid":
			*w = token{kind: word, text: "rowid", lower: "rowid", spaced: w.spaced}
		case isCall && w.lower == "now":
			t.replace(i, i+3, []token{name("CURRENT_TIMESTAMP")})
		case isCall && renamed[w.lower] != "":
			*w = token{kind: word, text: renamed[w.lower], lower: renamed[w.lower], spaced: w.spaced}
		case isCall && w.lower == "pg_advisory_xact_lock":
			t.s.writes = true // The transaction is the only one that writes then.
		case w.lower == "concurrently" && t.at(i-1).is("index"):
			t.replace(i, i+1, nil)
			i--
		case (w.lower == "commit" || w.lower == "index" || w.lower == "transaction") && i > 0 && !t.at(0).is("create", "drop", "alter"):
			*w = token{kind: quoted, text: `"` + w.lower + `"`, spaced: w.spaced}
		case w.lower == "collate" && t.at(i+1).text == `"C"`:
			t.list[i+1] = name("BINARY")
		case w.lower == "at" && t.at(i+1).is("time") && t.at(i+2).is("zone"):
			if t.at(i+3).text != "'UTC'" {
				return errors.New("only the time zone UTC is supported")
			}
			t.replace(i, i+4, nil) // All times are in UTC.
			i--
		case w.lower == "array" && t.at(i+1).op("["):
			end := t.closing(i + 1)
			t.list[end] = sign(")")
			t.replace(i, i+2, []token{name("json_array"), sign("(")})
		case w.lower == "offset" && t.at(i-1).kind != operator && !t.has(i, "limit"):
			t.replace(i, i, []token{name("LIMIT"), sign("-"), {kind: number, text: "1"}})
			i += 3
		}
	}
	return nil
}

// aggregates gives NULL for a list of no rows, where SQLite gives [].
func (t *translation) aggregates() error {
	for i := 0; i < len(t.list); i++ {
		if !t.at(i).is("json_group_array") || !t.at(i+1).op("(") {
			continue
		}
		end := t.closing(i + 1)
		if t.at(end+1).is("filter") && t.at(end+2).op("(") {
			end = t.closing(end + 2)
		}
		with := call("json", call("nullif", slices.Clone(t.list[i:end+1]), []token{{kind: literalText, text: "'[]'"}}))
		with[0].spaced = t.at(i).spaced
		t.replace(i, end+1, with)
		i += 4
	}
	return nil
}

// aliases adds AS to UPDATE t x and DELETE FROM t x, where SQLite needs it.
func (t *translation) aliases() error {
	for i := 0; i < len(t.list); i++ {
		table := i + 1
		switch {
		case t.at(i).is("update") && !t.at(i-1).is("for", "key"):
		case t.at(i).is("delete") && t.at(i+1).is("from"):
			table++
		default:
			continue
		}
		if t.at(table).is("set") || t.at(table+1).kind != word || t.at(table+1).is("as", "set", "where", "using", "returning") {
			continue
		}
		t.replace(table+1, table+1, []token{name("AS")})
	}
	return nil
}

// columnLists writes (SELECT …) r(a, b) as (WITH r(a, b) AS (SELECT …) SELECT * FROM r) r.
func (t *translation) columnLists() error {
	for i := 1; i < len(t.list); i++ {
		if t.at(i).kind != word || !t.at(i-1).op(")") || !t.at(i+1).op("(") || t.at(i).is(notFunctions...) {
			continue
		}
		open, end := t.opening(i-1), t.closing(i+1)
		if !t.at(open+1).is("select", "values") {
			continue
		}
		alias, list := t.at(i), slices.Clone(t.list[i+1:end+1])
		t.replace(i-1, end+1, []token{sign(")"), name("SELECT"), {kind: operator, text: "*", spaced: true}, name("FROM"), alias, sign(")"), name("AS"), alias})
		t.replace(open, open+1, slices.Concat([]token{{kind: operator, text: "(", spaced: true}, name("WITH"), alias}, list, []token{name("AS"), sign("(")}))
	}
	return nil
}

// laterals writes JOIN LATERAL (SELECT columns FROM t WHERE … LIMIT n) q ON true as JOIN t q ON q.rowid IN (SELECT rowid FROM t WHERE … LIMIT n).
func (t *translation) laterals() error {
	for i := 0; i < len(t.list); i++ {
		if !t.at(i).is("lateral") || !t.at(i+1).op("(") || !t.at(i+2).is("select") {
			continue
		}
		end, from := t.closing(i+1), i+3
		for from < end && (t.at(from).kind == word || t.at(from).kind == quoted || t.at(from).op(",", "*")) && !t.at(from).is("from", "as", "distinct", "case") {
			from++
		}
		alias := t.at(end + 1)
		if !t.at(from).is("from") || t.at(from+2).op(",") || alias.kind != word || !t.at(end+2).is("on") || !t.at(end+3).is("true") {
			continue // refuse gives the error.
		}
		row := name("rowid")
		row.spaced = false
		with := slices.Concat([]token{t.at(from + 1), alias, name("ON"), alias, sign("."), row, name("IN"), sign("("), name("SELECT"), name("rowid")}, t.list[from:end+1])
		t.replace(i, end+4, with)
	}
	return nil
}

// has looks for a word before i in the same brackets.
func (t *translation) has(i int, words ...string) bool {
	for i--; i >= 0 && !t.at(i).op("("); i-- {
		if t.at(i).op(")") {
			i = t.opening(i)
		} else if t.at(i).is(words...) {
			return true
		}
	}
	return false
}

// locks removes FOR UPDATE. A transaction that locks a row becomes the only one that writes, which is the stronger lock.
func (t *translation) locks() error {
	for i := 0; i < len(t.list); i++ {
		if !t.at(i).is("for") || !t.at(i+1).is("update", "share", "no", "key") {
			continue
		}
		end := i + 1
		for t.at(end).is("no", "key", "update", "share", "of", "skip", "locked", "nowait") || t.at(end).op(",") || t.at(end).kind == word && (t.at(end-1).is("of") || t.at(end-1).op(",")) {
			end++
		}
		t.replace(i, end, nil)
		t.s.writes = true
	}
	return nil
}

func (t *translation) casts() error {
	for i := 0; i < len(t.list); i++ {
		if !t.at(i).op("::") {
			continue
		}
		start := t.before(i - 1)
		value := slices.Clone(t.list[start:i])
		kind, end := t.at(i+1).lower, i+2
		if t.at(end).op("(") {
			end = t.closing(end) + 1
		}
		if kind == "double" || kind == "character" {
			end++
		}
		if kind == "timestamp" && t.at(end).is("without", "with") {
			end += 3
		}
		isList := t.at(end).op("[")
		if isList {
			end += 2
		}
		with, err := castTo(kind, value, isList)
		if err != nil {
			return err
		}
		with[0].spaced = t.at(start).spaced
		t.replace(start, end, with)
		i = start
	}
	return nil
}

func castTo(kind string, value []token, isList bool) ([]token, error) {
	if isList {
		return value, nil
	}
	as := func(kind string) []token { return call("CAST", append(value, name("AS"), name(kind))) }
	switch kind {
	case "text", "varchar", "character", "uuid":
		return as("TEXT"), nil
	case "bigint", "integer", "int", "smallint", "int8", "int4":
		return as("INTEGER"), nil
	case "double", "float", "float8", "real", "numeric", "decimal":
		return as("REAL"), nil
	case "boolean", "bool":
		return call("pg_boolean", value), nil
	case "timestamp", "timestamptz":
		return call("pg_timestamp", value), nil
	case "date":
		return call("pg_date", value), nil
	case "json", "jsonb":
		return call("json", value), nil
	case "interval":
		return append([]token{name("interval")}, value...), nil
	}
	return nil, errors.New("unknown type " + kind)
}

// intervals writes a time with an interval as pg_add(time, sign, count, unit).
func (t *translation) intervals() error {
	for i := 0; i < len(t.list); i++ {
		var count []token
		unit, end := "'text'", i+2
		switch {
		case t.at(i).is("interval") && t.at(i+1).kind == literalText:
			count = []token{t.at(i + 1)}
		case t.at(i).is("make_interval") && t.at(i+3).op("=>"):
			end = t.closing(i+1) + 1
			unit, count = "'"+t.at(i+2).lower+"'", slices.Clone(t.list[i+4:end-1])
		default:
			continue
		}
		if !t.at(i-1).op("+", "-") {
			return errors.New("an interval must follow + or - after a time")
		}
		start := t.before(i - 2)
		way := []token{{kind: literalText, text: "'" + t.at(i-1).text + "'"}}
		t.replace(start, end, call("pg_add", slices.Clone(t.list[start:i-1]), way, count, []token{{kind: literalText, text: unit}}))
		i = start
	}
	return nil
}

// lists writes = ANY(list) as IN (SELECT value FROM json_each(list)).
func (t *translation) lists() error {
	for i := 0; i < len(t.list); i++ {
		if !t.at(i).is("any", "all", "some") || !t.at(i+1).op("(") || t.at(i-1).kind == word && !t.at(i-1).is("like", "ilike") {
			continue
		}
		var in []token
		switch {
		case t.at(i-1).op("=") && !t.at(i).is("all"):
			in = []token{name("IN")}
		case t.at(i-1).op("<>", "!=") && t.at(i).is("all"):
			in = []token{name("NOT"), name("IN")}
		default:
			return errors.New("only = ANY and <> ALL are supported")
		}
		if t.at(i + 2).is("select") {
			t.replace(i-1, i+1, in)
			continue
		}
		end := t.closing(i + 1)
		list := slices.Clone(t.list[i+2 : end])
		t.replace(i-1, end+1, slices.Concat(in, []token{sign("("), name("SELECT"), name("value"), name("FROM")}, call("json_each", list), []token{sign(")")}))
	}
	return nil
}

var jsonFunctions = map[string]string{"->": "pg_json_get", "->>": "pg_json_get_text", "#>": "pg_json_path", "#>>": "pg_json_path_text"}

// jsonOperators uses functions, because ->> of SQLite returns 1 for true and numbers as numbers.
func (t *translation) jsonOperators() error {
	for i := 0; i < len(t.list); i++ {
		function := jsonFunctions[t.at(i).text]
		if t.at(i).kind != operator || function == "" {
			continue
		}
		start, end := t.before(i-1), t.after(i+1)
		t.replace(start, end, call(function, slices.Clone(t.list[start:i]), slices.Clone(t.list[i+1:end])))
		i = start
	}
	for i := 1; i < len(t.list); i++ {
		if key := t.at(i + 1); t.at(i).op("-") && key.kind == literalText { // It removes a key.
			start := t.before(i - 1)
			key.text = `'$."` + key.text[1:len(key.text)-1] + `"'`
			t.replace(start, i+2, call("json_remove", slices.Clone(t.list[start:i]), []token{key}))
			i = start
		}
	}
	for i := 0; i < len(t.list); i++ {
		if t.at(i).op("@>") {
			start, end := t.before(i-1), t.after(i+1)
			t.replace(start, end, call("pg_json_contains", slices.Clone(t.list[start:i]), slices.Clone(t.list[i+1:end])))
			i = start
		}
	}
	return nil
}

// jsonJoins writes a || b as a function when one side is JSON. In SQLite, || only joins texts.
func (t *translation) jsonJoins() error {
	for i := len(t.list) - 1; i >= 0; i-- {
		if !t.at(i).op("||") {
			continue
		}
		start, end := t.before(i-1), t.after(i+1)
		parts := [][]token{slices.Clone(t.list[start:i]), slices.Clone(t.list[i+1 : end])}
		for t.at(start - 1).op("||") {
			next := t.before(start - 2)
			parts = slices.Insert(parts, 0, slices.Clone(t.list[next:start-1]))
			start = next
		}
		joined := []token{}
		for k, part := range parts {
			inner := *t
			inner.list = part
			if err := inner.jsonJoins(); err != nil {
				return err
			}
			parts[k] = inner.list
			if k > 0 {
				joined = append(joined, sign("||"))
			}
			joined = append(joined, inner.list...)
		}
		if slices.ContainsFunc(parts, isJSON) {
			joined = call("pg_json_join", parts...)
		}
		t.replace(start, end, joined)
		i = start
	}
	return nil
}

func isJSON(operand []token) bool {
	functions := []string{"json", "json_object", "json_array", "json_group_array", "pg_json_join", "pg_json_get", "pg_json_path", "pg_json_set", "pg_to_json", "json_remove"}
	if operand[0].is("case") {
		return slices.ContainsFunc(operand, func(w token) bool { return w.is("json", "json_object", "pg_json_join") })
	}
	if operand[0].op("(") && len(operand) > 2 {
		return isJSON(operand[1:])
	}
	return operand[0].is("coalesce", "nullif") && len(operand) > 2 && isJSON(operand[2:]) || operand[0].is(functions...)
}

// patterns uses operators whose functions this package defines: LIKE of SQLite ignores the case and has no escape character.
func (t *translation) patterns() error {
	for i := 0; i < len(t.list); i++ {
		w := t.at(i)
		switch {
		case w.is("like"):
			end := i + 1
			for end < len(t.list) && !t.at(end).is("escape", "and", "or", "then", "order", "group", "limit") && !t.at(end).op(")") {
				if t.at(end).op("(") {
					end = t.closing(end)
				}
				end++
			}
			if t.at(end).is("escape") {
				if t.at(end+1).text != `'\'` {
					continue // Both sides are in lower case.
				}
				t.replace(end, end+2, nil)
			}
			t.list[i] = name("GLOB")
		case w.is("ilike"):
			t.list[i] = name("MATCH")
		case w.op("~"):
			t.list[i] = name("REGEXP")
			t.list[i+1].spaced = true
		}
	}
	return nil
}

// orders puts NULL where PostgreSQL puts it: last, and first with DESC.
func (t *translation) orders() error {
	for i := 0; i < len(t.list); i++ {
		if !t.at(i).is("order") || !t.at(i+1).is("by") {
			continue
		}
		for j := i + 2; ; j++ {
			if t.at(j).op("(") {
				j = t.closing(j)
				continue
			}
			if t.at(j).is("case") {
				j = t.after(j) - 1
				continue
			}
			ends := j >= len(t.list) || t.at(j).op(")", ";") || t.at(j).is("limit", "offset", "rows", "range", "returning")
			if !ends && !t.at(j).op(",") {
				continue
			}
			last := t.at(j - 1)
			if !last.is("first", "last") && !last.is("id") {
				where := "LAST"
				if last.is("desc") {
					where = "FIRST"
				}
				t.replace(j, j, []token{name("NULLS"), name(where)})
				j += 2
			}
			if ends {
				break
			}
		}
	}
	return nil
}

// limits allows NULL, which means no limit in PostgreSQL and is an error in SQLite.
func (t *translation) limits() error {
	for i := 0; i < len(t.list); i++ {
		if !t.at(i).is("limit", "offset") || t.at(i+1).kind == number || t.at(i+1).op("-") || t.at(i-1).op(".", ",", "(") {
			continue
		}
		none := "-1"
		if t.at(i).is("offset") {
			none = "0"
		}
		end := t.after(i + 1)
		t.replace(i+1, end, call("COALESCE", slices.Clone(t.list[i+1:end]), []token{{kind: number, text: none}}))
	}
	return nil
}

// elements are the values of a JSON list as JSON, with their positions.
const elements = `(SELECT CASE type WHEN 'text' THEN json_quote(value) WHEN 'true' THEN 'true' WHEN 'false' THEN 'false' WHEN 'null' THEN 'null' ELSE value END AS %s, key + 1 AS %s FROM json_each(`

const pairs = `(SELECT a.value, b.value FROM json_each(%s) a JOIN json_each(%s) b ON a.key = b.key)`

// catalog is information_schema.columns.
const catalog = `(SELECT 'main' AS table_schema, m.name AS table_name, p.name AS column_name FROM sqlite_master m JOIN pragma_table_info(m.name) p)`

// sets replaces the functions that return rows, and lists that come from rows.
func (t *translation) sets() error {
	raw := func(text string) []token {
		list, _ := tokens(" " + text)
		return list
	}
	for i := 0; i < len(t.list); i++ {
		end := t.closing(i + 1)
		switch w := t.at(i); {
		case w.is("information_schema") && t.at(i+2).is("columns"):
			t.replace(i, i+3, raw(catalog))
		case w.is("current_schema") && t.at(i+1).op("("):
			t.replace(i, end+1, []token{{kind: literalText, text: "'main'"}})
		case w.is("substring") && t.at(i+1).op("("):
			if from := t.find(i+2, end, "from"); from >= 0 {
				t.list[from] = sign(",")
				t.list[i] = name("pg_substring")
			}
		case w.is("array") && t.at(i+1).op("(") && t.at(i+2).is("select"):
			from := t.find(i+3, end, "from")
			if from < 0 {
				return errors.New("ARRAY needs a query with FROM")
			}
			t.replace(end, end+1, raw("))"))
			t.replace(from, from, []token{name("AS"), name("item")})
			t.replace(i, i+2, raw("(SELECT json_group_array(item) FROM ("))
		case w.is("jsonb_array_elements") && t.at(end+1).is("with") && t.at(end+2).is("ordinality") && t.at(end+3).is("as") && t.at(end+5).op("("):
			alias, value, place := t.at(end+4), t.at(end+6).text, t.at(end+8).text
			t.replace(end, end+10, append(raw("))"), alias))
			t.replace(i, i+2, raw(fmt.Sprintf(elements, value, place)))
		case w.is("unnest") && t.at(i-1).is("from"):
			if lists := t.split(i+2, end); len(lists) == 2 {
				t.replace(i, end+1, raw(fmt.Sprintf(pairs, text(lists[0]), text(lists[1]))))
			}
		}
	}
	return nil
}

// refuse stops at what SQLite does not have, or understands in another way.
func (t *translation) refuse() error {
	for i, w := range t.list {
		switch {
		case w.is("distinct") && t.at(i+1).is("on"):
			return errors.New("DISTINCT ON is not supported")
		case w.is("lateral"):
			return errors.New("LATERAL is not supported")
		case w.is("unnest", "jsonb_array_elements", "json_array_elements", "jsonb_array_elements_text", "jsonb_each", "generate_series") && t.at(i+1).op("("):
			return errors.New(w.text + " is not supported")
		case w.op("~*", "!~", "!~*", "<@"):
			return errors.New("the operator " + w.text + " is not supported")
		case w.is("substring") && t.at(i+1).op("(") && slices.ContainsFunc(t.list[i:t.closing(i+1)], func(w token) bool { return w.is("from") }):
			return errors.New("substring with FROM is not supported")
		}
	}
	return nil
}
