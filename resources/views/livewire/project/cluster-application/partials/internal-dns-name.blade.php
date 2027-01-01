@php
    $kind = $workload->kindLabel();
@endphp

<x-application.settings-section id="cluster-application-internal-dns-name" title="Internal DNS name"
    helper="The name that other applications in the cluster use to reach this {{ $kind }}. A change applies right away, without a redeploy.">
    @if (blank($workload->internal_dns_name))
        <p class="text-sm text-neutral-500 dark:text-fg-dim">
            The internal DNS name is assigned when the {{ $kind }} is placed on a server.
        </p>
    @else
        <form wire:submit="saveInternalDnsName" class="flex flex-col gap-3">
            <div class="flex flex-wrap items-end gap-2">
                <div class="min-w-0 flex-1">
                    <x-forms.input id="internalDnsName" label="Internal DNS name" maxlength="63" required
                        canGate="update" :canResource="$workload" />
                </div>
                <span class="mb-2 font-mono text-xs text-neutral-500 dark:text-fg-faint">{{ \App\Actions\Node\RenameNodeWorkloadDnsName::SUFFIX }}</span>
                @can('update', $workload)
                    <x-forms.button type="submit" wire:target="saveInternalDnsName">Save</x-forms.button>
                @endcan
            </div>
            <p class="text-xs text-neutral-500 dark:text-fg-dim">
                Applications that connect to <span class="font-mono">{{ $workload->internal_dns_name }}{{ \App\Actions\Node\RenameNodeWorkloadDnsName::SUFFIX }}</span>
                must use the new name after a change.
                @if ($workload->stack !== null && filled($workload->stack_service))
                    The stack address <span class="font-mono">{{ strtolower((string) $workload->stack_service) }}.{{ $workload->stack->searchDomain() }}</span> does not change.
                @endif
            </p>
        </form>
    @endif
</x-application.settings-section>
