<?php

/**
 * Tests must state behavior at a boundary (see "Writing tests" in AGENTS.md). Two kinds of tests break
 * when the code is refactored or moved to another stack, so new tests must not use them:
 *
 * - reads-source: the test reads a file under app/, bootstrap/, routes/, or resources/views/
 *   (or the file of a class through getFileName()) and checks its text.
 * - reflection: the test calls a private or protected member of an App class through ReflectionMethod,
 *   ReflectionProperty, setAccessible(), or ReflectionClass::getMethod()/getProperty(). A target that is
 *   not a literal class name (for example `$job`) counts as an App class.
 *
 * tests/stack-coupled-tests.txt lists the files that do this today. The list can only get shorter:
 * the guard fails for a file that is not in the list, and for a listed file that no longer does it.
 */
const STACK_COUPLED_TESTS_LIST = 'tests/stack-coupled-tests.txt';

/** Calls that read the text of a file. Listing files (glob, File::allFiles) is not reading them. */
const STACK_COUPLED_READ_CALLS = ['file_get_contents', 'file', 'fopen', 'readfile', 'SplFileObject', 'File::get', 'File::lines'];

/** @return array<string, list<string>> test file => rules it breaks */
function stackCoupledViolations(string $root): array
{
    $files = new RecursiveIteratorIterator(new RecursiveDirectoryIterator("{$root}/tests", FilesystemIterator::SKIP_DOTS));
    $violations = [];
    foreach ($files as $file) {
        $path = substr($file->getPathname(), strlen($root) + 1);
        if ($file->getExtension() !== 'php' || $path === 'tests/Unit/StackCoupledTestsGuardTest.php') {
            continue;
        }
        $rules = stackCoupledRules((string) file_get_contents($file->getPathname()));
        if ($rules !== []) {
            $violations[$path] = $rules;
        }
    }
    ksort($violations);

    return $violations;
}

/** @return list<string> */
function stackCoupledRules(string $source): array
{
    $tokens = array_values(array_filter(
        token_get_all($source),
        fn ($token) => ! is_array($token) || ! in_array($token[0], [T_WHITESPACE, T_COMMENT, T_DOC_COMMENT, T_INLINE_HTML], true),
    ));
    $text = fn (int $i): string => isset($tokens[$i]) ? (is_array($tokens[$i]) ? $tokens[$i][1] : $tokens[$i]) : '';
    $string = fn (int $i): ?string => isset($tokens[$i]) && is_array($tokens[$i]) && $tokens[$i][0] === T_CONSTANT_ENCAPSED_STRING
        ? substr($tokens[$i][1], 1, -1) : null;
    $sourceDirectory = '#^(app|bootstrap|routes|resources/views)(/|$)#';
    // Appended to another path: a climb to the repository root, or a PHP file in a source directory.
    // A bare '/app' can be a temporary directory of the test.
    $appendedSourcePath = '#^/(\.\./)+(app|bootstrap|routes|resources/views)(/|$)|^/(app|bootstrap|routes|resources/views)/.*\.php$#';

    $imports = [];
    foreach ($tokens as $i => $token) {
        if (is_array($token) && $token[0] === T_USE && isset($tokens[$i + 1][0]) && $tokens[$i + 1][0] === T_NAME_QUALIFIED) {
            $name = $tokens[$i + 1][1];
            $alias = $text($i + 2) === 'as' ? $text($i + 3) : substr($name, strrpos($name, '\\') + 1);
            $imports[$alias] = $name;
        }
    }
    $isAppTarget = function (int $i) use ($text, $imports): bool {
        if ($text($i + 1) !== '::' || $text($i + 2) !== 'class') {
            return true;
        }
        $name = ltrim($text($i), '\\');
        $name = $imports[$name] ?? $name;

        return str_starts_with($name, 'App\\');
    };

    $inInclude = false;
    $reads = false;
    $sourcePath = false;
    $reflection = false;
    $usesReflectionClass = false;
    foreach ($tokens as $i => $token) {
        $value = $text($i);
        $name = ltrim($value, '\\');
        $isCall = $text($i + 1) === '(';
        $staticCall = $text($i + 1) === '::' ? $name.'::'.$text($i + 2) : null;
        // require and include load code; they do not read its text.
        if (is_array($token) && in_array($token[0], [T_REQUIRE, T_REQUIRE_ONCE, T_INCLUDE, T_INCLUDE_ONCE], true)) {
            $inInclude = true;
        } elseif ($value === ';') {
            $inInclude = false;
        }

        if (($isCall && in_array($name, STACK_COUPLED_READ_CALLS, true) && $text($i - 1) !== '->' && $text($i - 1) !== 'function')
            || ($staticCall !== null && in_array($staticCall, STACK_COUPLED_READ_CALLS, true))) {
            $reads = true;
        }
        if ($isCall && $name === 'app_path' && $text($i - 1) !== '->') {
            $sourcePath = true;
        }
        if ($isCall && in_array($name, ['base_path', 'resource_path'], true) && ($argument = $string($i + 2)) !== null) {
            $sourcePath = $sourcePath || preg_match($name === 'base_path' ? $sourceDirectory : '#^views(/|$)#', $argument) === 1;
        }
        $appended = (($literal = $string($i)) !== null && $text($i - 1) === '.')
            || (is_array($token) && $token[0] === T_ENCAPSED_AND_WHITESPACE);
        if ($appended && ! $inInclude && preg_match($appendedSourcePath, $literal ?? $value) === 1) {
            $sourcePath = true;
        }
        if ($value === 'getFileName' && $text($i - 1) === '->') {
            $sourcePath = true;
        }

        if ($text($i - 1) === 'new' && in_array($name, ['ReflectionMethod', 'ReflectionProperty'], true) && $isAppTarget($i + 2)) {
            $reflection = true;
        }
        if ($text($i - 1) === 'new' && $name === 'ReflectionClass') {
            $usesReflectionClass = $usesReflectionClass || $isAppTarget($i + 2);
        }
        if ($text($i - 1) === '->' && $value === 'setAccessible') {
            $reflection = true;
        }
        if ($usesReflectionClass && $text($i - 1) === '->' && in_array($value, ['getMethod', 'getProperty'], true) && $text($i + 2) !== ')') {
            $reflection = true;
        }
    }

    return array_values(array_filter([
        $reads && $sourcePath ? 'reads-source' : null,
        $reflection ? 'reflection' : null,
    ]));
}

