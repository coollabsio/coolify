<?php

namespace App\Actions\Changelog;

use App\Models\User;
use App\Services\ChangelogService;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Marks one changelog entry (by its tag name), or every entry when the identifier is null, as read for the user.
 * Used by Livewire\SettingsDropdown and Web\WhatsNewController.
 */
class MarkChangelogAsRead
{
    use AsAction;

    /**
     * @return int The unread count of the user afterwards.
     */
    public function handle(User $user, ?string $identifier = null): int
    {
        $changelog = app(ChangelogService::class);

        if ($identifier === null) {
            $changelog->markAllAsReadForUser($user);
        } else {
            $changelog->markAsReadForUser($identifier, $user);
        }

        return $user->getUnreadChangelogCount();
    }
}
