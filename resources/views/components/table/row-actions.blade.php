{{-- Row action menu for tables: a "..." icon button at the far right of the row.
     Put <x-table.row-action> items in the default slot. Put destructive items in
     the danger slot: they show in red, below a divider. A click on any item
     closes the menu, also when the item opens a modal.
     With `button`, the trigger is a button with the label, for the header of a section. --}}
@props([
    'label' => 'Actions',
    // Wider menus for items with a description line.
    'panelClass' => 'w-44!',
    'button' => false,
])

<x-table.dropdown :panel-class="$panelClass" role="menu">
    <x-slot:trigger>
        @if ($button)
            <button type="button" class="button gap-1.5" aria-haspopup="menu" :aria-expanded="open">
                {{ $label }}
                <span class="inline-flex transition-transform" :class="open && 'rotate-180'">
                    <x-reicon name="chevron-down" class="size-3 opacity-55" />
                </span>
            </button>
        @else
            <button type="button" class="icon-button" title="{{ $label }}" aria-label="{{ $label }}"
                aria-haspopup="menu" :aria-expanded="open">
                <x-reicon name="dots-horizontal" class="size-4" />
            </button>
        @endif
    </x-slot:trigger>
    <div class="contents" @click="if ($event.target.closest('[role=menuitem]')) close()">
        {{ $slot }}
        @if (isset($danger) && $danger->hasActualContent())
            @if ($slot->hasActualContent())
                <div class="my-1 border-t border-neutral-200 dark:border-white/[0.08]"></div>
            @endif
            <div class="row-actions-danger contents">
                {{ $danger }}
            </div>
        @endif
    </div>
</x-table.dropdown>
