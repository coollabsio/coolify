<div wire:poll.10000ms="refreshStatus" class="flex items-center gap-1">
    @php($displayStatus = $selectedResource?->status ?? $service->status)
    <x-status-summary :stop-progress="$stopProgress" :status="$displayStatus" :title="$selectedResource ? 'Resource status' : 'Service status'"
        :container-name="$selectedResource ? 'Container' : 'Containers'" />
    @if ($selectedResource)
        <x-application.restart-limit-warning :application="$selectedResource" />
    @endif
</div>
