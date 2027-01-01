@php
    $networkAliases = str($application->custom_network_aliases ?? '')
        ->explode(',')
        ->map(fn ($alias) => trim($alias))
        ->filter(fn ($alias) => $alias !== '')
        ->values();
    $exposedPorts = str($application->ports_exposes ?? '')
        ->explode(',')
        ->map(fn ($port) => trim($port))
        ->filter()
        ->implode(', ');
@endphp

<section id="internal-access-section" class="pt-5" wire:init="loadCurrentInternalHostname">
    <h3 class="mb-4 text-sm font-semibold text-black dark:text-fg">Internal access</h3>
    <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        @if ($currentInternalHostname)
            <x-forms.copy-input label="Internal hostname" :text="$currentInternalHostname" />
        @else
            <div class="w-full">
                <label for="{{ $this->getId() }}-internal-hostname" class="mb-1 flex items-center gap-1 text-sm font-medium text-black dark:text-white">Internal hostname</label>
                <input id="{{ $this->getId() }}-internal-hostname" type="text"
                    value="{{ $currentInternalHostnameLoaded ? 'No deployed container found' : 'Loading…' }}"
                    class="input input-with-copy-button bg-white dark:bg-coolgray-100 dark:read-only:bg-coolgray-100 dark:read-only:text-white"
                    readonly aria-live="polite">
            </div>
        @endif
        <x-forms.copy-input label="Docker network" :text="$application->destination->network" />
        <x-forms.copy-input label="Exposed ports" :text="$exposedPorts ?: 'None'" />
        <x-forms.copy-input label="Network aliases" :text="$networkAliases->isEmpty() ? 'None' : $networkAliases->implode(', ')" />
    </div>
    <div class="mt-4 flex flex-col gap-3 border-t border-neutral-200 pt-4 sm:flex-row sm:items-center sm:justify-between dark:border-white/[0.07]">
        <p class="text-sm text-neutral-500 dark:text-fg-dim">
            Internal hostnames are only reachable by resources connected to this Docker network.
        </p>
        <button type="button" class="button shrink-0"
            @click="$dispatch('open-networking-modal')">
            Edit networking
        </button>
    </div>
</section>
