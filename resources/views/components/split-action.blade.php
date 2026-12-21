{{-- anchored: position the menu with x-anchor, so it stays inside the screen when the
     button is not at the right edge (for example a card header that wraps on a phone). --}}
@props(['anchored' => false])

<div {{ $attributes->class(['split-action relative']) }} x-data="{ open: false }"
    x-effect="$dispatch('resource-actions-toggled', { open })" @click.outside="open = false"
    @keydown.escape.window="open = false">
    <button type="button" {{ $main->attributes->class(['split-action-main']) }}>
        {{ $main }}
    </button>
    @if ($slot->hasActualContent())
        <button type="button" class="split-action-caret" @click="open = !open" :aria-expanded="open"
            aria-haspopup="menu" aria-label="More actions">
            <span class="inline-flex transition-transform" :class="open && 'rotate-180'">
                <x-reicon name="chevron-down" class="size-3" />
            </span>
        </button>
        <div x-cloak x-show="open" x-transition.origin.top
            @if ($anchored) x-anchor.bottom-end.fixed.offset.4="$el.parentElement" @endif
            @class([
                'listbox-panel xl:min-w-60! xl:max-w-96!',
                'right-0! left-auto!' => ! $anchored,
                // Fixed position: 100% in the min-width of .listbox-panel is the screen width.
                'min-w-52!' => $anchored,
            ]) role="menu">
            {{ $slot }}
        </div>
    @endif
</div>
