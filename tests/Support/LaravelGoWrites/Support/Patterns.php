<?php

namespace Tests\Support\LaravelGoWrites\Support;

use App\Support\ValidationPatterns;
use Closure;
use ReflectionClass;

/**
 * Copies ValidationPatterns to backend/internal/apiwrite/patterns.json: the patterns, and the rules and messages of
 * the calls that the API makes. Go reads a call by its PHP text. Add another call here when a route needs it.
 */
final class Patterns
{
    private const CALLS = [
        'applicationDomainRules' => [[]],
        'combinedMessages' => [[]],
        'containerNameRules' => [[]],
        'cpuLimitRules' => [[]],
        'cpusetRules' => [[]],
        'databaseIdentifierRules' => [[], ['required' => false]],
        'databasePasswordRules' => [[], ['required' => false]],
        'descriptionRules' => [[]],
        'directoryPathRules' => [[]],
        'dockerImageMessages' => [[]],
        'dockerImageNameRules' => [[]],
        'dockerImageTagRules' => [[]],
        'dockerNetworkMessages' => [[]],
        'dockerNetworkRules' => [[]],
        'dockerTargetRules' => [[]],
        'environmentVariableKeyMessages' => [[]],
        'environmentVariableKeyRules' => [[], ['required' => false]],
        'exposedPortsRules' => [[]],
        'filePathMessages' => [[]],
        'filePathRules' => [[]],
        'nameMessages' => [[]],
        'nameRules' => [[], ['required' => false], ['required' => false, 'nullable' => false]],
        'portMappingMessages' => [[]],
        'portMappingRules' => [[]],
        'serverUsernameMessages' => [[]],
        'serverUsernameRules' => [[], ['required' => false]],
        'shellSafeCommandRules' => [[], [2000]],
        'volumeMountPathMessages' => [[]],
        'volumeMountPathRules' => [[]],
        'volumeNameMessages' => [[]],
        'volumeNameRules' => [[], ['required' => false]],
    ];

    /**
     * @return array<string, mixed>
     */
    public static function all(): array
    {
        $all = (new ReflectionClass(ValidationPatterns::class))->getConstants();
        foreach (self::CALLS as $method => $variants) {
            foreach ($variants as $arguments) {
                $text = array_map(fn (string|int $name, mixed $value): string => (is_string($name) ? "$name: " : '').json_encode($value), array_keys($arguments), $arguments);
                $all["$method(".implode(', ', $text).')'] = array_map(
                    fn (mixed $rule): mixed => $rule instanceof Closure ? "closure:$method" : $rule,
                    ValidationPatterns::$method(...$arguments),
                );
            }
        }

        return $all;
    }

    public static function json(): string
    {
        return json_encode(self::all(), JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR)."\n";
    }
}
