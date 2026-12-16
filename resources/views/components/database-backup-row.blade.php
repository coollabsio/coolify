{{-- A row of a database backup schedule in the backups table of a service stack or a Compose application.
     The slot is the last cell. --}}
@props(['backup', 'teamId'])

@php
    $latestExecution = $backup->latest_log;
    $status = $latestExecution?->status;
    if (! $backup->enabled && $status !== 'running') {
        $status = null;
    }
    $statusLabel = match ($status) {
        'running' => 'In progress',
        'success' => 'Success',
        'failed' => 'Failed',
        default => $backup->enabled ? 'Waiting' : 'Disabled',
    };
    $statusType = match ($status) {
        'running' => 'warning',
        'success' => 'success',
        'failed' => 'error',
        default => 'neutral',
    };
    $rowId = 'database:'.$backup->id;
    $databaseS3s = ($backup->s3Storages->isNotEmpty() ? $backup->s3Storages : collect([$backup->s3])->filter())->where('team_id', $teamId);
    $databaseS3Tooltip = ! $backup->save_s3 ? 'S3 storage: Not configured' : ($databaseS3s->isNotEmpty() ? 'S3 storage: '.$databaseS3s->map(fn ($s3) => $s3->name.' ('.($s3->isS3() ? 'bucket: '.$s3->bucket : $s3->type->label()).')')->join(', ') : 'S3 storage: Unavailable');
@endphp
<div wire:key="database-backup-{{ $backup->uuid }}"
    x-show="isVisible(@js($rowId))"
    x-bind:style="{ order: backupOrder(@js($rowId)) }"
    wire:click="openSchedule('{{ $backup->uuid }}')"
    wire:keydown.enter="openSchedule('{{ $backup->uuid }}')" role="button" tabindex="0"
    {{ $attributes->class('data-table-row backup-table-grid cursor-pointer text-left text-[13px] text-neutral-700 dark:text-fg-dim') }}>
    <span class="min-w-0 truncate">
        <span class="font-medium text-neutral-950 dark:text-fg">{{ $backup->database->human_name ?: $backup->database->name }}</span>
        @if ($backup->database->is_removed_from_compose)
            <span class="block truncate text-xs text-warning"
                title="This database is no longer in the Compose file, so its backups are disabled.">Removed from Compose file</span>
        @endif
    </span>
    <span class="min-w-0">
        <span role="button" tabindex="0" class="table-filter-value"
            title="Filter by Database"
            x-on:click.prevent.stop="typeFilter = typeFilter === 'database' ? 'all' : 'database'"
            x-on:keydown.enter.prevent.stop="$el.click()">Database</span>
    </span>
    <span>{{ $backup->frequency }}</span>
    <span><x-status-badge :status="$statusLabel" :type="$statusType" /></span>
    <span class="min-w-0">
        <x-backup-s3-storage :enabled="$backup->save_s3" :names="$databaseS3s->pluck('name')" :tooltip="$databaseS3Tooltip" />
    </span>
    <span>{{ $latestExecution?->finished_at?->diffForHumans() ?? ($status === 'running' ? 'Running now' : 'Never') }}</span>
    {{ $slot }}
</div>
