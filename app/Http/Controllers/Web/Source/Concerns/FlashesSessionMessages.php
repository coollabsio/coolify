<?php

namespace App\Http\Controllers\Web\Source\Concerns;

use Inertia\Inertia;

/**
 * The `error` and `success` messages that the callbacks of the Git providers (Webhook\{Github,Gitlab,Gitea})
 * put into the session on their redirect, as toasts of the next Svelte page. A message can hold text of the
 * remote server and a toast renders HTML, so it is escaped. Inertia keeps the toasts over a further redirect.
 */
trait FlashesSessionMessages
{
    protected function flashSessionMessages(): void
    {
        $toasts = [];
        foreach (['error' => 'Error', 'success' => 'Success'] as $type => $title) {
            $message = session($type);
            if (is_string($message) && $message !== '') {
                $toasts[] = ['type' => $type, 'title' => $title, 'description' => e($message)];
            }
        }
        if ($toasts !== []) {
            Inertia::flash('toasts', $toasts);
        }
    }
}
