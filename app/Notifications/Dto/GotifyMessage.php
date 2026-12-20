<?php

namespace App\Notifications\Dto;

class GotifyMessage
{
    public function __construct(
        public string $title,
        public string $message,
        public array $buttons = [],
        public string $level = 'info',
    ) {}

    public function getLevelIcon(): string
    {
        return match ($this->level) {
            'error' => '❌',
            'success' => '✅',
            'warning' => '⚠️',
            default => 'ℹ️',
        };
    }

    /**
     * Gotify clients show priority 8 and higher as a high-priority notification.
     */
    public function getPriority(): int
    {
        return match ($this->level) {
            'error' => 8,
            'warning' => 6,
            default => 4,
        };
    }

    /**
     * Build the body of a Gotify "POST /message" request.
     *
     * The message is plain text (the Gotify default), so names and command output
     * cannot add Markdown links or images. Buttons are added as text lines, and the
     * first one opens when the user taps the notification.
     *
     * @see https://gotify.net/docs/msgextras
     */
    public function toPayload(): array
    {
        $message = $this->message;
        $clickUrl = null;

        foreach ($this->buttons as $button) {
            $buttonUrl = data_get($button, 'url');
            if (! $buttonUrl) {
                continue;
            }
            if (str_contains($buttonUrl, 'http://localhost')) {
                $buttonUrl = str_replace('http://localhost', config('app.url'), $buttonUrl);
            }
            $clickUrl ??= $buttonUrl;
            $message .= "\n\n".data_get($button, 'text', 'Open').': '.$buttonUrl;
        }

        $payload = [
            'title' => "{$this->getLevelIcon()} {$this->title}",
            'message' => $message,
            'priority' => $this->getPriority(),
        ];

        if ($clickUrl) {
            $payload['extras'] = [
                'client::notification' => [
                    'click' => ['url' => $clickUrl],
                ],
            ];
        }

        return $payload;
    }
}
