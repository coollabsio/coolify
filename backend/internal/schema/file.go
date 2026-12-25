package schema

import (
	"fmt"
	"strings"
	"time"
)

// file is one migration. Its SQL has lines that start with "-- " and steer the run:
//
//	-- no transaction                         each statement commits on its own, for CREATE INDEX CONCURRENTLY
//	-- a failure undoes this file, as in PHP  the migration counts as done, because PHP catches the exception. Without
//	                                          a transaction, only the statement that fails is left out
//	-- go                                     calls the function of this migration in functions
//	-- if column servers.uuid                 runs the lines up to "-- end" only with this column, table or index
//	-- unless table tags                      the opposite
//
// Other comments have no effect. {now} is the time of the statement, for the defaults that PHP writes as a fixed time.
type file struct {
	transaction, tolerant bool
	steps                 []step
}

// step is SQL, a call of the Go function, or a condition for the steps in it.
type step struct {
	sql    string
	call   bool
	kind   string // "column", "table" or "index"
	name   string
	unless bool
	steps  []step
}

func load(name string) (*file, error) {
	source, err := files.ReadFile("migrations/" + name + ".sql")
	if err != nil {
		return nil, err
	}
	return parse(string(source))
}

func parse(source string) (*file, error) {
	f := &file{transaction: true}
	var text strings.Builder
	var condition *step
	add := func(s step) {
		if condition != nil {
			condition.steps = append(condition.steps, s)
		} else {
			f.steps = append(f.steps, s)
		}
	}
	flush := func() {
		if strings.TrimSpace(text.String()) != "" {
			add(step{sql: text.String()})
		}
		text.Reset()
	}
	for line := range strings.Lines(source) {
		words := strings.Fields(line)
		if len(words) < 2 || words[0] != "--" {
			text.WriteString(line)
			continue
		}
		switch comment := strings.Join(words[1:], " "); {
		case comment == "no transaction":
			f.transaction = false
		case comment == "a failure undoes this file, as in PHP":
			f.tolerant = true
		case comment == "go":
			flush()
			add(step{call: true})
		case (words[1] == "if" || words[1] == "unless") && len(words) == 4:
			flush()
			if condition != nil {
				return nil, fmt.Errorf("a condition inside a condition: %s", comment)
			}
			condition = &step{kind: words[2], name: words[3], unless: words[1] == "unless"}
		case comment == "end":
			flush()
			if condition == nil {
				return nil, fmt.Errorf("an end without a condition")
			}
			done := *condition
			condition = nil
			add(done)
		case words[1] == "CHECK:":
			return nil, fmt.Errorf("nobody finished the converted file: %s", comment)
		}
	}
	flush()
	if condition != nil {
		return nil, fmt.Errorf("a condition without an end")
	}
	return f, nil
}

// tolerate tells whether the migration counts as done after this error.
func (r *run) tolerate(err error) bool {
	if !r.tolerant || r.ctx.Err() != nil {
		return false
	}
	r.Log("%s: left out, because it failed: %v", r.name, err)
	return true
}

func (r *run) steps(steps []step) error {
	for _, s := range steps {
		var err error
		statements := strings.ReplaceAll(s.sql, "{now}", time.Now().UTC().Format(time.DateTime))
		switch {
		case s.kind != "":
			var met bool
			if met, err = r.has(s.kind, s.name); err == nil && met != s.unless {
				err = r.steps(s.steps)
			}
		case s.call:
			err = functions[r.name](r)
		case r.tx != nil:
			// Without arguments, pgx sends all statements at once.
			err = r.exec(statements)
		default:
			for statement := range strings.SplitSeq(statements, ";\n") {
				if err = r.exec(statement); err != nil && !r.tolerate(err) {
					return err
				}
				err = nil
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *run) has(kind, name string) (found bool, err error) {
	query := map[string]string{
		"table":  "SELECT EXISTS (SELECT 1 FROM pg_tables WHERE schemaname = current_schema() AND tablename = $1)",
		"index":  "SELECT EXISTS (SELECT 1 FROM pg_indexes WHERE schemaname = current_schema() AND indexname = $1)",
		"column": "SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema() AND table_name || '.' || column_name = $1)",
	}[kind]
	if query == "" {
		return false, fmt.Errorf("unknown condition %q", kind)
	}
	return found, r.db.QueryRowContext(r.ctx, query, name).Scan(&found)
}
