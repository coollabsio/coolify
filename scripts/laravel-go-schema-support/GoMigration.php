<?php

/**
 * Writes the SQL of a migration as Go code for the schema builder of Laravel Go. SQL that the builder cannot express
 * stays as it is, in a call of exec().
 */
final class GoMigration
{
    private const NAME = '"(\w+)"';

    /** @var list<array{table?: string, create?: bool, lines?: list<array<string, mixed>>, raw?: string}> */
    private array $steps = [];

    /**
     * The Go file of a migration.
     *
     * @param  list<string>  $statements
     */
    public static function file(string $name, array $statements, string $comment = ''): string
    {
        $code = self::code($statements);

        return self::source($name, $comment, $code === [] ? "\treturn nil\n" : self::sequence($code));
    }

    public static function source(string $name, string $comment, string $body): string
    {
        $imports = array_filter([
            'context' => true,
            'go.laravel.com/db' => (bool) preg_match('/\bdb\.\w/', $body),
            'go.laravel.com/schema' => (bool) preg_match('/\bschema\.\w/', $body),
        ]);
        $imports = count($imports) === 1 ? "import \"context\"\n" : "import (\n\t\"context\"\n\n".implode('', array_map(fn (string $path): string => "\t\"$path\"\n", array_slice(array_keys($imports), 1))).")\n";

        return "package migrations\n\n$imports\n$comment".'func '.self::functionName($name)."(ctx context.Context) error {\n$body}\n";
    }

    /** create_posts_table of 2026_11_10_120000_create_posts_table is createPostsTable, as "laravel make:migration" names it. */
    public static function functionName(string $name): string
    {
        return lcfirst(str_replace('_', '', ucwords(preg_replace('/^\d{4}_\d{2}_\d{2}_\d+_/', '', $name), '_')));
    }

    /** Go skips a file that ends in _test, or in the name of another operating system or processor, such as _dragonfly. */
    public static function fileName(string $name): string
    {
        $skipped = preg_match('/_(test|aix|android|darwin|dragonfly|freebsd|illumos|ios|js|linux|netbsd|openbsd|plan9|solaris|wasip1|windows|386|amd64|arm|arm64|loong64|mips|mips64|mips64le|mipsle|ppc64|ppc64le|riscv64|s390x|wasm)$/', $name);

        return $name.($skipped ? '_migration' : '').'.go';
    }

    /**
     * Adds the migration to the list All of migrations.go.
     */
    public static function register(string $list, string $name, bool $transaction): string
    {
        $entry = "\t{Name: \"$name\", Run: ".self::functionName($name).($transaction ? '' : ', NoTransaction: true')."},\n";
        preg_match('/^var All = .*?\{\n(.*?)^\}/ms', $list, $all, PREG_OFFSET_CAPTURE);
        $lines = array_filter(preg_split('/(?<=\n)/', $all[1][0]), fn (string $line): bool => $line !== '' && ! str_contains($line, "\"$name\""));
        $lines[] = $entry;
        sort($lines);

        return substr_replace($list, implode('', $lines), $all[1][1], strlen($all[1][0]));
    }

    /**
     * Go expressions that return an error, in the order of the statements.
     *
     * @param  list<string>  $statements
     * @return list<string>
     */
    public static function code(array $statements): array
    {
        $migration = new self;
        foreach ($statements as $statement) {
            $migration->add(trim($statement, "; \n"));
        }

        return array_map($migration->render(...), $migration->steps);
    }

    /** @param  list<string>  $code */
    public static function sequence(array $code): string
    {
        $last = array_pop($code);
        $lines = array_map(fn (string $call): string => "\tif err := $call; err != nil {\n\t\treturn err\n\t}\n", $code);

        return implode('', $lines)."\treturn $last\n";
    }

