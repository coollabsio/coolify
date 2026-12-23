{{-- Inline handler: write window.URL, because a bare URL resolves to document.URL here.
     A small pill on pages that have a Livewire and a Svelte (Inertia) version (Route::ui):
     it shows which version renders and switches to the other one for this request (?ui=).
     Shown when config('ui.hint') is on (local installs only). The parity check hides it. --}}
@php
    $uiRoute = request()->route();
    $uiStack = match (true) {
        ! config('ui.hint') => null,
        $uiRoute?->getAction('ui') !== null => \App\Support\UiStack::for(request(), $uiRoute),
        // Fortify views (FortifyServiceProvider::authView).
        (bool) request()->attributes->get(\App\Support\UiStack::HAS_TWO_STACKS_ATTRIBUTE) => \App\Support\UiStack::forRequest(request()),
        default => null,
    };
    $otherStack = $uiStack === \App\Support\UiStack::SVELTE ? \App\Support\UiStack::LIVEWIRE : \App\Support\UiStack::SVELTE;
@endphp
@if ($uiStack)
    <a href="#" data-ui-stack-hint
        onclick="event.preventDefault(); const url = new window.URL(window.location.href); url.searchParams.set('ui', '{{ $otherStack }}'); window.location.href = url.href;"
        title="Rendered with {{ $uiStack === 'svelte' ? 'Svelte' : 'Livewire' }}. Click to open the {{ $otherStack === 'svelte' ? 'Svelte' : 'Livewire' }} version."
        class="fixed bottom-3 left-1/2 z-40 inline-flex h-6 -translate-x-1/2 items-center gap-1.5 rounded-full border border-black/[0.08] bg-white/95 px-2.5 text-[11px] font-medium text-neutral-600 shadow-sm backdrop-blur transition-colors duration-150 hover:text-black hover:no-underline dark:border-hairline dark:bg-panel/95 dark:text-fg-dim dark:hover:text-fg">
        <span @class([
            'size-1.5 rounded-full',
            'bg-brand' => $uiStack === 'svelte',
            'bg-neutral-400 dark:bg-neutral-500' => $uiStack !== 'svelte',
        ])></span>
        {{ $uiStack === 'svelte' ? 'Svelte' : 'Livewire' }}
        <span class="text-neutral-400 dark:text-fg-faint">· switch</span>
    </a>
@endif
