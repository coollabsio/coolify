<?php

namespace App\Actions\Team;

use App\Models\Team;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Which banners and popups of the page shell a team sees. The Livewire shell (App\Livewire\LayoutPopups)
 * and the Svelte shell (the `popups` prop of HandleInertiaRequests) both use it. Every member of the
 * team sees them; the dismissals are stored in the browser (localStorage).
 */
class LoadLayoutPopups
{
    use AsAction;

    /**
     * @return array{isDevelopment: bool, realtimeWarning: bool, sponsorship: bool, subscriptionPastDue: bool, serverOverflow: bool, notificationReminder: bool}
     */
    public function handle(Team $team): array
    {
        return [
            'isDevelopment' => isDev(),
            'realtimeWarning' => ! isCloud(),
            'sponsorship' => (isDev() || instanceSettings()->is_sponsorship_popup_enabled) && ! isCloud(),
            'subscriptionPastDue' => (bool) $team->subscriptionPastOverDue(),
            'serverOverflow' => $team->serverOverflow(),
            'notificationReminder' => ! $team->isAnyNotificationEnabled(),
        ];
    }
}
