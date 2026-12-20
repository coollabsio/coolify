<?php

return [
    /*
     * Forces one UI stack for every page that has both a Livewire and a Svelte (Inertia) version:
     * "livewire" or "svelte". Empty means each route uses its own default from Route::ui().
     * The default is Livewire. The interface that a user picks in Appearance (a cookie, App\Support\UiStack::COOKIE)
     * overrides it in that browser. ?ui=livewire or ?ui=svelte overrides both for that one request only.
     * A link on a Svelte page (an Inertia visit) opens the Svelte version.
     */
    'stack' => env('UI_STACK'),

    /*
     * Shows a small "Livewire" / "Svelte" pill on pages that have both versions, with a switch.
     */
    'hint' => (bool) env('UI_STACK_HINT', env('APP_ENV') === 'local'),
];
