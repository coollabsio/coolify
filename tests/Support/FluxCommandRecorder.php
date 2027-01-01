<?php

namespace Tests\Support;

use Illuminate\Support\Str;
use PHPUnit\Framework\TestCase;
use Psr\Http\Message\RequestInterface;
use stdClass;

/**
 * Records the requests that tests send to the Flux internal API as JSON files in
 * tests/Fixtures/flux-commands/. RECORD_FLUX_COMMANDS=1 turns it on. The README of that
 * directory describes the format and the placeholders.
 */
class FluxCommandRecorder
{
    private const string DIRECTORY = __DIR__.'/../Fixtures/flux-commands';

    /**
     * Values that change in each run, as [placeholder name, JSON key, value]. Only the match of
     * the value pattern becomes the placeholder. A null key matches every key. The narrow
     * patterns follow the factories and the test helpers that make the value.
     */
    private const array CHANGING_VALUES = [
        ['pem', null, '/-----BEGIN ([A-Z ]+)-----.+?-----END \1-----/s'],
        ['uuid', null, '/[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}/'],
        // new_public_id()
        ['id', null, '/(?<![A-Za-z0-9])[a-z0-9]{24}(?![A-Za-z0-9])/'],
        // NodeFactory. 93.184.216.34 is the fixed DNS answer of TestCase.
        ['ip', null, '/(?<![\d.])(?!93\.184\.216\.34(?!\d))93(?:\.\d{1,3}){3}(?![\d.])/'],
        // NodeClusterFactory
        ['cidr', '/^cluster_cidr$/', '/^10\.250\.\d{1,3}\.0\/24$/'],
        // NodeWorkloadRevisionFactory
        ['image', '/^image$/', '/^[a-z]+-\d{1,7}(?=:latest$)/'],
        // The words() of the workload, project, and environment factories
        ['name', '/^COOLIFY_(APP|PROJECT|ENVIRONMENT)_NAME$/', '/^[a-z]+(?: [a-z]+){1,2}$/'],
        ['secret', '/^secret$/', '/^[0-9a-f]{64}$/'],
        // Generated credentials of Compose services
        ['random', '/_(USER|PASSWORD)$/', '/^(?:[A-Za-z0-9]{16}|[A-Za-z0-9]{32})$/'],
        // Str::random() in NodeIngressTest and NodeStackTest
        ['random', '/^name$/', '/^app-\K[a-z0-9]{6}$/'],
        ['random', '/^public_key$/', '/^key-\K[A-Za-z0-9]{8}$/'],
    ];

    /** @var array<string, array<string, list<array{method: string, path: string, body: mixed}>>> file => test => requests */
    private static array $requests = [];

    /** @var array<string, array<string, int>> placeholder name => value => number, for the current test */
    private static array $numbers = [];

    public static function record(TestCase $test, RequestInterface $request): void
    {
        $baseUrl = rtrim((string) config('constants.flux.internal_url'), '/');
        if ($baseUrl === '' || ! str_starts_with((string) $request->getUri(), $baseUrl.'/v1/')) {
            return;
        }
        if (self::$requests === []) {
            register_shutdown_function(self::write(...));
        }

        $file = str_replace('\\', '/', Str::after($test::class, 'Tests\\'));
        $name = method_exists($test, 'getPrintableTestCaseMethodName') ? $test->getPrintableTestCaseMethodName() : $test->nameWithDataSet();
        if (! isset(self::$requests[$file][$name])) {
            self::$numbers = [];
        }

        $body = (string) $request->getBody();
        self::$requests[$file][$name][] = [
            'method' => $request->getMethod(),
            'path' => self::normalize($request->getUri()->getPath()),
            // Objects stay stdClass, so {} and [] stay different.
            'body' => $body === '' ? null : self::normalize(json_decode($body, flags: JSON_THROW_ON_ERROR)),
        ];
    }

    private static function normalize(mixed $value, string $key = ''): mixed
    {
        if ($value instanceof stdClass) {
            $normalized = new stdClass;
            foreach (get_object_vars($value) as $name => $item) {
                $normalized->{self::normalize((string) $name)} = self::normalize($item, (string) $name);
            }

            return $normalized;
        }
        if (is_array($value)) {
            return array_map(fn (mixed $item): mixed => self::normalize($item, $key), $value);
        }
        if (is_int($value) && preg_match('/_unix_(ms|seconds)$/', $key, $unit) === 1) {
            // A time near the real clock changes in each run. Other times are fixed by the test.
            $isNow = abs($value / ($unit[1] === 'ms' ? 1000 : 1) - time()) < 86400;

            return $isNow ? self::placeholder('unix_'.$unit[1], (string) $value) : $value;
        }
        if (! is_string($value)) {
            return $value;
        }
        foreach (self::CHANGING_VALUES as [$name, $keyPattern, $pattern]) {
            if ($keyPattern === null || preg_match($keyPattern, $key) === 1) {
                $value = preg_replace_callback($pattern, fn (array $match): string => self::placeholder($name, $match[0]), $value);
            }
        }

        return $value;
    }

    private static function placeholder(string $name, string $value): string
    {
        self::$numbers[$name][$value] ??= count(self::$numbers[$name] ?? []) + 1;

        return "<{$name}:".self::$numbers[$name][$value].'>';
    }

    private static function write(): void
    {
        foreach (self::$requests as $file => $tests) {
            $recordings = [];
            foreach ($tests as $name => $requests) {
                $recording = &$recordings[json_encode($requests, JSON_THROW_ON_ERROR)];
                $recording['tests'][] = (string) $name;
                $recording['requests'] = $requests;
                unset($recording);
            }
            $path = self::DIRECTORY."/{$file}.json";
            if (! is_dir(dirname($path))) {
                mkdir(dirname($path), recursive: true);
            }
            file_put_contents($path, json_encode([
                'source' => "tests/{$file}.php",
                'recordings' => array_values($recordings),
            ], JSON_THROW_ON_ERROR | JSON_PRETTY_PRINT | JSON_PRESERVE_ZERO_FRACTION | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)."\n");
        }
    }
}
