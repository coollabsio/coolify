<?php

namespace App\Livewire\Settings;

use App\Services\FailedJobs;
use App\Services\GoWorkers;
use Illuminate\Contracts\View\View;
use Livewire\Component;

class Workers extends Component
{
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

    public function render(GoWorkers $workers, FailedJobs $failedJobs): View
    {
        return view('livewire.settings.workers', [...$workers->status(), 'failedJobs' => $failedJobs->latest()]);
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
