@props(['name' => null, 'type' => 'key-exchange'])

@php
    $badge = \App\Support\PostQuantum::badge($name, $type);
    $status = $badge['label'] ?? null;
    $color = $badge['type'] ?? null;
@endphp

@if ($status === null)
    <span class="text-xs text-neutral-400 dark:text-fg-faint">Unknown</span>
@else
    <span class="inline-flex min-w-0 items-center gap-2">
        <x-status-badge :label="$status" :type="$color" />
        <span class="truncate font-mono text-xs text-neutral-500 dark:text-fg-dim">{{ $name }}</span>
    </span>
@endif
