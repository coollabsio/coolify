<?php

namespace App\Actions\Changelog;

use App\Models\User;
use App\Services\ChangelogService;
use Carbon\Carbon;
use Illuminate\Support\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The entries of the What's new modal with the read state of the user: unread first, then the newest.
 * The Livewire modal (Livewire\SettingsDropdown) and its Svelte version (Web\WhatsNewController) use this action.
 */
class LoadChangelogEntries
{
    use AsAction;

    /**
     * @return Collection<int, object{tag_name: string, title: string, content: string, content_html: string, published_at: Carbon, is_read: bool}>
     */
    public function handle(User $user): Collection
    {
        return app(ChangelogService::class)->getEntriesForUser($user);
    }
}
