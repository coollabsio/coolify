<?php

use App\Services\DeployTriggers\Resolution\Jsonc;

it('decodes JSON with comments and trailing commas', function (string $content, ?array $expected) {
    expect(Jsonc::decode($content))->toBe($expected);
})->with([
    'trailing commas' => ["{\"a\": [1, 2,],\n}", ['a' => [1, 2]]],
    'comment between comma and bracket' => ["{\"a\": 1, // last\n}", ['a' => 1]],
    'block comment' => ['{/* x, } */"a": 1}', ['a' => 1]],
    'comma and bracket inside a string' => ['{"globalDependencies": ["apps/other/schema,}.json", "x,]"]}', ['globalDependencies' => ['apps/other/schema,}.json', 'x,]']]],
    'comment markers inside a string' => ['{"url": "https://example.com/*x*/"}', ['url' => 'https://example.com/*x*/']],
    'invalid' => ['{"a": }', null],
]);
