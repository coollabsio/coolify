<?php

use App\Support\ValidationPatterns;

it('rejects a value that ends in a line break', function (array $rules, string $value) {
    expect(validator(['field' => $value], ['field' => $rules])->fails())->toBeTrue()
        ->and(validator(['field' => rtrim($value, "\n")], ['field' => $rules])->passes())->toBeTrue();
})->with([
    'dockerfile location' => [ValidationPatterns::filePathRules(), "/Dockerfile\n"],
    'base directory' => [ValidationPatterns::directoryPathRules(), "/apps/web\n"],
    'build target' => [ValidationPatterns::dockerTargetRules(), "production\n"],
    'docker network' => [ValidationPatterns::dockerNetworkRules(), "coolify\n"],
    'volume name' => [ValidationPatterns::volumeNameRules(), "data\n"],
    'server username' => [ValidationPatterns::serverUsernameRules(), "deploy\n"],
    'shell-safe command' => [ValidationPatterns::shellSafeCommandRules(), "npm run build\n"],
    'database identifier' => [ValidationPatterns::databaseIdentifierRules(), "app_user\n"],
    'database password' => [ValidationPatterns::databasePasswordRules(), "Secret123\n"],
    'port mapping' => [ValidationPatterns::portMappingRules(), "8080:80\n"],
]);
