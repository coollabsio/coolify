<?php

namespace Tests\Support\LaravelGoWrites\Support;

use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;

/**
 * What the Laravel validator and the string functions of PHP do with many values, for TestMatchesPHP in
 * backend/internal/apiwrite.
 */
final class PhpBehavior
{
    private const RULES = [
        'accepted', 'alpha', 'alpha_dash', 'alpha_num', 'array', 'array:k', 'between:2,4', 'boolean', 'boolean:strict', 'digits:2',
        'digits_between:2,4', 'email', 'ends_with:c,5', 'filled', 'in:1,abc,,true', 'integer', 'integer:strict', 'ip', 'ipv4', 'ipv6', 'json',
        'list', 'lowercase', 'max:2', 'max_digits:2', 'min:2', 'min_digits:2', 'not_in:1,abc', 'numeric', 'present', 'prohibited', 'required',
        'size:3', 'starts_with:a,1', 'string', 'timezone', 'uppercase', 'url', 'url:http,https', 'uuid',
        'integer|min:2|max:4', 'numeric|between:1.5,4.5', 'array|min:1|max:1', 'array|size:2', 'string|min:2|max:4',
        'nullable|string', 'nullable|integer|min:1', 'sometimes|required|string', 'required|string|max:3', 'bail|required|integer|min:5',
        'required|nullable', 'array|in:1,abc', 'string|nullable|in:abc', 'numeric|size:5',
    ];

    private const DEPENDENT = [
        'required_if:b,x', 'required_if:b,true', 'required_if:b,1,2', 'required_if:b,null', 'required_unless:b,x', 'required_unless:b,null', 'required_with:b', 'required_with:b,c', 'required_with_all:b,c',
        'required_without:b', 'required_without:b,c', 'required_without_all:b,c', 'prohibited_if:b,x', 'prohibited_if:b,true', 'prohibited_unless:b,x',
        'prohibits:b', 'same:b', 'different:b', 'confirmed:b', 'exclude_if:b,x|integer', 'exclude_unless:b,x|integer', 'exclude|integer',
    ];

    private const REGEXES = ['regex:/^[a-z0-9]+$/', 'regex:/^[\pL\s]+$/u', 'not_regex:/[A-Z]|5/', 'regex:/\A\d{1,3}\z/'];

    private const VALUES = [
        null, true, false, 0, 1, 2, 5, 12345, -3, 1.5, 4.0, 1e20, '', ' ', '0', '1', '12', '007', '-3', '+4', '1.5', '1e1', ' 5', '5 ', "5\n", 'a', 'ab', 'abc', 'ABC', 'Abc',
        'aéü', '日本語', 'x_y-z', 'true', 'yes', 'on', 'null', '{"a":1}', '[1', '10.0.0.1', '010.0.0.1', '::1', 'fe80::1%eth0', '::ffff:1.2.3.4', 'a@b', 'a@b.co', 'a.@b.co', '"a b"@c.de', 'ü@b.co', 'a@-b.co',
        'a b@c.de', 'http://a', 'https://example.com:8080/p?q=1#f', 'ftp://example.com', 'http://user:pass@h.io', 'http://a b', 'HTTP://EXAMPLE.COM', 'example.com', 'http://[::1]/', 'http://10.0.0.1',
        'Europe/Berlin', 'UTC', 'europe/berlin', 'Mars/One', '3c0e9e6c-2f43-4f6b-9d5c-0b6d4e4f2a11', '00000000-0000-0000-0000-000000000000', '3C0E9E6C-2F43-4F6B-9D5C-0B6D4E4F2A11',
        [], [1], [1, 'abc'], ['k' => 1], ['k' => 1, 'x' => 2], [[1]], [null], '9223372036854775808', '1,2', "a\0", "\u{A0}",
    ];

    private const PATTERN_VALUES = [
        "abc\n", 'my-app_1.2', '-rf', 'a b & c (d) #1, 2: +x@y', "it's", '"q"', '/a/b-c.yml', '/', '/a b', '../x', '/~x/@y+z', 'npm run build && echo "a b" || true', 'echo $HOME', 'a; b', 'a | b', 'echo `x`',
        "echo 'a;b'", '80', '80,443', '80,', '0', '99999', '8080:80', '127.0.0.1:8080:80/tcp', '[::1]::80/udp', '8000-8010:80-90,53:53/udp', '80:80, 81:81', 'ghcr.io/org/app', 'localhost:5000/a/b', 'App/Image',
        'nginx@sha256', 'v1.2.3', '$TAG', '${TAG:-latest}', '${TAG', '.hidden', 'DB_NAME', '1DB', 'a.b.c', 'p@ss,w0rd!', 'p$ss', '0-3', '0,2', '1.5', '.5', 'my.bucket', 'my-bucket-', '/data:/x', 'größe', "x\u{2028}y", 'a--b', 'a__b', 'a___b',
    ];

