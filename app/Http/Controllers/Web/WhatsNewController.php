<?php

namespace App\Http\Controllers\Web;

use App\Actions\Changelog\LoadChangelogEntries;
use App\Actions\Changelog\MarkChangelogAsRead;
use App\Http\Controllers\Controller;
use App\Jobs\PullChangelog;
use App\Models\UserChangelogRead;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Http\Response;

/**
 * The What's new modal of the account menu of the Svelte page shell (components/shell/WhatsNew/).
 * Livewire: App\Livewire\SettingsDropdown. Every signed-in user reads and marks the changelog for themselves.
 */
class WhatsNewController extends Controller
{
    /**
     * Livewire: openWhatsNewModal(), which renders the entries and the unread count.
     */
    public function index(Request $request): JsonResponse
    {
        $user = $request->user();

        return response()->json([
            'entries' => LoadChangelogEntries::run($user)->values(),
            'unreadCount' => $user->getUnreadChangelogCount(),
            'currentVersion' => 'v'.config('constants.coolify.version'),
            'canFetch' => isDev(),
        ]);
    }

    /**
     * Livewire: markAsRead($identifier).
     */
    public function markAsRead(Request $request): JsonResponse
    {
        $validated = $request->validate(['identifier' => ['required', 'string', 'max:255']]);

        return response()->json(['unreadCount' => MarkChangelogAsRead::run($request->user(), $validated['identifier'])]);
    }

    /**
     * Livewire: markAllAsRead().
     */
    public function markAllAsRead(Request $request): JsonResponse
    {
        return response()->json(['unreadCount' => MarkChangelogAsRead::run($request->user())]);
    }

    /**
     * Livewire: dismissAnnouncement() ("Got it", or "View full changelog"): the release highlights of the
     * installed version do not show again for this user.
     */
    public function dismissAnnouncement(Request $request): Response
    {
        if ($announcement = UserChangelogRead::currentAnnouncement()) {
            UserChangelogRead::markAsRead($request->user()->id, $announcement['identifier']);
        }

        return response()->noContent();
    }

    /**
     * Livewire: manualFetchChangelog(). Only on a development instance; elsewhere it does nothing, as there.
     */
    public function fetch(): JsonResponse|Response
    {
        if (! isDev()) {
            return response()->noContent();
        }

        try {
            PullChangelog::dispatch();

            return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => 'Changelog fetch initiated! Check back in a few moments.']]);
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e('Failed to fetch changelog: '.$e->getMessage())]], 500);
        }
    }
}
