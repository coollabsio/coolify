<?php

use App\Livewire\SettingsDropdown;
use App\Models\User;
use App\Services\ChangelogService;
use Illuminate\Support\Carbon;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Auth;
use Livewire\Livewire;

it('opens the changelog modal with its entries from the sidebar trigger', function () {
    $user = new User(['email' => 'test@example.com']);
    $user->id = 1;

    Auth::setUser($user);

    app()->instance(ChangelogService::class, new class extends ChangelogService
    {
        public function getEntriesForUser(User $user): Collection
        {
            return collect([
                (object) [
                    'tag_name' => 'v1.0.0',
                    'title' => 'Test Release',
                    'content' => 'Release notes',
                    'content_html' => '<p>Release notes</p>',
                    'published_at' => Carbon::parse('2026-05-01'),
                    'is_read' => false,
                ],
            ]);
        }

        public function getUnreadCountForUser(User $user): int
        {
            return 1;
        }
    });

    Livewire::test(SettingsDropdown::class, ['trigger' => 'changelog-sidebar'])
        ->call('openWhatsNewModal')
        ->assertNotDispatched('whats-new-opened')
        ->assertSee('Test Release');
});

it('opens the changelog modal when there are no entries', function () {
    $user = new User(['email' => 'test@example.com']);
    $user->id = 1;

    Auth::setUser($user);

    app()->instance(ChangelogService::class, new class extends ChangelogService
    {
        public function getEntriesForUser(User $user): Collection
        {
            return collect();
        }

        public function getUnreadCountForUser(User $user): int
        {
            return 0;
        }
    });

    Livewire::test(SettingsDropdown::class, ['trigger' => 'account-menu'])
        ->call('openWhatsNewModal')
        ->assertSet('showWhatsNewModal', true);
});

it('does not load or render the changelog until the modal opens', function () {
    $user = new User(['email' => 'test@example.com']);
    $user->id = 1;

    Auth::setUser($user);

    $service = new class extends ChangelogService
    {
        public int $entryLoads = 0;

        public function getEntriesForUser(User $user): Collection
        {
            $this->entryLoads++;

            return collect([
                (object) [
                    'tag_name' => 'v1.0.0',
                    'title' => 'Test Release',
                    'content' => 'Release notes',
                    'content_html' => '<p>Release notes</p>',
                    'published_at' => Carbon::parse('2026-05-01'),
                    'is_read' => false,
                ],
            ]);
        }

        public function getUnreadCountForUser(User $user): int
        {
            return 1;
        }
    };
    app()->instance(ChangelogService::class, $service);

    $component = Livewire::test(SettingsDropdown::class, ['trigger' => 'account-menu'])
        ->assertDontSee('Test Release')
        ->assertDontSee('Release notes');

    expect($service->entryLoads)->toBe(0);

    $component->call('openWhatsNewModal')->assertSee('Test Release');

    expect($service->entryLoads)->toBe(1);
});
