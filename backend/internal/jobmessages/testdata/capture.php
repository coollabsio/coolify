<?php

// Execute the PHP jobs with local fake responses only. Only synthetic requests
// from this test are returned. The test makes no DNS or provider calls.
use App\Jobs\SendMessageToDiscordJob;
use App\Jobs\SendMessageToGotifyJob;
use App\Jobs\SendMessageToNtfyJob;
use App\Jobs\SendMessageToPushoverJob;
use App\Jobs\SendMessageToSlackJob;
use App\Jobs\SendMessageToTelegramJob;
use App\Jobs\SendWebhookJob;
use App\Notifications\Dto\DiscordMessage;
use App\Notifications\Dto\GotifyMessage;
use App\Notifications\Dto\NtfyMessage;
use App\Notifications\Dto\PushoverMessage;
use App\Notifications\Dto\SlackMessage;
use App\Rules\SafeWebhookUrl;
use Illuminate\Contracts\Console\Kernel;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Http;

require 'vendor/autoload.php';
$app = require 'bootstrap/app.php';
$app->make(Kernel::class)->bootstrap();
config(['constants.coolify.version' => '4.0', 'constants.coolify.self_hosted' => true, 'app.url' => 'https://coolify.example.com', 'app.name' => 'Coolify']);
Carbon::setTestNow(Carbon::createFromTimestamp(1750000000));
SafeWebhookUrl::resolveHostsUsing(fn () => ['93.184.216.34']);
Http::preventStrayRequests();
Http::fake(function ($request) {
    if (str_starts_with($request->url(), 'https://api.telegram.org') && isset($request['reply_markup'])) {
        return Http::response(['description' => 'Bad Request: BUTTON_URL_INVALID'], 400);
    }

    return Http::response([], 200);
});

$buttons = [['url' => 'http://localhost/one'], ['text' => 'Visit', 'url' => 'https://example.com/two']];
$discord = new DiscordMessage('Title', 'Body', 42, true);
$discord->addField('Project', 'demo');
$ntfy = new NtfyMessage('Title', 'Body', $buttons, 'warning');
$ntfy->customPriority = 5;
foreach ([
    new SendMessageToDiscordJob($discord, 'https://example.com/hook'),
    new SendMessageToGotifyJob(new GotifyMessage('Title', 'Body', $buttons, 'warning'), 'https://example.com/hook/', 'fixture'),
    new SendMessageToNtfyJob($ntfy, 'https://example.com/hook/', 'updates', 'fixture'),
    new SendMessageToPushoverJob(new PushoverMessage('Title', 'Body', $buttons, 'warning'), 'fixture', 'recipient'),
    new SendMessageToSlackJob(new SlackMessage('Title', 'Body'), 'https://hooks.slack.com/services/fixture'),
    new SendMessageToSlackJob(new SlackMessage('Title', 'Body'), 'https://example.com/hook'),
    new SendMessageToTelegramJob('Body', $buttons, ' fixture ', ' 123 ', '99'),
    new SendWebhookJob(['event' => 'test'], 'https://example.com/hook', null, 'Bearer fixture'),
] as $job) {
    $job->handle();
}

$requests = [];
foreach (Http::recorded() as [$request]) {
    $headers = [];
    foreach (['Authorization', 'X-Gotify-Key'] as $name) {
        if ($request->hasHeader($name)) {
            $headers[$name] = $request->header($name)[0];
        }
    }
    $requests[] = ['method' => $request->method(), 'url' => $request->url(), 'headers' => (object) $headers, 'body' => $request->data()];
}
echo json_encode($requests, JSON_THROW_ON_ERROR);