    private const TEXTS = [
        '', ' a ', "\u{A0}a\u{200B} ", '<b>x</b>', 'a < b', 'a <b', '<!-- c -->d', '<a href="x>y">z</a>', '<?php echo 1 ?>q', 'x<y>z<', '1 <2 3> 4', "a\r\n\tb", 'ÄÖ ß', '</script>/"\'&', "\u{2028}\u{1F600}\u{7F}\u{1}",
        'fooBar baz_qux', 'HTTPServer', 'myURLName', 'a-b c', 'Über Größe', '0', "tab\there",
    ];

    /**
     * @return array{validation: list<array{mixed, mixed, mixed}>, text: list<array{string, string, mixed}>}
     */
    public static function record(): array
    {
        $validation = [];
        $try = function (array $rules, array $data) use (&$validation): void {
            try {
                $errors = Validator::make($data, $rules)->errors();
            } catch (\Throwable) {
                // A rule that gets an array where it wants text throws in Laravel, and the API replies 500.
                return;
            }
            $validation[] = [array_map(null, array_keys($rules), array_values($rules)), (object) $data, (object) $errors->toArray()];
        };
        foreach ([...self::RULES, ...array_map(fn (string $rule): array => [$rule], self::REGEXES)] as $rule) {
            $try(['aField_name' => $rule], []);
            foreach (self::VALUES as $value) {
                $try(['aField_name' => $rule], ['aField_name' => $value]);
            }
        }
        foreach (self::DEPENDENT as $rule) {
            foreach ([[], ['a' => null], ['a' => ''], ['a' => 'x'], ['a' => 1], ['a' => '1'], ['a' => []], ['a' => [1]]] as $a) {
                foreach ([[], ['b' => null], ['b' => ''], ['b' => 'x'], ['b' => true], ['b' => false], ['b' => 1], ['b' => '1'], ['b' => 'true'], ['b' => []], ['b' => [1]]] as $b) {
                    $try(['a' => $rule], $a + $b);
                    $try(['a' => $rule, 'b' => 'boolean'], $a + $b);
                    $try(['a' => $rule], $a + $b + ['c' => 'y']);
                }
            }
        }
        foreach ([null, [], 'x', ['x'], [['name' => 'a'], ['name' => 'a', 'port' => 'p'], [], 'text'], [['name' => 5, 'port' => 90], ['name' => null]], ['k' => ['name' => 'A'], 'l' => ['name' => 'a']]] as $list) {
            $try(['items' => 'required|array|min:1', 'items.*.name' => 'required|string|distinct', 'items.*.port' => 'integer|min:1', 'z' => 'required'], ['items' => $list]);
            $try(['items' => 'array', 'items.*' => 'array:name,port', 'items.*.name' => 'distinct:ignore_case|nullable|string'], ['items' => $list]);
            $try(['items' => 'array', 'items.*' => 'string|distinct:strict'], ['items' => $list]);
            $try(['o' => 'array', 'o.items' => 'required_with:o|array', 'o.items.0.name' => 'required'], ['o' => ['items' => $list]]);
        }
        // Every pattern that Go compiles. It has no (?!, so validPostgresName() of internal/databaseimport is code.
        foreach (Patterns::all() as $call => $rules) {
            if ($call === 'POSTGRES_RESTORE_DATABASE_PATTERN') {
                continue;
            }
            if (is_string($rules)) {
                $rules = ["regex:$rules"];
            } elseif (! str_contains($call, 'Rules(')) {
                continue;
            }
            foreach ([...self::VALUES, ...self::PATTERN_VALUES] as $value) {
                $try(['v' => array_values(array_filter($rules, fn (string $rule): bool => ! str_starts_with($rule, 'closure:')))], ['v' => $value]);
            }
        }
        $text = [];
        foreach (self::TEXTS as $value) {
            foreach ([
                'strip_tags' => strip_tags(...), 'strtolower' => strtolower(...), 'trim' => trim(...), 'Str::trim' => Str::trim(...), 'Str::snake' => Str::snake(...), 'json_encode' => json_encode(...),
            ] as $name => $function) {
                $text[] = [$name, $value, $function($value)];
            }
        }
        foreach (['tag', 'standalone_postgresql', 'S3Storage', 's3_storage', 'fooBar', 'myURLName', 'a-b c', 'policy_denied', 'n8n-with_x2y', '9router', 'n8n-WithX', 'v-0-1', "o'neil shop", 'x (y)z'] as $value) {
            $text[] = ['Str::headline', $value, Str::headline($value)];
        }
        foreach ([1, -1, 1.0, 1.5, 0.1, 1e20, 1e15, 123456789012345678, 1.23456789012345678, 1e-7, -0.0, true, false, null] as $value) {
            $text[] = ['string', $value, (string) $value];
            $text[] = ['json_encode', $value, json_encode($value)];
            $text[] = ['blank', $value, blank($value)];
            $text[] = ['bool', $value, (bool) $value];
        }

        return ['validation' => $validation, 'text' => $text];
    }
}
