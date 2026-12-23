<?php

namespace App\Actions\Subscription;

use App\Models\Team;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Records a user-triggered subscription change of a team (Subscription page: Livewire\Subscription\Actions and
 * Web\Subscription\SubscriptionController).
 */
class AuditSubscriptionChange
{
    use AsAction;

    /**
     * @param  array<string, mixed>  $context
     */
    public function handle(Team $team, string $action, array $context = []): void
    {
        auditLog("ui.subscription.{$action}", [
            'team_id' => $team?->id,
            'resource' => 'subscription',
            'subscription_id' => $team?->subscription?->id,
            'team_name' => $team?->name,
            ...$context,
        ]);
    }
}
