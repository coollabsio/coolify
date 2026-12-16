<?php

return [
    /*
     * Forces one UI stack for every page that has both a Livewire and a Svelte (Inertia) version:
     * "livewire" or "svelte". Empty means each route uses its own default from Route::ui().
     * The default is Livewire. ?ui=livewire or ?ui=svelte overrides it for that one request only.
     * A link on a Svelte page (an Inertia visit) opens the Svelte version. Nothing is remembered,
     * so a full page load without ?ui= uses the default again.
     */
    'stack' => env('UI_STACK'),

    /*
     * Shows a small "Livewire" / "Svelte" pill on pages that have both versions, with a switch.
     */
    'hint' => (bool) env('UI_STACK_HINT', env('APP_ENV') === 'local'),
];
