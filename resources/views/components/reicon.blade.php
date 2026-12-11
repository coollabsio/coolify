@props(['name'])

@php
    // The glyphs live in App\Support\Reicons and load from one cached sprite.
    // 'danger' is the shield-alert glyph in the error color, for Danger Zone menu items.
    $isDanger = $name === 'danger';
    $icon = $isDanger ? 'shield-alert' : $name;
@endphp

<svg {{ $attributes->class(['size-4', 'text-error' => $isDanger]) }} viewBox="0 0 24 24" fill="none"
    xmlns="http://www.w3.org/2000/svg" aria-hidden="true">
    <use href="{{ \App\Support\Reicons::spriteUrl() }}#{{ $icon }}"></use>
</svg>
