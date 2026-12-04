<?php

use PhpParser\Node;
use PhpParser\Node\Expr\ConstFetch;
use PhpParser\Node\Expr\MethodCall;
use PhpParser\Node\Identifier;
use PhpParser\Node\Stmt\ClassMethod;
use PhpParser\Node\Stmt\If_;
use PhpParser\Node\Stmt\Return_;
use PhpParser\Node\Stmt\TryCatch;
use PhpParser\NodeFinder;
use PhpParser\ParserFactory;

/** @return list<array{path: string, method: ClassMethod}> */
function livewireSyncDataMethods(string $directory): array
{
    $methods = [];
    $iterator = new RecursiveIteratorIterator(new RecursiveDirectoryIterator($directory));
    $parser = (new ParserFactory)->createForNewestSupportedVersion();
    $finder = new NodeFinder;

    foreach ($iterator as $file) {
        if (! $file->isFile() || $file->getExtension() !== 'php') {
            continue;
        }
        $path = $file->getPathname();
        $contents = file_get_contents($path);
        if ($contents === false) {
            continue;
        }
        foreach ($finder->findInstanceOf($parser->parse($contents) ?? [], ClassMethod::class) as $method) {
            if (preg_match('/^sync(Data|DatabaseData|ApplicationData)/', $method->name->toString())) {
                $methods[] = ['path' => $path, 'method' => $method];
            }
        }
    }

    usort($methods, fn (array $a, array $b): int => [$a['path'], $a['method']->name->toString()] <=> [$b['path'], $b['method']->name->toString()]);

    return $methods;
}

function livewireMethodCallName(MethodCall $call): ?string
{
    return $call->name instanceof Identifier ? $call->name->toString() : null;
}

function livewireIsWriteSyncCall(MethodCall $call, string $syncMethod): bool
{
    if (livewireMethodCallName($call) !== $syncMethod) {
        return false;
    }
    foreach ($call->args as $position => $argument) {
        if (($position === 0 || $argument->name?->toString() === 'toModel') && $argument->value instanceof ConstFetch && $argument->value->name->toLowerString() === 'true') {
            return true;
        }
    }

    return false;
}

/**
 * @param  list<Node\Stmt>  $statements
 * @param  list<int>  $unauthorizedLines
 * @param  list<string>  $delegates  private methods that write without their own check, so a call to one is a write
 */
function livewireScanStatements(array $statements, string $syncMethod, bool $authorized, array &$unauthorizedLines, array $delegates = []): bool
{
    foreach ($statements as $statement) {
        $authorized = livewireScanNode($statement, $syncMethod, $authorized, $unauthorizedLines, $delegates);
    }

    return $authorized;
}

/**
 * @param  list<int>  $unauthorizedLines
 * @param  list<string>  $delegates
 */
function livewireScanNode(mixed $node, string $syncMethod, bool $authorized, array &$unauthorizedLines, array $delegates = []): bool
{
    if (! $node instanceof Node && ! is_array($node)) {
        return $authorized;
    }
    if (is_array($node)) {
        return livewireScanStatements($node, $syncMethod, $authorized, $unauthorizedLines, $delegates);
    }
    if ($node instanceof TryCatch) {
        $tryAuthorized = livewireScanStatements($node->stmts, $syncMethod, $authorized, $unauthorizedLines, $delegates);
        $allCatchesTerminate = $node->catches !== [];
        foreach ($node->catches as $catch) {
            livewireScanStatements($catch->stmts, $syncMethod, $authorized, $unauthorizedLines, $delegates);
            $allCatchesTerminate = $allCatchesTerminate && collect($catch->stmts)->contains(fn (Node\Stmt $statement): bool => $statement instanceof Return_);
        }
        if ($node->finally !== null) {
            livewireScanStatements($node->finally->stmts, $syncMethod, $authorized, $unauthorizedLines, $delegates);
        }

        return $allCatchesTerminate ? $tryAuthorized : $authorized;
    }
    if ($node instanceof If_) {
        livewireScanNode($node->cond, $syncMethod, $authorized, $unauthorizedLines, $delegates);
        livewireScanStatements($node->stmts, $syncMethod, $authorized, $unauthorizedLines, $delegates);
        foreach ($node->elseifs as $elseif) {
            livewireScanNode($elseif->cond, $syncMethod, $authorized, $unauthorizedLines, $delegates);
            livewireScanStatements($elseif->stmts, $syncMethod, $authorized, $unauthorizedLines, $delegates);
        }
        if ($node->else !== null) {
            livewireScanStatements($node->else->stmts, $syncMethod, $authorized, $unauthorizedLines, $delegates);
        }

        return $authorized;
    }
    if ($node instanceof MethodCall) {
        $name = livewireMethodCallName($node);
        if ($name === 'authorize') {
            return true;
        }
        if ((livewireIsWriteSyncCall($node, $syncMethod) || in_array($name, $delegates, true)) && ! $authorized) {
            $unauthorizedLines[] = $node->getStartLine();
        }
    }
    foreach ($node->getSubNodeNames() as $name) {
        $authorized = livewireScanNode($node->{$name}, $syncMethod, $authorized, $unauthorizedLines, $delegates);
    }

    return $authorized;
}

/**
 * @param  list<string>  $delegates
 * @return list<int>
 */
