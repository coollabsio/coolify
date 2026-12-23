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

    // Absolute path to the optional, read-only Svelte project summary helper.
    'go_web_projects' => env('COOLIFY_GO_WEB_PROJECTS'),

    /*
     * Shows a small "Livewire" / "Svelte" pill on pages that have both versions, with a switch. Only on local
     * (development) installs: production never shows it. UI_STACK_HINT=false hides it on a local install too.
     */
    'hint' => env('APP_ENV') === 'local' && (bool) env('UI_STACK_HINT', true),
];
