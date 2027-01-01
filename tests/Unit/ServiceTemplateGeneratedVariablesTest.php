<?php

use App\Models\EnvironmentVariable;

/**
 * Coolify generates a value only for SERVICE_<COMMAND>_<NAME>, and NAME cannot contain an underscore. Any other name
 * reaches the container as an empty password or secret, unless the reference has a default.
 */
it('uses only generated variable names that get a value in every service template', function () {
    $commands = collect(EnvironmentVariable::GENERATED_MAGIC_VARIABLE_COMMANDS);
    $unsupported = [];
    foreach (glob(dirname(__DIR__, 2).'/templates/compose/*.{yaml,yml}', GLOB_BRACE) as $file) {
        preg_match_all('/\$\{?(SERVICE_[A-Z0-9_]++)(?!:-[^}])/', file_get_contents($file), $matches);
        foreach (array_unique($matches[1]) as $name) {
            $isGenerated = $commands->contains(fn (string $command): bool => str_starts_with($name, "SERVICE_{$command}_"));
            if ($isGenerated && ! $commands->contains(parseCommandFromMagicEnvVariable($name)->value())) {
                $unsupported[] = basename($file).": {$name}";
            }
        }
    }

    expect($unsupported)->toBe([]);
});