function livewireUnauthorizedSyncWriteLines(ClassMethod $method, string $syncMethod, array $delegates = []): array
{
    $lines = [];
    livewireScanStatements($method->stmts ?? [], $syncMethod, false, $lines, $delegates);

    return $lines;
}

/**
 * The unauthorized write lines of each method of a class. A private method that writes without its own check
 * is a delegate: the check moves to its callers, which must authorize before they call it.
 *
 * @param  list<ClassMethod>  $methods
 * @return array<string, list<int>>
 */
function livewireUnauthorizedSyncWritesOfClass(array $methods, string $syncMethod): array
{
    $delegates = [];
    do {
        $violations = [];
        foreach ($methods as $method) {
            $lines = livewireUnauthorizedSyncWriteLines($method, $syncMethod, $delegates);
            if ($lines !== []) {
                $violations[$method->name->toString()] = $lines;
            }
        }
        $newDelegates = collect($methods)
            ->filter(fn (ClassMethod $method): bool => $method->isPrivate() && isset($violations[$method->name->toString()]) && $method->name->toString() !== $syncMethod)
            ->map(fn (ClassMethod $method): string => $method->name->toString())
            ->diff($delegates)
            ->values()
            ->all();
        $delegates = [...$delegates, ...$newDelegates];
    } while ($newDelegates !== []);

    return array_diff_key($violations, array_flip($delegates));
}

function livewireMethodFromSource(string $source, string $method): ClassMethod
{
    $nodes = (new ParserFactory)->createForNewestSupportedVersion()->parse($source) ?? [];

    return (new NodeFinder)->findFirst($nodes, fn (Node $node): bool => $node instanceof ClassMethod && $node->name->toString() === $method);
}

it('keeps every Livewire syncData helper private', function () {
    $violations = [];
    foreach (livewireSyncDataMethods(dirname(__DIR__, 2).'/app/Livewire') as $syncMethod) {
        if (! $syncMethod['method']->isPrivate()) {
            $relative = str_replace(dirname(__DIR__, 2).'/', '', $syncMethod['path']);
            $violations[] = "{$relative}::{$syncMethod['method']->name}() is not private";
        }
    }
    expect($violations)->toBeEmpty("Livewire syncData helpers must be private:\n".implode("\n", $violations));
});

it('discovers files that only define syncApplicationData helpers', function () {
    $directory = sys_get_temp_dir().'/livewire-sync-'.uniqid();
    mkdir($directory);
    file_put_contents($directory.'/Example.php', '<?php class Example { private function syncApplicationData(bool $toModel = false) {} }');

    $methods = livewireSyncDataMethods($directory);

    unlink($directory.'/Example.php');
    rmdir($directory);

    expect($methods)->toHaveCount(1)
        ->and($methods[0]['method']->name->toString())->toBe('syncApplicationData');
});

it('detects named write arguments and does not carry authorization into catch paths', function () {
    $method = livewireMethodFromSource(<<<'PHP'
        <?php
        class Example {
            public function instantSave() {
                try {
                    $this->authorize('update', $this->resource);
                    $this->syncData(toModel: true);
                } catch (Throwable $exception) {
                    $this->syncData(toModel: true);
                }
            }
        }
        PHP, 'instantSave');

    expect(livewireUnauthorizedSyncWriteLines($method, 'syncData'))->toHaveCount(1);
});

it('accepts a private save helper only when every caller authorizes first', function (string $secondCaller, int $violations) {
    $nodes = (new ParserFactory)->createForNewestSupportedVersion()->parse(<<<PHP
        <?php
        class Example {
            public function submit() {
                \$this->authorize('update', \$this->server);
                \$this->saveSettings();
            }
            public function instantSave() {
                {$secondCaller}
                \$this->saveSettings();
            }
            private function saveSettings(): void {
                \$this->syncData(true);
            }
        }
        PHP) ?? [];

    $found = livewireUnauthorizedSyncWritesOfClass((new NodeFinder)->findInstanceOf($nodes, ClassMethod::class), 'syncData');

    expect($found)->toHaveCount($violations)
        ->and(array_keys($found))->not->toContain('saveSettings');
})->with([
    'every caller authorizes' => ["\$this->authorize('update', \$this->server);", 0],
    'one caller does not' => ['', 1],
]);

it('authorizes before every syncData write call', function () {
    $violations = [];
    $root = dirname(__DIR__, 2);
    foreach (livewireSyncDataMethods($root.'/app/Livewire') as $syncMethod) {
        $contents = file_get_contents($syncMethod['path']);
        $nodes = (new ParserFactory)->createForNewestSupportedVersion()->parse($contents) ?? [];
        $methods = (new NodeFinder)->findInstanceOf($nodes, ClassMethod::class);
        foreach (livewireUnauthorizedSyncWritesOfClass($methods, $syncMethod['method']->name->toString()) as $caller => $lines) {
            foreach ($lines as $line) {
                $relative = str_replace($root.'/', '', $syncMethod['path']);
                $violations[] = "{$relative}:{$line}::{$caller}() calls {$syncMethod['method']->name}(true) without prior authorization";
            }
        }
    }
    expect($violations)->toBeEmpty("Missing authorization before syncData write calls:\n".implode("\n", array_unique($violations)));
});
