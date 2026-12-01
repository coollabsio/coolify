@props([
    'onFile',
    'busy' => 'false',
    'message' => 'Select or drop a file here.',
    'hint' => null,
    'accept' => null,
])
{{-- Calls the Alpine method $onFile with the selected or dropped file. $busy is an Alpine expression that disables the zone. --}}
<label {{ $attributes->class('relative flex min-h-24 cursor-pointer flex-col items-center justify-center gap-1 rounded-lg border border-dashed border-neutral-300 bg-white p-4 text-center text-sm transition-colors has-[:focus-visible]:ring-1 has-[:focus-visible]:ring-accent dark:border-white/[0.12] dark:bg-white/[0.05]') }}
    x-data="{ dragging: false }"
    :class="{ 'pointer-events-none opacity-60': {{ $busy }}, 'border-coollabs! dark:border-brand!': dragging }"
    @dragover.prevent="dragging = true" @dragleave.prevent="dragging = false"
    @drop.prevent="dragging = false; {{ $onFile }}($event.dataTransfer.files[0])">
    <span>{{ $message }}</span>
    @if ($hint)
        <span class="text-[11px] text-neutral-500 dark:text-fg-faint">{{ $hint }}</span>
    @endif
    <input type="file" class="sr-only" :disabled="{{ $busy }}" @if ($accept) accept="{{ $accept }}" @endif
        @change="{{ $onFile }}($event.target.files[0]); $event.target.value = ''">
</label>
