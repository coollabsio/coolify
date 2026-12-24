<div>
    <x-application.settings-section id="move-to-cluster-section" title="Move to cluster"
        helper="Create this resource on a cluster with its settings and data, then stop it here. It stays stopped for 7 days, so you can move it back.">
        <x-slot:badges>
            <x-experimental-icon class="self-center" />
        </x-slot:badges>

        @if ($move !== null && in_array($move->status, [\App\Models\ClusterMove::RUNNING, \App\Models\ClusterMove::COMPLETED], true))
            <div class="flex flex-col gap-3">
                @if ($move->isRunning())
                    {{-- A new element starts the poll: Livewire does not start a wire:poll added to an existing element. --}}
                    <div wire:poll.3s wire:key="move-poll-{{ $move->id }}" class="hidden"></div>
                    <x-callout type="info" title="The move runs">
                        Step: {{ str($move->step)->replace('_', ' ') }}. The downtime starts when the v4 resource stops.
                    </x-callout>
                @else
                    <x-callout type="success" title="Moved to the cluster">
                        The v4 resource is stopped.
                        @if ($move->hasActiveForward())
                            Coolify deletes it and its volumes when the DNS records of the domains point to the cluster, or
                            when you stop forwarding, at the latest on {{ $move->deletesAt()?->toDateString() }}.
                        @else
                            Coolify deletes it and its volumes {{ $move->deletesAt()?->diffForHumans() }}.
                        @endif
                    </x-callout>
                @endif

                @if ($move->stack !== null)
                    <div>
                        <a class="button" wire:navigate
                            href="{{ route('project.cluster-stack.show', ['project_uuid' => $move->stack->project?->uuid, 'environment_uuid' => $move->stack->environment?->uuid, 'stack_uuid' => $move->stack->uuid]) }}">Open the cluster stack</a>
                    </div>
                @elseif ($move->workload !== null)
                    <div>
                        <a class="button" wire:navigate
                            href="{{ route('project.cluster-application.show', ['project_uuid' => $move->workload->project?->uuid, 'environment_uuid' => $move->workload->environment?->uuid, 'workload_uuid' => $move->workload->uuid]) }}">Open the cluster resource</a>
                    </div>
                @endif

                @if ($dns !== null)
                    @php($missing = collect($dns['hostnames'])->filter(fn ($hostname) => $hostname['missing'] !== []))
                    @if ($missing->isNotEmpty())
                        <x-callout type="warning" title="Change these DNS records">
                            Point each domain to the ingress servers of the cluster, with an A or AAAA record for each address:
                            <ul class="mt-1 list-disc pl-5">
                                @foreach ($missing as $hostname)
                                    <li><code>{{ $hostname['hostname'] }}</code> → {{ implode(', ', $hostname['missing']) }}</li>
                                @endforeach
                            </ul>
                        </x-callout>
                    @endif
                @endif

                @if (filled($move->lost_settings))
                    <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                        Not moved: {{ implode(', ', $move->lost_settings) }}.
                    </p>
                @endif

                @if ($move->hasActiveForward())
                    <x-callout type="info" title="The v4 proxy forwards the domains">
                        Clients with an old DNS answer still reach the cluster through the proxy of the v4 server. The forward ends when every domain points only to the cluster, at the earliest {{ \App\Services\ClusterMove\ClusterMoveForward::MINIMUM_HOURS }} hours after the move, or when the v4 resource is deleted.
                        A domain behind the Cloudflare proxy never points to the cluster in DNS: click Stop forwarding when you changed its record.
                    </x-callout>
                    <div class="flex justify-end">
                        <x-modal-confirmation title="Stop forwarding?" buttonTitle="Stop forwarding" submitAction="stopForwarding"
                            :actions="['The proxy of the v4 server no longer sends the domains to the cluster.', 'Clients that still use the address of the v4 server get an error until their DNS answer expires.', 'Coolify no longer waits for the DNS change, and deletes the v4 resource '.(($move->purge_after?->isPast() ?? false) ? 'within the next hour.' : 'on '.$move->purge_after?->toDateString().'.')]"
                            :confirmWithText="false" :confirmWithPassword="false" step2ButtonText="Stop forwarding" />
                    </div>
                @endif

                <pre class="max-h-60 overflow-auto rounded bg-neutral-100 p-2 text-xs dark:bg-white/[0.04]">{{ $move->log }}</pre>

                @if ($move->canMoveBack())
                    <div class="flex justify-end">
                        <x-modal-confirmation title="Move back?" buttonTitle="Move back" submitAction="moveBack"
                            :actions="['The v4 resource starts again with its data as it was before the move.', 'The cluster resource stops, and the domains go back to the v4 resource.', 'Data written on the cluster after the move is not copied back.']"
                            :confirmWithText="false" :confirmWithPassword="false" step2ButtonText="Move back" />
                    </div>
                @endif
            </div>
        @else
            @if ($move?->status === \App\Models\ClusterMove::FAILED)
                <x-callout type="danger" title="The last move failed">
                    {{ $move->error }}
                    @if ($move->stack !== null)
                    <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                        Cluster stack:
                        <a class="underline" wire:navigate
                            href="{{ route('project.cluster-stack.show', ['project_uuid' => $move->stack->project?->uuid, 'environment_uuid' => $move->stack->environment?->uuid, 'stack_uuid' => $move->stack->uuid]) }}">{{ $move->stack->name }}</a>
                    </p>
                @elseif ($move->workload !== null)
                        The cluster resource {{ $move->workload->name }} stays; delete it before you try again.
                    @endif
                </x-callout>
            @endif

            @if ($clusterOptions === [])
                <x-empty size="sm" title="No clusters" description="Create a cluster with at least one server first."
                    icon-name="servers" />
            @else
                <div class="grid gap-4 md:grid-cols-3">
                    <x-forms.listbox id="clusterId" htmlId="move-to-cluster-cluster" label="Cluster" :options="$clusterOptions" live portal />
                    <x-forms.listbox id="environmentId" htmlId="move-to-cluster-environment" label="Project and environment"
                        :options="$environmentOptions" live portal searchable />
                    <x-forms.listbox id="nodeId" htmlId="move-to-cluster-node" label="Server" :options="$nodeOptions" live portal />
                </div>

                @if ($reasons !== null && $reasons !== [])
                    <x-callout type="danger" title="This resource cannot move" class="mt-4">
                        <ul class="list-disc pl-5">
                            @foreach ($reasons as $reason)
                                <li>{{ $reason }}</li>
                            @endforeach
                        </ul>
                    </x-callout>
                @elseif ($reasons === [])
                    <x-callout type="success" title="The checks passed" class="mt-4">
                        @if ($lostSettings !== [])
                            These settings do not move: {{ implode(', ', $lostSettings) }}.
                        @else
                            Every setting moves.
                        @endif
                    </x-callout>
                    @if ($domainDns !== [])
                        <div class="mt-4">
                            <h4 class="text-[13px] font-medium text-black dark:text-fg">DNS of the domains</h4>
                            <ul class="mt-2 divide-y divide-neutral-200 text-[13px] dark:divide-white/10">
                                @foreach ($domainDns as $domain)
                                    <li wire:key="move-to-cluster-dns-{{ $domain['hostname'] }}" class="flex flex-col gap-1 py-2 sm:flex-row sm:gap-4">
                                        <span class="shrink-0 font-mono text-[12px] text-black sm:w-64 dark:text-fg" style="overflow-wrap: anywhere">{{ $domain['hostname'] }}</span>
                                        <x-dns-domain-status class="min-w-0 flex-1" :hostname="$domain['hostname']" :status="$domain['status']"
                                            :provider="$domain['provider']" :addresses="$ingressAddresses" />
                                    </li>
                                @endforeach
                            </ul>
                            @if (collect($domainDns)->contains(fn ($domain) => $domain['status'] === \App\Enums\DomainDnsStatus::AutomaticOff))
                                <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">After the move, create the records of the domains with automatic DNS off with Create records on the Domains page of the cluster resource.</p>
                            @endif
                        </div>
                    @endif
                @endif

                <div class="mt-4 flex justify-end gap-2">
                    <x-forms.button wire:click="check">Check</x-forms.button>
                    @if ($reasons === [])
                        <x-modal-confirmation title="Move to the cluster?" buttonTitle="Move to cluster" submitAction="move"
                            :actions="[
                                'Coolify creates the resource on the cluster and copies the data two times.',
                                'This resource stops before the second copy. The downtime lasts until the cluster resource is healthy and the domains point to the cluster.',
                                'This resource stays stopped for at least 7 days. Then Coolify deletes it and its volumes.',
                                ...($manualDnsDomains === [] ? [] : ['You must point the DNS records of '.implode(', ', $manualDnsDomains).' to the cluster after the move. Until then, the proxy of this server forwards them, and Coolify keeps this resource for up to '.\App\Models\ClusterMove::MAX_KEEP_DAYS.' days.']),
                            ]"
                            :confirmWithText="false" :confirmWithPassword="false" step2ButtonText="Move to cluster" />
                    @endif
                </div>
            @endif
        @endif
    </x-application.settings-section>
</div>