    private function add(string $sql): void
    {
        $name = self::NAME;
        if (preg_match("/^create table $name \((.*)\)$/s", $sql, $m)) {
            $columns = array_map($this->column(...), self::split($m[2]));
            if (! in_array(null, $columns, true)) {
                $this->steps[] = ['table' => $m[1], 'create' => true, 'lines' => $columns];

                return;
            }
        } elseif (preg_match("/^alter table $name\s+add column if not exists (.*)$/s", $sql, $m) && ($column = $this->column($m[2]))) {
            $this->steps[] = ['table' => $m[1], 'missing' => $column['name'], 'lines' => [$column]];

            return;
        } elseif (preg_match("/^alter table $name\s+(.*)$/s", $sql, $m) && ($lines = $this->alter($m[1], self::split($m[2]))) !== null) {
            $this->change($m[1], $lines);

            return;
        } elseif (preg_match("/^create index $name on $name \(([\w\", ]+)\)$/", $sql, $m)) {
            $this->change($m[2], [$this->index('Index', 'index', $m[2], $m[1], $m[3])]);

            return;
        } elseif (preg_match("/^comment on column $name\.$name is (NULL|'.*')$/s", $sql, $m)) {
            // Change() clears the comment.
            if ($m[3] === 'NULL' || $this->modify($m[1], $m[2], '.Comment('.self::text($m[3]).')')) {
                return;
            }
        } elseif (preg_match("/^drop table (if exists )?$name$/", $sql, $m)) {
            $this->steps[] = ['raw' => 'schema.Drop'.($m[1] === '' ? '' : 'IfExists')."(ctx, \"{$m[2]}\")"];

            return;
        } elseif (preg_match("/^drop index $name$/", $sql, $m) && ($table = $this->steps[array_key_last($this->steps) ?? -1]['table'] ?? null) && str_starts_with($m[1], $table.'_')) {
            $this->change($table, [['code' => "table.DropIndex(\"{$m[1]}\")"]]);

            return;
        }
        $this->steps[] = ['raw' => 'exec(ctx, `'.(str_contains($sql, "\n") ? "\n$sql\n" : $sql).'`)'];
    }

    /** @param  list<array<string, mixed>>  $lines */
    private function change(string $table, array $lines): void
    {
        $last = array_key_last($this->steps);
        if ($last !== null && ($this->steps[$last]['table'] ?? null) === $table && ! isset($this->steps[$last]['missing'])) {
            foreach ($lines as $line) {
                $previous = array_key_last($this->steps[$last]['lines']);
                if (isset($line['drops'], $this->steps[$last]['lines'][$previous]['drops'])) {
                    array_push($this->steps[$last]['lines'][$previous]['drops'], ...$line['drops']);
                } elseif (! $this->fold($table, $line)) {
                    $this->steps[$last]['lines'][] = $line;
                }
            }

            return;
        }
        $this->steps[] = ['table' => $table, 'create' => false, 'lines' => $lines];
    }

    /** Writes an index or a foreign key of one new column with its default name as a modifier of the column. */
    private function fold(string $table, array $line): bool
    {
        return isset($line['modifier']) && $this->modify($table, $line['column'], $line['modifier'], true);
    }

    private function modify(string $table, string $column, string $modifier, bool $new = false): bool
    {
        $last = array_key_last($this->steps);
        if ($last === null || ($this->steps[$last]['table'] ?? null) !== $table) {
            return false;
        }
        foreach ($this->steps[$last]['lines'] as &$line) {
            // The methods of a foreign key come last, because they do not return the column.
            if (($line['name'] ?? null) === $column && ! isset($line['foreign']) && ! ($new && ($line['change'] ?? false))) {
                $line['code'] .= $modifier;
                if (str_starts_with($modifier, '.References') || str_starts_with($modifier, '.Constrained')) {
                    $line['foreign'] = true;
                }

                return true;
            }
        }

        return false;
    }