/** @return array<string, list<string>> */
function stackCoupledAllowlist(string $root): array
{
    $allowed = [];
    foreach (file("{$root}/".STACK_COUPLED_TESTS_LIST, FILE_IGNORE_NEW_LINES) as $line) {
        if (trim($line) === '' || str_starts_with($line, '#')) {
            continue;
        }
        [$path, $rule] = preg_split('/\s+/', trim($line));
        $allowed[$path][] = $rule;
    }

    return $allowed;
}

it('finds source reads and private member reflection in test code', function (string $code, array $rules) {
    expect(stackCoupledRules("<?php\nuse App\\Jobs\\DeployJob;\nuse Illuminate\\Support\\Str;\n{$code}"))->toBe($rules);
})->with([
    'source file of the app' => ["expect(file_get_contents(app_path('Jobs/DeployJob.php')))->toContain('x');", ['reads-source']],
    'base path of a view' => ["file_get_contents(base_path('resources/views/layouts/app.blade.php'));", ['reads-source']],
    'resource path of a view' => ["File::get(resource_path('views/welcome.blade.php'));", ['reads-source']],
    'relative path to routes' => ["file(__DIR__.'/../../routes/web.php');", ['reads-source']],
    'interpolated path to bootstrap' => ['file_get_contents("{$root}/bootstrap/helpers/shared.php");', ['reads-source']],
    'file of a class' => ['file_get_contents((new ReflectionClass(DeployJob::class))->getFileName());', ['reads-source']],
    'all view files' => ["foreach (File::allFiles(resource_path('views')) as \$file) { file_get_contents(\$file); }", ['reads-source']],
    'private method of an app class' => ["(new ReflectionMethod(DeployJob::class, 'run'))->invoke(\$job);", ['reflection']],
    'private method of an object' => ["(new ReflectionMethod(\$job, 'run'))->invoke(\$job);", ['reflection']],
    'private property' => ["(new ReflectionProperty(DeployJob::class, 'uuid'))->getValue(\$job);", ['reflection']],
    'method through the class' => ["(new ReflectionClass(DeployJob::class))->getMethod('run')->invoke(\$job);", ['reflection']],
    'set accessible' => ['$method->setAccessible(true);', ['reflection']],
    'both' => ["file_get_contents(app_path('x.php')); new ReflectionMethod(\$job, 'run');", ['reads-source', 'reflection']],
    'listed class files' => ["glob(app_path('Models/*.php'));", []],
    'required helper file' => ["require_once __DIR__.'/../../bootstrap/helpers/docker.php'; file(\$log);", []],
    'temporary directory named app' => ['file_get_contents("{$root}/app");', []],
    'fixture file' => ["file_get_contents(base_path('tests/Fixtures/parser/service-reference.yaml'));", []],
    'script outside the app' => ["file_get_contents(base_path('scripts/install.sh'));", []],
    'storage file' => ["File::get(storage_path('app/versions.json'));", []],
    'source path without a read' => ["expect(\$output)->toContain('/app/Jobs/DeployJob.php');", []],
    'app path in a comment' => ["// file_get_contents(app_path('Jobs/DeployJob.php'));", []],
    'reflection of a vendor class' => ["new ReflectionMethod(Str::class, 'slug');", []],
    'request method' => ['$request->getMethod();', []],
    'public class constant' => ['(new ReflectionClass(DeployJob::class))->getConstants();', []],
]);

it('keeps new tests away from source files and private members', function () {
    $root = dirname(__DIR__, 2);
    $violations = stackCoupledViolations($root);
    $allowed = stackCoupledAllowlist($root);

    $new = [];
    $fixed = [];
    foreach ($violations as $path => $rules) {
        foreach (array_diff($rules, $allowed[$path] ?? []) as $rule) {
            $new[] = "{$path} {$rule}";
        }
    }
    foreach ($allowed as $path => $rules) {
        foreach (array_diff($rules, $violations[$path] ?? []) as $rule) {
            $fixed[] = "{$path} {$rule}";
        }
    }

    expect($new)->toBe([], "These tests read app source files or call private members by reflection. Test the behavior through a public entry point instead (AGENTS.md, \"Writing tests\"):\n".implode("\n", $new))
        ->and($fixed)->toBe([], 'These tests no longer read source files or use reflection. Remove their lines from '.STACK_COUPLED_TESTS_LIST.":\n".implode("\n", $fixed));
});
