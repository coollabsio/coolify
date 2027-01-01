<div wire:poll.10000ms class="flex items-center gap-1">
    <x-status-summary :status="$status" :title="$resource instanceof \App\Models\NodeStack ? 'Stack status' : 'Application status'" />
</div>
