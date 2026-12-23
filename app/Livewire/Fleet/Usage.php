<?php

namespace App\Livewire\Fleet;

use App\Services\Dashboard\FleetUsageRows;
use Illuminate\Contracts\View\View;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Url;
use Livewire\Component;

/**
 * The Usage tab of the dashboard (rows from FleetUsageRows, shared with Web\Fleet\UsageController). The first render
 * reads only the database and the last Sentinel report. loadLive() then reads over SSH the servers whose Sentinel
 * does not send its usage in the report. Live values are on the Metrics page.
 */
class Usage extends Component
{
    public const STATUSES = FleetUsageRows::STATUSES;

    #[Url(except: '')]
    public string $search = '';

    /**
     * Untyped, like in Backups: a malformed URL or request value must not fail the page.
     *
     * @var list<string> Keys of self::STATUSES.
     */
    #[Url(except: [])]
    public $statuses = [];

    /**
     * Values read over SSH, keyed by server UUID, with the Unix time of the read. A value is null when its read failed.
     *
     * @var array<string, array{summary: ?array<string, mixed>, hostUsage: ?array<string, mixed>, at: int}>
     */
    #[Locked]
    public array $live = [];

    #[Locked]
    public bool $liveLoaded = false;

    /** Runs on every request, so a user who lost access to the whole team, or switched teams, sees no servers. */
    public function boot(): void
    {
        FleetUsageRows::authorize(auth()->user(), currentTeam());
    }

    public function updated(): void
    {
        $this->statuses = FleetUsageRows::statuses($this->statuses);
    }

    public function toggleStatus(string $status): void
    {
        if (! array_key_exists($status, self::STATUSES)) {
            return;
        }

        $this->statuses = in_array($status, $this->statuses, true)
            ? array_values(array_diff($this->statuses, [$status]))
            : [...$this->statuses, $status];
    }

    public function resetFilters(): void
    {
        $this->statuses = [];
    }

    public function loadLive(): void
    {
        $this->live = FleetUsageRows::readLive();
        $this->liveLoaded = true;
    }

    public function render(): View
    {
        $this->updated();

        return view('livewire.fleet.usage', FleetUsageRows::rows(auth()->user(), $this->search, $this->statuses, $this->live, $this->liveLoaded));
    }
}
