<?php

// Pest treats the flat pair as a call to Livewire::svelte() once a worker loads the facade alias.
dataset('ui stacks', [
    'Classic' => ['livewire'],
    'New' => ['svelte'],
]);