    /**
     * @param  list<string>  $clauses
     * @return list<array<string, mixed>>|null
     */
    private function alter(string $table, array $clauses): ?array
    {
        $name = self::NAME;
        $lines = [];
        while ($clauses !== []) {
            $clause = array_shift($clauses);
            if (preg_match('/^add column (.*)$/s', $clause, $m) && ($column = $this->column($m[1]))) {
                $lines[] = $column;
            } elseif (preg_match("/^drop column $name$/", $clause, $m)) {
                $dropped = array_key_last($lines);
                if ($dropped !== null && isset($lines[$dropped]['drops'])) {
                    $lines[$dropped]['drops'][] = $m[1];
                } else {
                    $lines[] = ['drops' => [$m[1]]];
                }
            } elseif (preg_match("/^rename column $name to $name$/", $clause, $m)) {
                $lines[] = ['code' => "table.RenameColumn(\"{$m[1]}\", \"{$m[2]}\")"];
            } elseif (preg_match('/^drop constraint "(\w+_(unique|foreign|check))"$/', $clause, $m)) {
                $lines[] = ['code' => 'table.Drop'.ucfirst($m[2])."(\"{$m[1]}\")"];
            } elseif (preg_match("/^add constraint $name unique \(([\w\", ]+)\)$/", $clause, $m)) {
                $lines[] = $this->index('Unique', 'unique', $table, $m[1], $m[2]);
            } elseif (preg_match('/^add primary key \(([\w", ]+)\)$/', $clause, $m)) {
                $lines[] = ['code' => 'table.Primary('.$m[1].')'];
            } elseif (preg_match("/^add constraint $name foreign key \($name\) references $name \($name\)(?: on delete (cascade|set null|restrict))?$/", $clause, $m)) {
                $references = $m[3] === substr($m[2], 0, -3).'s' && $m[4] === 'id' ? '.Constrained()' : ".References(\"{$m[3]}\"".($m[4] === 'id' ? '' : ", \"{$m[4]}\"").')';
                $default = $m[1] === "{$table}_{$m[2]}_foreign";
                $delete = ['cascade' => '.CascadeOnDelete()', 'set null' => '.NullOnDelete()', 'restrict' => '.RestrictOnDelete()', '' => ''][$m[5] ?? ''];
                $rename = $default ? '' : ".Name(\"{$m[1]}\")";
                $lines[] = [
                    'code' => "table.Foreign(\"{$m[2]}\").References(\"{$m[3]}\"".($m[4] === 'id' ? '' : ", \"{$m[4]}\"").")$rename$delete",
                    'column' => $m[2], 'modifier' => $references.$rename.$delete,
                ];
            } elseif (preg_match("/^alter column $name type (.+)$/s", $clause, $m)) {
                // Laravel sends the type, the nullability, the default and the identity of a changed column together.
                [$definition, $prefix] = ["\"{$m[1]}\" {$m[2]}", "alter column \"{$m[1]}\" "];
                $null = array_shift($clauses);
                $default = array_shift($clauses);
                if (array_shift($clauses) !== $prefix.'drop identity if exists' || ! in_array($null, [$prefix.'set not null', $prefix.'drop not null'], true)) {
                    return null;
                }
                $definition .= $null === $prefix.'set not null' ? ' not null' : ' null';
                if (str_starts_with($default, $prefix.'set default ')) {
                    $definition .= ' default '.substr($default, strlen($prefix.'set default '));
                } elseif ($default !== $prefix.'drop default') {
                    return null;
                }
                if (! $column = $this->column($definition)) {
                    return null;
                }
                $lines[] = ['code' => $column['code'].'.Change()', 'change' => true] + $column;
            } else {
                return null;
            }
        }

        return $lines;
    }

    /** @return array<string, mixed> */
    private function index(string $method, string $suffix, string $table, string $name, string $columns): array
    {
        $list = explode('", "', trim($columns, '"'));
        $default = strtolower($table.'_'.implode('_', $list).'_'.$suffix) === $name;
        $line = ['code' => "table.$method(".str_replace('","', '", "', $columns).')'.($default ? '' : ".Name(\"$name\")")];

        return $default && count($list) === 1 ? $line + ['column' => $list[0], 'modifier' => ".$method()"] : $line;
    }

