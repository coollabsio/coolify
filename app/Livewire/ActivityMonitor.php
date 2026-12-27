<?php

namespace App\Livewire;

use App\Enums\ProcessStatus;
use App\Events\ServiceStatusChanged;
use App\Models\Server;
use App\Models\Service;
use App\Models\User;
use Illuminate\Database\Eloquent\Model;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Spatie\Activitylog\Models\Activity;

class ActivityMonitor extends Component
{
    /**
     * Events that may be dispatched when an activity finishes. The event name comes from the
     * client, so application events must be listed here explicitly.
     */
    private const ALLOWED_EVENTS = [
        'activityFinished',
        'init',
        'prerequisitesInstalled',
        'sysboxInstalled',
        ServiceStatusChanged::class,
    ];

    public ?string $header = null;

    #[Locked]
    public $activityId = null;

    #[Locked]
    public $eventToDispatch = 'activityFinished';

    #[Locked]
    public $eventData = null;

    public $isPollingActive = false;

    public bool $fullHeight = false;

    /**
     * Set only on the server, after the policy check in hydrateActivity().
     */
    #[Locked]
    public $activity;

    public bool $showWaiting = true;

    public static $eventDispatched = false;

    protected $listeners = [
        'activityMonitor' => 'newMonitorActivity',
        'processDialogClosed' => 'clearActivity',
    ];

    public function newMonitorActivity(int $activityId, $eventToDispatch = 'activityFinished', $eventData = null, $header = null)
    {
        // Reset event dispatched flag for new activity
        self::$eventDispatched = false;

        $this->activityId = $activityId;
        $this->eventToDispatch = in_array($eventToDispatch, self::ALLOWED_EVENTS, true) ? $eventToDispatch : null;
        $this->eventData = $eventData;

        // Update header if provided
        if ($header !== null) {
            $this->header = $header;
        }

        $this->hydrateActivity();

        $this->isPollingActive = true;
    }

    public function clearActivity(): void
    {
        $this->activityId = null;
        $this->activity = null;
        $this->isPollingActive = false;
        $this->eventToDispatch = 'activityFinished';
        $this->eventData = null;
        self::$eventDispatched = false;
    }

    public function hydrateActivity()
    {
        if ($this->activityId === null) {
            $this->activity = null;

            return;
        }

        $activity = Activity::find($this->activityId);

        if (! $activity) {
            $this->activity = null;

            return;
        }

        $this->activity = $this->canReadActivity($activity) ? $activity : null;
    }

    /**
     * Activity output can contain secrets, so only users who can edit the resource that the
     * activity ran for (or its server) may read it. The policy uses the team of that resource,
     * not the session team.
     */
    private function canReadActivity(Activity $activity): bool
    {
        $user = auth()->user();
        if (! $user) {
            return false;
        }

        $subject = $activity->subject;
        if ($subject instanceof Model) {
            return $user->can('update', $subject);
        }

        // Service starts store the service uuid instead of a subject.
        $typeUuid = data_get($activity, 'properties.type_uuid');
        $service = filled($typeUuid) ? Service::where('uuid', $typeUuid)->first() : null;
        if ($service !== null && $this->ranForTeam($activity, $service->team()?->id)) {
            return $user->can('update', $service);
        }

        $serverUuid = data_get($activity, 'properties.server_uuid');
        $server = filled($serverUuid) ? Server::where('uuid', $serverUuid)->first() : null;

        // Fail closed: an activity without a resource or server cannot be authorized.
        return $server !== null && $this->ranForTeam($activity, $server->team_id) && $user->can('update', $server);
    }

    /**
     * The uuids stay in the activity after its resource or server is deleted, and another team can
     * then create one with the same uuid. A record found by uuid counts only when it belongs to the
     * team stored in the activity. A missing team id never matches, so it cannot become the root team (0).
     */
    private function ranForTeam(Activity $activity, mixed $teamId): bool
    {
        $activityTeamId = data_get($activity, 'properties.team_id');

        return is_numeric($activityTeamId) && is_numeric($teamId) && (int) $activityTeamId === (int) $teamId;
    }

    public function polling()
    {
        $this->hydrateActivity();
        $exit_code = data_get($this->activity, 'properties.exitCode');
        // A task that timed out or lost its worker fails without an exit code.
        if ($exit_code === null && data_get($this->activity, 'properties.status') === ProcessStatus::ERROR->value) {
            $this->isPollingActive = false;

            return;
        }
        if ($exit_code !== null) {
            $this->isPollingActive = false;
            if ($exit_code === 0) {
                if ($this->eventToDispatch !== null) {
                    if (str($this->eventToDispatch)->startsWith('App\\Events\\')) {
                        $causer_id = data_get($this->activity, 'causer_id');
                        $user = User::find($causer_id);
                        if ($user) {
                            $teamId = data_get($this->activity, 'properties.team_id')
                                ?? $user->currentTeam()?->id
                                ?? $user->teams->first()?->id;
                            if ($teamId !== null && ! self::$eventDispatched) {
                                $this->eventToDispatch::dispatch($teamId);
                                self::$eventDispatched = true;
                            }
                        }

                        return;
                    }
                    if (! self::$eventDispatched) {
                        if (filled($this->eventData)) {
                            $this->dispatch($this->eventToDispatch, $this->eventData);
                        } else {
                            $this->dispatch($this->eventToDispatch);
                        }
                        self::$eventDispatched = true;
                    }
                }
            }
        }
    }
}
