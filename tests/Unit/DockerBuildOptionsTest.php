<?php

use App\Support\DockerBuildOptions;

$placeholderValues = [
    'COOLIFY_BRANCH' => 'feature/cache',
    'COOLIFY_RESOURCE_UUID' => 'app123',
    'SOURCE_COMMIT' => 'abc123',
];

it('renders valid options as escaped arguments', function (?string $options, string $expected) use ($placeholderValues) {
    expect(DockerBuildOptions::toShellArguments($options, $placeholderValues))->toBe($expected);
})->with([
    'empty' => [null, ''],
    'whitespace only' => ["  \n ", ''],
    'option with a separate value' => ['--cache-from type=registry,ref=r/app:cache', " '--cache-from=type=registry,ref=r/app:cache'"],
    'option with an inline value' => ['--cache-to=type=inline', " '--cache-to=type=inline'"],
    'switch' => ['--pull', " '--pull'"],
    'switch with a value' => ['--pull=false', " '--pull=false'"],
    'placeholders' => ['--build-arg SHA={{SOURCE_COMMIT}} --label b={{COOLIFY_BRANCH}} --cache-from r/{{COOLIFY_RESOURCE_UUID}}', " '--build-arg=SHA=abc123' '--label=b=feature/cache' '--cache-from=r/app123'"],
    'double quotes keep spaces' => ['--label "description=my app"', " '--label=description=my app'"],
    'single quotes keep text as is' => ["--label 'a=\$HOME \\x'", " '--label=a=\$HOME \\x'"],
    'shell characters stay text' => ['--build-arg "A=1; rm -rf /" --label b=$(id)`id`|x&y', " '--build-arg=A=1; rm -rf /' '--label=b=\$(id)`id`|x&y'"],
    'single quote in a value' => ['--label "a=it'."'".'s"', " '--label=a=it'\\''s'"],
    'newlines between options' => ["--pull\n--cache-to type=inline", " '--pull' '--cache-to=type=inline'"],
]);

it('rejects invalid options', function (string $options, string $message) {
    expect(fn () => DockerBuildOptions::parse($options))->toThrow(InvalidArgumentException::class, $message);
})->with([
    'option that Coolify sets' => ['--tag evil:latest', 'The option --tag is not supported'],
    'short option' => ['-t evil', 'Unexpected argument "-t"'],
    'output option' => ['--output=type=local,dest=/', 'The option --output is not supported'],
    'value without an option' => ['./other-context', 'Unexpected argument "./other-context"'],
    'missing value at the end' => ['--cache-from', 'The option --cache-from needs a value'],
    'missing value before the next option' => ['--cache-from --pull', 'The option --cache-from needs a value'],
    'empty inline value' => ['--label=', 'The option --label needs a value'],
    'switch with a bad value' => ['--pull=always', 'The option --pull accepts only true or false'],
    'unknown placeholder' => ['--label a={{APP_KEY}}', 'Unknown placeholder {{APP_KEY}}'],
    'quote not closed' => ['--label "a=b', 'quote that is not closed'],
    'control character' => ["--label a=\x01b", 'control characters'],
    'too long' => [str_repeat('--pull ', 300), 'must not be longer than 2000 characters'],
]);