    /** @return array{name: string, code: string}|null */
    private function column(string $definition): ?array
    {
        if (! preg_match('/^"(\w+)" (.+?)(?: check \("\w+" in \((.+?)\)\))?(?:( not)? (null))?(?: default (.+?))?( primary key)?$/s', $definition, $m)) {
            return null;
        }
        [, $name, $type, $values, $not, $null, $default, $primary] = $m + array_fill(0, 8, '');
        $nullable = $null !== '' && $not === '';
        if ($null === '') {
            return null;
        }
        if ($primary !== '') {
            $code = match (true) {
                $type === 'bigserial' && $name === 'id' => 'ID()',
                $type === 'bigserial' => "BigIncrements(\"$name\")",
                $type === 'serial' => "Increments(\"$name\")",
                default => null,
            };

            return $code === null ? null : ['name' => $name, 'code' => "table.$code"];
        }
        $code = match (true) {
            $values !== '' => "Enum(\"$name\", ".implode(', ', array_map(self::text(...), preg_split('/, (?=\')/', $values))).')',
            $type === 'varchar(255)' => "String(\"$name\")",
            (bool) preg_match('/^varchar\((\d+)\)$/', $type, $size) => "String(\"$name\").Length({$size[1]})",
            $type === 'text' => "Text(\"$name\")",
            $type === 'boolean' => "Boolean(\"$name\")",
            $type === 'integer' => "Integer(\"$name\")",
            $type === 'smallint' => "SmallInteger(\"$name\")",
            $type === 'bigint' => (str_ends_with($name, '_id') ? 'ForeignID' : 'BigInteger')."(\"$name\")",
            $type === 'json' => "JSON(\"$name\")",
            $type === 'jsonb' => "JSONB(\"$name\")",
            $type === 'uuid' => "UUID(\"$name\")",
            $type === 'date' => "Date(\"$name\")",
            $type === 'timestamp(0) without time zone' => "Timestamp(\"$name\")",
            $type === 'timestamp(0) with time zone' => "TimestampTZ(\"$name\")",
            $type === 'timestamp(6) without time zone' => "Timestamp(\"$name\").Precision(6)",
            (bool) preg_match('/^decimal\((\d+), (\d+)\)$/', $type, $size) => "Decimal(\"$name\", {$size[1]}, {$size[2]})",
            default => null,
        };
        if ($code === null) {
            return null;
        }
        $code .= $nullable ? '.Nullable()' : '';
        $code .= match (true) {
            $default === '' => '',
            $default === "'{now}'" => '.Default(now())',
            $default === 'CURRENT_TIMESTAMP' => '.UseCurrent()',
            $type === 'boolean' && in_array($default, ["'0'", "'1'"], true) => $default === "'1'" ? '.Default(true)' : '.Default(false)',
            in_array($type, ['integer', 'bigint', 'smallint'], true) && preg_match("/^'(-?\d+)'$/", $default, $number) === 1 => ".Default({$number[1]})",
            $default[0] === "'" => '.Default('.self::text($default).')',
            default => '.Default(db.Raw("'.addcslashes($default, '"\\').'"))',
        };

        return ['name' => $name, 'code' => "table.$code"];
    }

    /** @param  array<string, mixed>  $step */
    private function render(array $step): string
    {
        if (isset($step['raw'])) {
            return $step['raw'];
        }
        $lines = array_map(fn (array $line): string => isset($line['drops']) ? 'table.DropColumn("'.implode('", "', $line['drops']).'")' : $line['code'], $step['lines']);
        $body = implode('', array_map(fn (string $line): string => "\t\t$line\n", $lines));
        $body = str_replace([
            "\t\ttable.Timestamp(\"created_at\").Nullable()\n\t\ttable.Timestamp(\"updated_at\").Nullable()\n",
            "\t\ttable.Timestamp(\"deleted_at\").Nullable()\n",
            "\t\ttable.String(\"remember_token\").Length(100).Nullable()\n",
        ], ["\t\ttable.Timestamps()\n", "\t\ttable.SoftDeletes()\n", "\t\ttable.RememberToken()\n"], $body);
        $call = match (true) {
            isset($step['missing']) => "addMissing(ctx, \"{$step['table']}\", \"{$step['missing']}\", ",
            $step['create'] => "schema.Create(ctx, \"{$step['table']}\", ",
            default => "schema.Alter(ctx, \"{$step['table']}\", ",
        };

        return $call."func(table *schema.Blueprint) {\n$body\t})";
    }

    /** The Go string of a quoted SQL text. */
    private static function text(string $sql): string
    {
        return '"'.addcslashes(str_replace("''", "'", substr($sql, 1, -1)), "\"\\\n").'"';
    }

    /**
     * Splits the columns or clauses of a statement at the commas outside parentheses and texts.
     *
     * @return list<string>
     */
    private static function split(string $body): array
    {
        $clauses = [''];
        $depth = 0;
        $quoted = false;
        foreach (str_split($body) as $character) {
            $quoted = $character === "'" ? ! $quoted : $quoted;
            $depth += $quoted ? 0 : (int) ($character === '(') - (int) ($character === ')');
            if ($character === ',' && $depth === 0 && ! $quoted) {
                $clauses[] = '';
            } else {
                $clauses[array_key_last($clauses)] .= $character;
            }
        }

        return array_map(trim(...), $clauses);
    }
}
