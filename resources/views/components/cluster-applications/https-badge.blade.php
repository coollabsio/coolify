@props(['certificate' => null])

@php
    $badge = \App\Support\ClusterDomains::httpsBadge($certificate);
    $classes = match ($badge['type']) {
        'active' => 'bg-success/10 text-success ring-success/20',
        'dns' => 'bg-warning/10 text-warning ring-warning/20',
        'failed' => 'bg-red-500/10 text-red-500 ring-red-500/20',
        'pending' => 'bg-neutral-500/10 text-neutral-500 ring-neutral-500/20',
    };
@endphp

<span role="img" aria-label="{{ $badge['label'] }}" data-tooltip="{{ $badge['tooltip'] }}" data-tooltip-wrap tabindex="0"
    {{ $attributes->class(['shrink-0 cursor-help rounded-md px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide ring-1', $classes]) }}>{{ $badge['label'] }}</span>
