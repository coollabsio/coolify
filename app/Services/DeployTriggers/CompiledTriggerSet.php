<?php

namespace App\Services\DeployTriggers;

use App\Services\DeployTriggers\Resolution\Glob;
use InvalidArgumentException;

/**
 * Matches repository paths against a compiled trigger set.
 *
 * A path matches when every ruleset includes it. In a ruleset the last matching rule wins,
 * and the ruleset default applies when no rule matches.
 */
final class CompiledTriggerSet
{
    /**
     * @param  list<array{default: bool, dirs: array<string, int>, files: array<string, int>, globs: list<array{index: int, include: bool, regex: string}>, includes: list<bool>, above: array<string, true>, below: list<list<string>>}>  $rulesets
     * @param  list<string>  $lockfiles
     */
    private function __construct(private readonly array $rulesets, private readonly array $lockfiles) {}

    /**
     * @param  array<string, mixed>  $compiled
     *
     * @throws InvalidArgumentException
     */
    public static function fromArray(array $compiled): self
    {
        if (($compiled['version'] ?? null) !== 1) {
            throw new InvalidArgumentException('Unsupported compiled trigger set version.');
        }

        $rulesets = [];
        foreach ($compiled['all_of'] ?? [] as $ruleset) {
            $rulesets[] = self::compileRuleset(is_array($ruleset) ? $ruleset : []);
        }

        $lockfiles = array_values(array_filter($compiled['lockfiles'] ?? [], 'is_string'));

        return new self($rulesets, $lockfiles);
    }

    public function matches(string $path): bool
    {
        // The globs match UTF-8 paths only, so a path in another encoding deploys.
        if (! mb_check_encoding($path, 'UTF-8')) {
            return true;
        }

        foreach ($this->rulesets as $ruleset) {
            if (! $this->rulesetIncludes($ruleset, $path)) {
                return false;
            }
        }

        return true;
    }

    /**
     * Whether a changed path can hold files of the set below it: a submodule, or a file that replaced a directory.
     */
    public function matchesBelow(string $path): bool
    {
        if ($path === '' || $this->rulesets === []) {
            return false;
        }
        if (! mb_check_encoding($path, 'UTF-8')) {
            return true;
        }

        foreach ($this->rulesets as $ruleset) {
            if (! $this->rulesetIncludes($ruleset, $path) && ! $this->rulesetIncludesBelow($ruleset, $path)) {
                return false;
            }
        }

        return true;
    }

    /**
     * @param  iterable<string>  $paths
     */
    public function firstMatch(iterable $paths): ?string
    {
        foreach ($paths as $path) {
            if ($this->matches($path)) {
                return $path;
            }
        }

        return null;
    }

    /**
     * @return list<string>
     */
    public function lockfiles(): array
    {
        return $this->lockfiles;
    }

    public function isLockfile(string $path): bool
    {
        return in_array($path, $this->lockfiles, true);
    }

    /**
     * @param  array<string, mixed>  $ruleset
     * @return array{default: bool, dirs: array<string, int>, files: array<string, int>, globs: list<array{index: int, include: bool, regex: string}>, includes: list<bool>, above: array<string, true>, below: list<list<string>>}
     */
    private static function compileRuleset(array $ruleset): array
    {
        $default = match ($ruleset['default'] ?? null) {
            'include' => true,
            'exclude' => false,
            default => throw new InvalidArgumentException('Unknown ruleset default.'),
        };

        $dirs = [];
        $files = [];
        $globs = [];
        $includes = [];
        foreach (array_values($ruleset['rules'] ?? []) as $index => $rule) {
            $include = match ($rule['action'] ?? null) {
                'include' => true,
                'exclude' => false,
                default => throw new InvalidArgumentException('Unknown rule action.'),
            };
            $includes[$index] = $include;
            match ($rule['kind'] ?? null) {
                'dir' => $dirs[self::stringField($rule, 'path')] = $index,
                'file' => $files[self::stringField($rule, 'path')] = $index,
                'glob' => $globs[] = ['index' => $index, 'include' => $include, 'regex' => Glob::toRegex(self::stringField($rule, 'pattern'))],
                default => throw new InvalidArgumentException('Unknown rule kind.'),
            };
        }

        $rules = array_values($ruleset['rules'] ?? []);

        return ['default' => $default, 'dirs' => $dirs, 'files' => $files, 'globs' => $globs, 'includes' => $includes,
            'above' => self::directoriesAboveIncludes($rules), 'below' => self::includeGlobSegments($rules)];
    }

