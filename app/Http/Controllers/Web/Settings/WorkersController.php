<?php

namespace App\Http\Controllers\Web\Settings;

use App\Http\Controllers\Controller;
use App\Services\FailedJobs;
use App\Services\GoWorkers;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the Workers settings page (Livewire\Settings\Workers). Only an instance admin opens it.
 */
class WorkersController extends Controller
{
    public function show(GoWorkers $workers, FailedJobs $failedJobs): Response|RedirectResponse
    {
        if (! isInstanceAdmin()) {
            return redirect()->route('dashboard');
        }

        return Inertia::render('Settings/Workers', [
            'title' => 'Workers | Coolify',
            'workers' => $workers->status(),
            'failedJobs' => $failedJobs->latest(),
        ]);
    }

    public function pause(string $host, GoWorkers $workers): JsonResponse
    {
        $this->authorize('update', instanceSettings());
        abort_unless($workers->setPaused($host, true, 'ui'), 404, 'Worker not found.');

        return $this->done('The worker finishes its running jobs and takes no new one.');
    }

    public function continue(string $host, GoWorkers $workers): JsonResponse
    {
        $this->authorize('update', instanceSettings());
        abort_unless($workers->setPaused($host, false, 'ui'), 404, 'Worker not found.');

        return $this->done('The worker takes new jobs again.');
    }

    public function failedJob(string $uuid, FailedJobs $failedJobs): JsonResponse
    {
        $this->authorize('view', instanceSettings());

        return response()->json($failedJobs->find($uuid) ?? abort(404, 'Failed job not found.'));
    }

    public function retryFailedJob(string $uuid, FailedJobs $failedJobs): JsonResponse
    {
        $this->authorize('update', instanceSettings());
        abort_unless($failedJobs->retry($uuid, 'ui'), 404, 'Failed job not found.');

        return $this->done('The job is in the queue again.');
    }

    public function deleteFailedJob(string $uuid, FailedJobs $failedJobs): JsonResponse
    {
        $this->authorize('update', instanceSettings());
        abort_unless($failedJobs->delete($uuid, 'ui'), 404, 'Failed job not found.');

        return $this->done('Failed job deleted.');
    }

    private function done(string $message): JsonResponse
    {
        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => $message]]);
    }
}
