<?php

namespace App\Livewire\Settings;

use App\Services\FailedJobs;
use App\Services\GoWorkers;
use Illuminate\Contracts\View\View;
use Illuminate\Pagination\LengthAwarePaginator;
use Livewire\Attributes\Url;
use Livewire\Component;
use Livewire\WithPagination;

class Workers extends Component
{
    use WithPagination;

    /** The open list. The view opens the running jobs for an unknown one. */
    #[Url(except: 'running')]
    public string $tab = 'running';

    public int $perPage = 10;

    public int $queuedPerPage = 10;

    public int $delayedPerPage = 10;

    public int $schedulePerPage = 10;

    public ?string $selectedFailedJob = null;

    public bool $failedJobOpen = false;

    public function mount()
    {
        if (! isInstanceAdmin()) {
            return redirect()->route('dashboard');
        }
    }

    /**
     * Each poll renders again, also after the user lost the role.
     */
    public function hydrate(): void
    {
        abort_unless(isInstanceAdmin(), 403);
    }

    public function updatedPerPage(): void
    {
        $this->resetPage();
    }

    public function updatedQueuedPerPage(): void
    {
        $this->resetPage('queuedPage');
    }

    public function updatedDelayedPerPage(): void
    {
        $this->resetPage('delayedPage');
    }

    public function updatedSchedulePerPage(): void
    {
        $this->resetPage('schedulePage');
    }

    public function render(GoWorkers $workers, FailedJobs $failedJobs): View
    {
        $status = $workers->status();
        foreach (['perPage', 'queuedPerPage', 'delayedPerPage', 'schedulePerPage'] as $size) {
            $this->{$size} = max(1, min(100, $this->{$size}));
        }

        $selected = $this->failedJobOpen && $this->selectedFailedJob !== null ? $failedJobs->find($this->selectedFailedJob) : null;
        $this->failedJobOpen = $selected !== null;

        return view('livewire.settings.workers', [
            'selected' => $selected,
            ...$status,
            'queuedJobs' => $this->paginated($status['queued_jobs'], $this->queuedPerPage, 'queuedPage'),
            'delayedJobs' => $this->paginated($status['delayed_jobs'], $this->delayedPerPage, 'delayedPage'),
            'scheduledEvents' => $this->paginated($status['schedule'], $this->schedulePerPage, 'schedulePage'),
            'failedJobs' => $this->paginated($failedJobs->latest(), $this->perPage, 'page'),
        ]);
    }

    /**
     * @param  list<array<string, mixed>>  $jobs
     */
    private function paginated(array $jobs, int $perPage, string $pageName): LengthAwarePaginator
    {
        // The list can get shorter while the page is open.
        $page = max(1, min((int) $this->getPage($pageName), (int) ceil(count($jobs) / $perPage)));
        if ($page !== $this->getPage($pageName)) {
            $this->setPage($page, $pageName);
        }

        return new LengthAwarePaginator(array_slice($jobs, ($page - 1) * $perPage, $perPage), count($jobs), $perPage, $page);
    }

    public function pauseWorker(string $host, GoWorkers $workers): void
    {
        $workers->setPaused($host, true, 'ui')
            ? $this->dispatch('success', 'The worker finishes its running jobs and takes no new one.')
            : $this->dispatch('error', 'Worker not found.');
    }

    public function continueWorker(string $host, GoWorkers $workers): void
    {
        $workers->setPaused($host, false, 'ui')
            ? $this->dispatch('success', 'The worker takes new jobs again.')
            : $this->dispatch('error', 'Worker not found.');
    }

    public function showFailedJob(string $uuid): void
    {
        $this->selectedFailedJob = $uuid;
        $this->failedJobOpen = true;
    }

    public function retryFailedJob(string $uuid, FailedJobs $failedJobs): void
    {
        $failedJobs->retry($uuid, 'ui')
            ? $this->dispatch('success', 'The job is in the queue again.')
            : $this->dispatch('error', 'Failed job not found.');
    }

    public function deleteFailedJob(string $uuid, FailedJobs $failedJobs): void
    {
        $failedJobs->delete($uuid, 'ui')
            ? $this->dispatch('success', 'Failed job deleted.')
            : $this->dispatch('error', 'Failed job not found.');
    }

    /**
     * The two largest units of a time, for example "1h 5m". Same as formatDuration() of pages/Settings/Workers.svelte.
     */
    public function formatDuration(int $seconds): string
    {
        $seconds = max(0, $seconds);
        $parts = [];
        foreach (['d' => 86400, 'h' => 3600, 'm' => 60, 's' => 1] as $unit => $size) {
            if ($parts !== [] || $seconds >= $size || $unit === 's') {
                $parts[] = intdiv($seconds, $size).$unit;
                $seconds %= $size;
            }
        }

        return implode(' ', array_slice($parts, 0, 2));
    }
}
