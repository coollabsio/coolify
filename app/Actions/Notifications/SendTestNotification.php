<?php

namespace App\Actions\Notifications;

use App\Jobs\SendMessageToTelegramJob;
use App\Models\Team;
use App\Models\TelegramNotificationSettings;
use App\Notifications\Test;
use Exception;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\RateLimiter;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The "Send test" button of the Discord, Telegram, Slack, Pushover, Ntfy, Gotify, and Webhook notification pages
 * (Livewire\Notifications\* and Web\Notifications\ChannelController). The caller authorizes the user
 * (NotificationPolicy::sendTest).
 */
class SendTestNotification
{
    use AsAction;

    /**
     * Sends at most one test notification in 10 seconds for each team and channel. Each send can hold a queue
     * worker or this web worker until the receiving endpoint answers.
     *
     * @param  'discord'|'telegram'|'slack'|'pushover'|'ntfy'|'gotify'|'webhook'  $channel
     * @return array{event: 'success'|'error', messages: list<string>} the arguments of the Livewire toast event
     *
     * @throws Exception when the last test of the channel was less than 10 seconds ago
     */
    public function handle(Team $team, Model $settings, string $channel): array
    {
        $result = null;
        $executed = RateLimiter::attempt("test-notification:{$channel}:{$team->id}", 1, function () use (&$result, $team, $settings, $channel) {
            $result = $settings instanceof TelegramNotificationSettings
                ? $this->sendToTelegram($settings)
                : $this->sendQueued($team, $channel);
        }, 10);

        if (! $executed) {
            throw new Exception('Too many test notifications. Wait a few seconds and try again.');
        }

        return $result;
    }

    /**
     * @return array{event: 'success', messages: list<string>}
     */
    private function sendQueued(Team $team, string $channel): array
    {
        $team->notify(new Test(channel: $channel));

        return ['event' => 'success', 'messages' => ['Test notification sent.']];
    }

    /**
     * Sends synchronously so that the user sees the error from Telegram (a queued test always "succeeds").
     *
     * @return array{event: 'success'|'error', messages: list<string>}
     */
    private function sendToTelegram(TelegramNotificationSettings $settings): array
    {
        $message = (new Test(channel: 'telegram'))->toTelegram();
        $response = (new SendMessageToTelegramJob(
            text: $message['message'],
            buttons: $message['buttons'],
            token: (string) $settings->telegram_token,
            chatId: (string) $settings->telegram_chat_id,
        ))->sendMessage();

        if ($response->failed()) {
            $reason = in_array($response->status(), [401, 404], true)
                ? 'The Bot API token is not valid. Copy it again from @BotFather.'
                : ($response->json('description') ?? "HTTP {$response->status()}");

            return ['event' => 'error', 'messages' => ['Telegram rejected the test notification.', e($reason)]];
        }

        return ['event' => 'success', 'messages' => ['Test notification sent.']];
    }
}