    /**
     * @param  array{default: bool, dirs: array<string, int>, files: array<string, int>, globs: list<array{index: int, include: bool, regex: string}>, includes: list<bool>, above: array<string, true>, below: list<list<string>>}  $ruleset
     */
    private function rulesetIncludes(array $ruleset, string $path): bool
    {
        $winner = -1;

        if (isset($ruleset['files'][$path])) {
            $winner = $ruleset['files'][$path];
        }

        $prefix = $path;
        while ($prefix !== '') {
            if (isset($ruleset['dirs'][$prefix]) && $ruleset['dirs'][$prefix] > $winner) {
                $winner = $ruleset['dirs'][$prefix];
            }
            $slash = strrpos($prefix, '/');
            $prefix = $slash === false ? '' : substr($prefix, 0, $slash);
        }
        // A dir rule for '' is the repository root.
        if (isset($ruleset['dirs']['']) && $ruleset['dirs'][''] > $winner) {
            $winner = $ruleset['dirs'][''];
        }

        foreach ($ruleset['globs'] as $glob) {
            if ($glob['index'] > $winner && preg_match($glob['regex'], $path) === 1) {
                $winner = $glob['index'];
            }
        }

        return $winner === -1 ? $ruleset['default'] : $ruleset['includes'][$winner];
    }

    /**
     * @param  array{dirs: array<string, int>, files: array<string, int>, globs: list<array{index: int, include: bool, regex: string}>, includes: list<bool>, above: array<string, true>, below: list<list<string>>}  $ruleset
     */
    private function rulesetIncludesBelow(array $ruleset, string $path): bool
    {
        if (isset($ruleset['above'][$path])) {
            return true;
        }

        $parts = explode('/', $path);
        foreach ($ruleset['below'] as $segments) {
            if (self::globCanMatchBelow($segments, $parts)) {
                return true;
            }
        }

        return false;
    }

    /**
     * Whether a glob can match a path below the given one: each segment of the path matches the glob segment at
     * its place, and the glob has segments left, or reaches a `**`.
     *
     * @param  list<string>  $segments  a regex per glob segment, or `**`
     * @param  list<string>  $parts
     */
    private static function globCanMatchBelow(array $segments, array $parts): bool
    {
        foreach ($parts as $index => $part) {
            $segment = $segments[$index] ?? null;
            if ($segment === '**') {
                return true;
            }
            if ($segment === null || preg_match($segment, $part) !== 1) {
                return false;
            }
        }

        return count($parts) < count($segments);
    }

    /**
     * The directories above the paths that include dir and file rules name, so a change of one of them can be found in O(1).
     *
     * @param  list<array<string, mixed>>  $rules
     * @return array<string, true>
     */
    private static function directoriesAboveIncludes(array $rules): array
    {
        $above = [];
        foreach ($rules as $rule) {
            if (($rule['action'] ?? null) !== 'include' || $rule['kind'] === 'glob') {
                continue;
            }
            $path = $rule['path'];
            for ($slash = strrpos($path, '/'); $slash !== false && $slash > 0; $slash = strrpos(substr($path, 0, $slash), '/')) {
                $above[substr($path, 0, $slash)] = true;
            }
        }

        return $above;
    }

    /**
     * The segments of the include globs, each as a regex or `**`. A glob that starts with a wildcard is left out:
     * it can match below every path, so a submodule or a file that replaced a directory would always deploy.
     *
     * @param  list<array<string, mixed>>  $rules
     * @return list<list<string>>
     */
    private static function includeGlobSegments(array $rules): array
    {
        $globs = [];
        foreach ($rules as $rule) {
            if (($rule['action'] ?? null) !== 'include' || $rule['kind'] !== 'glob' || self::literalPrefix($rule['pattern']) === '') {
                continue;
            }
            $globs[] = array_map(
                fn (string $segment): string => $segment === '**' ? '**' : Glob::toRegex($segment),
                explode('/', $rule['pattern']),
            );
        }

        return $globs;
    }

    /**
     * The segments of a glob before its first wildcard.
     */
    private static function literalPrefix(string $pattern): string
    {
        $literal = [];
        foreach (explode('/', $pattern) as $segment) {
            if (strpbrk($segment, '*?') !== false) {
                break;
            }
            $literal[] = $segment;
        }

        return implode('/', $literal);
    }

    /**
     * @param  array<string, mixed>  $rule
     */
    private static function stringField(array $rule, string $key): string
    {
        if (! is_string($rule[$key] ?? null)) {
            throw new InvalidArgumentException("Rule {$key} must be a string.");
        }

        return $rule[$key];
    }
}
