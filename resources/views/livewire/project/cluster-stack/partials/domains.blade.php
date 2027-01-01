@php
    // The internal addresses come first, like the internal DNS name of an application: every service, also a database.
    $internalRows = collect($services)->map(fn (array $service): array => [
        'host' => $service['service'].'.'.$stack->searchDomain(),
        'service' => $service['service'],
        'domainsHref' => $service['isDatabase'] ? null : $service['domainsHref'],
    ]);
    $publicRows = collect($services)
        ->reject(fn (array $service): bool => $service['isDatabase'])
        ->flatMap(fn (array $service): array => array_map(fn (string $domain): array => [
            'url' => $domain,
            'service' => $service['service'],
            'domainsHref' => $service['domainsHref'],
        ], $service['domains']));
    $exampleService = $services[0]['service'] ?? 'db';
@endphp

<div class="flex flex-col gap-6" x-data="{
    domainSearch: '',
    matchesDomainSearch(...values) {
        const query = this.domainSearch.trim().toLowerCase();
        return query === '' || values.some((value) => value.toLowerCase().includes(query));
    },
}">
    <x-application.settings-section id="cluster-stack-domains" title="Domains"
        description="The addresses of the services of this stack. Each service manages its own public domains." flush>
        <x-slot:actions>
            <div class="relative w-full sm:w-64">
                <x-reicon name="search"
                    class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                <input type="search" x-model="domainSearch" aria-label="Search domains"
                    class="input h-8! w-full pl-8! text-[13px]!" placeholder="Search domains" />
            </div>
        </x-slot:actions>

        <div class="data-table-header" style="grid-template-columns: minmax(0, 1fr) 9rem 4rem">
            <span>Domain</span>
            <span>Service</span>
            <span class="text-right">Actions</span>
        </div>
        <div class="data-table w-full">
            @foreach ($internalRows as $row)
                <div wire:key="cluster-stack-internal-{{ $row['service'] }}" class="env-table-item"
                    x-show="matchesDomainSearch(@js($row['host']), @js($row['service']))">
                    <div class="data-table-row" style="grid-template-columns: minmax(0, 1fr) 9rem 4rem">
                        <div class="flex min-w-0 items-center gap-2">
                            <span class="min-w-0 truncate text-[13px] text-black dark:text-fg" title="{{ $row['host'] }}">{{ $row['host'] }}</span>
                            <span class="shrink-0 cursor-help rounded border border-neutral-200 px-1.5 text-[11px] text-neutral-500 dark:border-white/10 dark:text-fg-dim"
                                tabindex="0" data-tooltip-wrap data-tooltip="Services of this stack reach this service by its name, {{ $row['service'] }}. Other applications in the cluster use this address, on every port. The stack DNS label sets it.">Internal</span>
                        </div>
                        <span class="truncate text-[13px] text-neutral-600 dark:text-fg-dim">{{ str($row['service'])->headline() }}</span>
                        <div class="flex items-center justify-end gap-1">
                            <x-table.row-actions label="Actions of {{ $row['host'] }}" panelClass="w-52!">
                                @can('update', $stack)
                                    <x-table.row-action x-on:click="$wire.showDnsLabelModal = true" aria-label="Edit the stack DNS label">
                                        Edit stack DNS label
                                    </x-table.row-action>
                                @endcan
                                @if ($row['domainsHref'] !== null)
                                    <x-table.row-action :href="$row['domainsHref']">Manage domains</x-table.row-action>
                                @endif
                            </x-table.row-actions>
                        </div>
                    </div>
                </div>
            @endforeach
            @foreach ($publicRows as $row)
                <div wire:key="cluster-stack-domain-{{ $row['service'] }}-{{ $loop->index }}-{{ md5($row['url']) }}" class="env-table-item"
                    x-show="matchesDomainSearch(@js($row['url']), @js($row['service']))">
                    <div class="data-table-row" style="grid-template-columns: minmax(0, 1fr) 9rem 4rem">
                        <a href="{{ $row['url'] }}" target="_blank" rel="noopener noreferrer"
                            class="min-w-0 truncate text-[13px] text-black underline-offset-2 hover:underline dark:text-fg" title="{{ $row['url'] }}">{{ $row['url'] }}</a>
                        <span class="truncate text-[13px] text-neutral-600 dark:text-fg-dim">{{ str($row['service'])->headline() }}</span>
                        <div class="flex items-center justify-end gap-1">
                            <x-table.row-actions label="Actions of {{ $row['url'] }}">
                                <x-table.row-action :href="$row['domainsHref']">Manage domains</x-table.row-action>
                            </x-table.row-actions>
                        </div>
                    </div>
                </div>
            @endforeach
        </div>
    </x-application.settings-section>

    @can('update', $stack)
        <x-modal-input title="Stack DNS label" :closeOutside="false" :wireIgnore="false" wireOpen="showDnsLabelModal">
                <x-slot:content><span class="hidden"></span></x-slot:content>
                <form wire:submit="saveDnsLabel" class="application-settings-form flex flex-col gap-4">
                    <x-callout type="warning" title="Changing the label changes every service address">
                        Every service of this stack gets a new address, for example
                        <span class="font-mono">{{ $exampleService }}.{{ $stack->searchDomain() }}</span> changes to the new label.
                        Update the applications that use the old addresses. Redeploy the stack after the change, so its services reach each other by their names again.
                    </x-callout>
                    <div class="flex flex-wrap items-end gap-2">
                        <span class="mb-2 font-mono text-xs text-neutral-500 dark:text-fg-faint">&lt;service&gt;.</span>
                        <div class="min-w-0 flex-1">
                            <x-forms.input id="dnsLabel" label="Stack DNS label" maxlength="50" required />
                        </div>
                        <span class="mb-2 font-mono text-xs text-neutral-500 dark:text-fg-faint">.coolify.internal</span>
                    </div>
                    <div class="flex justify-end pt-2">
                        <x-forms.button type="submit" isHighlighted wire:target="saveDnsLabel">Save</x-forms.button>
                    </div>
                </form>
            </x-modal-input>
    @endcan
</div>
