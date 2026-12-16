<?php

namespace App\Http\Controllers\Web;

use App\Http\Controllers\Controller;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the Appearance page (Livewire\Profile\Appearance). Every setting lives in the
 * browser (localStorage), so the page needs no data. Like the Livewire component, any logged-in user can open it.
 */
class AppearanceController extends Controller
{
    public function show(): Response
    {
        return Inertia::render('Profile/Appearance', [
            'title' => 'Appearance | Coolify',
        ]);
    }
}
