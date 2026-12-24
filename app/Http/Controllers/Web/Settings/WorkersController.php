<?php

namespace App\Http\Controllers\Web\Settings;

use App\Http\Controllers\Controller;
use App\Services\GoWorkers;
use Illuminate\Http\RedirectResponse;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the Workers settings page (Livewire\Settings\Workers). Only an instance admin opens it.
 */
class WorkersController extends Controller
{
    public function show(GoWorkers $workers): Response|RedirectResponse
    {
        if (! isInstanceAdmin()) {
            return redirect()->route('dashboard');
        }

        return Inertia::render('Settings/Workers', [
            'title' => 'Workers | Coolify',
            'workers' => $workers->status(),
        ]);
    }
}
