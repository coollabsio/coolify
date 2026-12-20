@php use App\Enums\ProxyTypes; @endphp

<div class="application-settings-form flex w-full flex-col gap-6">
    @if ($server->hasPendingProxyConfiguration())
        <x-callout type="warning" title="Restart required">
            Restart the proxy to apply TLS certificate changes.
        </x-callout>
    @endif
    @if ($server->proxyType() === ProxyTypes::TRAEFIK->value && $server->proxyRequestsP384Certificates() === false)
        <x-callout type="warning" title="Request P-384 certificates">
            To renew certificates as P-384, first change the configuration on the
            <a class="font-medium underline" href="{{ route('server.proxy', ['server_uuid' => $server->uuid]) }}" {{ wireNavigate() }}>Proxy</a>
            page.
        </x-callout>
    @endif
    @if ($server->proxyType() === ProxyTypes::TRAEFIK->value)
        <x-application.settings-section id="server-proxy-certificates-section" title="TLS certificates"
            x-init="$wire.loadTraefikCertificates()"
            helper="Review certificates stored in Traefik's acme.json file. Traefik renews every certificate in this file, also when no route uses its domain any more. Deleting an entry removes it from local ACME storage. It does not revoke the certificate at the certificate authority. If a route still uses the domain, Traefik requests a new certificate after the restart.">
            <x-slot:actions>
                @php $unusedCertificates = collect($traefikCertificates)->where('in_use', false); @endphp
                @if ($unusedCertificates->isNotEmpty())
                    @can('update', $server)
                        <x-modal-confirmation title="Delete Unused TLS Certificates?" isErrorButton
                            buttonTitle="Delete unused ({{ $unusedCertificates->count() }})"
                            submitAction="deleteUnusedTraefikCertificates"
                            :actions="[
                                'Save the current acme.json as a backup that you can restore below.',
                                'Delete '.$unusedCertificates->count().' certificates that no route and no resource on this server uses: '.$unusedCertificates->pluck('main_domain')->implode(', ').'.',
                            ]"
                            warningMessage="The proxy keeps using the certificates until you restart it. If a route still uses a domain, Traefik requests a new certificate after the restart. You can restore the backup below to undo this."
                            step2ButtonText="Delete Certificates"
                            :confirmWithPassword="false"
                            :confirmWithText="false" />
                    @endcan
                @endif
                <x-forms.button type="button" wire:click="loadTraefikCertificates"
                    wire:loading.attr="disabled" wire:target="loadTraefikCertificates">
                    Refresh
                </x-forms.button>
            </x-slot:actions>

            <div wire:loading.block wire:target="loadTraefikCertificates"
                class="hidden overflow-hidden rounded-lg ring-1 ring-neutral-200 dark:ring-white/[0.08]">
                <x-skeleton.table flush :rows="4" />
            </div>

            <div wire:loading.remove wire:target="loadTraefikCertificates">
                @if ($traefikCertificatesLoaded && count($traefikCertificates) === 0)
                    <x-empty size="sm" title="No TLS certificates found"
                        description="Traefik's ACME storage does not contain certificate entries."
                        icon-name="shield-star" />
                @elseif (count($traefikCertificates) > 0)
                    <div class="overflow-hidden rounded-lg ring-1 ring-neutral-200 dark:ring-white/[0.08]">
                        <div class="overflow-x-auto">
                            <table class="w-full min-w-3xl">
                                <thead>
                                    <tr>
                                        <th>Domain</th>
                                        <th>Resolver</th>
                                        <th>Alternative names</th>
                                        <th>Key</th>
                                        <th>Expires</th>
                                        <th class="text-right">Actions</th>
                                    </tr>
                                </thead>
                                <tbody>
                                    @foreach ($traefikCertificates as $certificate)
                                        <tr wire:key="traefik-certificate-{{ $certificate['id'] }}">
                                            <td class="font-medium text-neutral-950 dark:text-fg">
                                                <div class="flex flex-col items-start gap-1">
                                                    {{ $certificate['main_domain'] }}
                                                    @if (($certificate['in_use'] ?? null) === false)
                                                        <x-status-badge label="Not used" type="warning" size="sm"
                                                            title="No route and no resource on this server uses this domain. Traefik renews the certificate until you delete it." />
                                                    @endif
                                                </div>
                                            </td>
                                            <td>
                                                <span class="font-mono text-xs">{{ $certificate['resolver'] }}</span>
                                                @if ($certificate['store'])
                                                    <span class="text-xs text-neutral-500 dark:text-fg-dim">
                                                        ({{ $certificate['store'] }})
                                                    </span>
                                                @endif
                                            </td>
                                            <td>
                                                @if (count($certificate['sans']) > 0)
                                                    <div class="flex max-w-md flex-wrap gap-1">
                                                        @foreach ($certificate['sans'] as $domain)
                                                            <span
                                                                class="rounded bg-neutral-100 px-1.5 py-0.5 font-mono text-xs text-neutral-700 dark:bg-white/[0.06] dark:text-fg-dim">
                                                                {{ $domain }}
                                                            </span>
                                                        @endforeach
                                                    </div>
                                                @else
                                                    <span class="text-neutral-500 dark:text-fg-dim">None</span>
                                                @endif
                                            </td>
                                            <td>
                                                <div class="flex flex-col items-start gap-1">
                                                    <span class="font-mono text-xs">{{ $certificate['key_type'] ?? 'Unknown' }}</span>
                                                    @if ($this->canRenewAsP384($certificate))
                                                        @can('manageProxy', $server)
                                                            <x-modal-confirmation title="Renew as P-384?"
                                                                submitAction="renewAsP384('{{ $certificate['id'] }}')"
                                                                :actions="[
                                                                    'Delete the certificate for '.$certificate['main_domain'].' and restart the proxy, so that Traefik requests a P-384 certificate.',
                                                                    'Restore the old certificate when Let\'s Encrypt does not issue a new one within 5 minutes, for example because of a rate limit.',
                                                                ]"
                                                                warningMessage="Sites on this server are unavailable for a few seconds while the proxy restarts. Until the new certificate arrives, usually within seconds, visitors of this domain get an invalid certificate."
                                                                step2ButtonText="Renew Certificate"
                                                                :confirmWithPassword="false"
                                                                :confirmWithText="false">
                                                                <x-slot:trigger>
                                                                    <button type="button" class="text-xs text-neutral-500 underline hover:text-neutral-950 dark:text-fg-dim dark:hover:text-fg">
                                                                        Renew as P-384
                                                                    </button>
                                                                </x-slot:trigger>
                                                            </x-modal-confirmation>
                                                        @endcan
                                                    @endif
                                                </div>
                                            </td>
                                            <td>
                                                {{ $certificate['expires_at'] ?? 'Unknown' }}
                                            </td>
                                            <td>
                                                @can('update', $server)
                                                    <div class="flex justify-end">
                                                        <x-modal-confirmation title="Delete TLS Certificate?"
                                                            submitAction="deleteTraefikCertificate({{ $certificate['id'] }})"
                                                            :actions="[
                                                                'Save the current acme.json as a backup that you can restore below.',
                                                                'Delete the certificate for '.$certificate['main_domain'].' from acme.json.',
                                                            ]"
                                                            warningMessage="The proxy keeps using the certificate until you restart it. If a route still uses the domain, Traefik requests a new certificate after the restart. You can restore the backup below to undo this."
                                                            confirmationText="{{ $certificate['main_domain'] }}"
                                                            confirmationLabel="Confirm by entering the domain"
                                                            shortConfirmationLabel="Domain"
                                                            step2ButtonText="Delete Certificate"
                                                            :confirmWithPassword="false"
                                                            :confirmWithText="true">
                                                            <x-slot:trigger>
                                                                <button type="button"
                                                                    class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                                                    title="Delete certificate" aria-label="Delete certificate for {{ $certificate['main_domain'] }}">
                                                                    <x-reicon name="trash" class="size-3.5" />
                                                                </button>
                                                            </x-slot:trigger>
                                                        </x-modal-confirmation>
                                                    </div>
                                                @endcan
                                            </td>
                                        </tr>
                                    @endforeach
                                </tbody>
                            </table>
                        </div>
                    </div>
                @endif

                @can('manageProxy', $server)
                    @if (count($traefikAcmeBackups) > 0)
                        <div class="mt-6 flex flex-col gap-2">
                            <div>
                                <h4 class="text-sm font-medium text-neutral-950 dark:text-fg">acme.json backups</h4>
                                <p class="mt-1 text-xs text-neutral-500 dark:text-fg-dim">
                                    Coolify saves a copy of acme.json before it changes the file and keeps the
                                    last {{ \App\Actions\Proxy\ListTraefikAcmeBackups::KEEP }} copies.
                                </p>
                            </div>
                            <div class="overflow-hidden rounded-lg ring-1 ring-neutral-200 dark:ring-white/[0.08]">
                                <div class="overflow-x-auto">
                                    <table class="w-full min-w-2xl">
                                        <thead>
                                            <tr>
                                                <th>Backup</th>
                                                <th>Created</th>
                                                <th>Size</th>
                                                <th class="text-right">Actions</th>
                                            </tr>
                                        </thead>
                                        <tbody>
                                            @foreach ($traefikAcmeBackups as $backup)
                                                <tr wire:key="traefik-acme-backup-{{ $backup['name'] }}">
                                                    <td class="font-mono text-xs text-neutral-950 dark:text-fg">
                                                        {{ $backup['name'] }}
                                                    </td>
                                                    <td>{{ $backup['created_at'] }}</td>
                                                    <td>{{ formatBytes($backup['size']) }}</td>
                                                    <td>
                                                        <div class="flex justify-end">
                                                            <x-table.row-actions label="Backup actions">
                                                                <x-modal-confirmation title="Restore acme.json Backup?"
                                                                    buttonFullWidth
                                                                    submitAction="restoreTraefikAcmeBackup('{{ $backup['name'] }}')"
                                                                    :checkboxes="[
                                                                        ['id' => 'restartProxyAfterAcmeRestore', 'label' => 'Restart the proxy now. Sites on this server are unavailable for a few seconds.'],
                                                                    ]"
                                                                    :actions="[
                                                                        'Save the current acme.json as a new backup.',
                                                                        'Replace acme.json with the backup from '.$backup['created_at'].'.',
                                                                    ]"
                                                                    warningMessage="Until the proxy restarts, it keeps its loaded certificates and can write them back to acme.json. Certificates issued after this backup are removed from acme.json."
                                                                    step2ButtonText="Restore Backup"
                                                                    :confirmWithPassword="false"
                                                                    :confirmWithText="false">
                                                                    <x-slot:trigger>
                                                                        <x-table.row-action>Restore</x-table.row-action>
                                                                    </x-slot:trigger>
                                                                </x-modal-confirmation>
                                                                <x-slot:danger>
                                                                    <x-modal-confirmation title="Delete acme.json Backup?"
                                                                        buttonFullWidth
                                                                        submitAction="deleteTraefikAcmeBackup('{{ $backup['name'] }}')"
                                                                        :actions="['Delete the backup '.$backup['name'].'.']"
                                                                        step2ButtonText="Delete Backup"
                                                                        :confirmWithPassword="false"
                                                                        :confirmWithText="false">
                                                                        <x-slot:trigger>
                                                                            <x-table.row-action>Delete</x-table.row-action>
                                                                        </x-slot:trigger>
                                                                    </x-modal-confirmation>
                                                                </x-slot:danger>
                                                            </x-table.row-actions>
                                                        </div>
                                                    </td>
                                                </tr>
                                            @endforeach
                                        </tbody>
                                    </table>
                                </div>
                            </div>
                        </div>
                    @endif
                @endcan
            </div>
        </x-application.settings-section>
    @endif

</div>
