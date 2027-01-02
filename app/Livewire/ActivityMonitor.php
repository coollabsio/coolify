<?php

namespace App\Livewire;

use App\Actions\CoolifyTask\AuthorizeActivityRead;
use App\Enums\ProcessStatus;
use App\Events\ServiceStatusChanged;
use App\Models\User;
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
     * Activity output can contain secrets: see AuthorizeActivityRead.
     */
    private function canReadActivity(Activity $activity): bool
    {
        return AuthorizeActivityRead::run(auth()->user(), $activity);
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
