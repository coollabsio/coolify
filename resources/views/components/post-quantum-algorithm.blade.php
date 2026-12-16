@props(['name' => null, 'type' => 'key-exchange'])

@php
    use App\Support\PostQuantum;

    [$status, $color] = match (true) {
        PostQuantum::isPostQuantum($name) === null => [null, null],
        PostQuantum::isPostQuantum($name) => ['Post quantum', 'success'],
        $type === 'key-exchange' => ['Classical', 'warning'],
        $type === 'certificate' && PostQuantum::isInterimCertificate($name) => ['Interim', 'neutral'],
        $type === 'certificate' => ['Classical', 'warning'],
        default => ['Classical', 'neutral'],
    };
@endphp

@if ($status === null)
    <span class="text-xs text-neutral-400 dark:text-fg-faint">Unknown</span>
@else
    <span class="inline-flex min-w-0 items-center gap-2">
        <x-status-badge :label="$status" :type="$color" />
        <span class="truncate font-mono text-xs text-neutral-500 dark:text-fg-dim">{{ $name }}</span>
    </span>
@endif
