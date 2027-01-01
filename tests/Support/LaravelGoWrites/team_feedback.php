<?php

use Illuminate\Support\Facades\Cache;
use Tests\Support\LaravelGoWrites\Support\Calls;

return function (object $f, Calls $call): void {
    $content = ['content' => 'Größe: this / is <b>feedback</b> @everyone'];
    // Three requests each minute, so start again with an empty counter.
    $send = function (array|string|null $body, int $status) use ($call): void {
        Cache::flush();
        $call('POST', '/api/feedback', $body, $status, 'anonymous');
    };
    foreach ([null, [], ['content' => 'short'], ['content' => str_repeat('a', 2001)], ['content' => ['long enough']], ['content' => 5]] as $body) {
        $send($body, 422);
    }
    $send($content, 200);

    config(['constants.webhooks.feedback_discord_webhook' => 'https://discord.example.com/api/webhooks/1/secret']);
    // The Go process inherits it.
    $_ENV['FEEDBACK_DISCORD_WEBHOOK'] = 'https://discord.example.com/api/webhooks/1/secret';
    try {
        $call->outside(http: [['match' => 'POST https://discord.example.com/', 'status' => 204]]);
        $send($content, 200);
        $call->outside(http: [['match' => 'POST https://discord.example.com/', 'status' => 500]]);
        $send($content, 502);
        $call('POST', '/api/feedback', $content, 502, 'root');
    } finally {
        config(['constants.webhooks.feedback_discord_webhook' => null]);
        unset($_ENV['FEEDBACK_DISCORD_WEBHOOK']);
    }
};
