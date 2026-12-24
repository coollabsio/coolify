@props([
    'action' => 'reopenDeployment',
    // The page of the deployment log (cluster pages), instead of the dialog that `action` opens.
    'href' => null,
    'label' => 'Deploying',
])

@php
    // Persistent affordance shown while a deploy/start is running. Re-opens the
    // in-page live-log dialog (services/databases, via $wire), or opens the log page (clusters), so the log is never lost.
    $deployingIndicatorClasses = 'inline-flex size-7 shrink-0 items-center justify-center rounded-md text-coollabs transition-colors hover:bg-neutral-100 dark:text-brand-light dark:hover:bg-white/[0.06]';
@endphp

<button type="button" x-on:click="{{ $href === null ? '$wire.'.$action.'()' : 'window.location.href = '.\Illuminate\Support\Js::from($href) }}" {{ $attributes->class($deployingIndicatorClasses) }}
    title="{{ $label }}… View the log" aria-label="{{ $label }}… View the log">
    <svg class="size-3.5 animate-spin" viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <circle cx="12" cy="12" r="9" stroke="currentColor" stroke-width="2.5" opacity="0.25" />
        <path d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" />
    </svg>
</button>
