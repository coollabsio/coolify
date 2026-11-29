<div>
    <x-application.settings-section id="ssl-section" title="SSL configuration"
        description="Encrypt the connections to this {{ $databaseType->label() }} database with a certificate of the CA of the cluster. Redeploy the database to apply a change.">
        <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
            @if ($enableSsl && $certificateValidUntil)
                <div class="text-sm text-neutral-600 dark:text-fg-dim">Valid until:
                    @if (now()->gt($certificateValidUntil))
                        <span class="text-red-500">{{ $certificateValidUntil->format('d.m.Y H:i:s') }} - Expired</span>
                    @elseif (now()->addDays(30)->gt($certificateValidUntil))
                        <span class="text-red-500">{{ $certificateValidUntil->format('d.m.Y H:i:s') }} - Expiring soon</span>
                    @else
                        <span>{{ $certificateValidUntil->format('d.m.Y H:i:s') }}</span>
                    @endif
                </div>
                @can('update', $workload)
                    <x-modal-confirmation title="Regenerate SSL Certificates"
                        buttonTitle="Regenerate SSL Certificates" :actions="[
                            'The SSL certificate of this database will be regenerated.',
                            'You must redeploy the database after regenerating the certificate to start using the new certificate.',
                        ]"
                        submitAction="regenerateSslCertificate" :confirmWithText="false" :confirmWithPassword="false" />
                @endcan
            @endif
        </div>
        <div class="grid gap-4 sm:grid-cols-2">
            <x-forms.listbox canGate="update" :canResource="$workload" id="enableSsl" label="SSL"
                onChange="instantSaveSSL"
                :options="[
                    ['value' => true, 'label' => 'Enabled'],
                    ['value' => false, 'label' => 'Disabled'],
                ]" />
            @if ($databaseType->sslModes() !== [])
                <x-forms.listbox canGate="update" :canResource="$workload" id="sslMode" label="SSL mode"
                    helper="Choose the SSL verification mode for {{ $databaseType->label() }} connections"
                    onChange="instantSaveSSL" :disabled="! $enableSsl"
                    :options="collect($databaseType->sslModes())->map(fn ($option, $value) => [
                        'value' => $value,
                        'label' => $option['label'],
                    ])->values()->all()" />
            @endif
        </div>

        <form wire:submit="saveSslHostNames" class="mt-4 flex flex-col gap-2">
            <div class="flex items-end gap-2">
                <div class="flex-1">
                    <x-forms.input id="sslHostNames" label="SSL host names" canGate="update" :canResource="$workload"
                        placeholder="db.example.com, 203.0.113.10"
                        helper="Other DNS names or IP addresses that clients use to connect, separated by commas. The certificate always has the internal DNS name and the IP addresses of the server of the database. A client that connects with another name must use verify-ca." />
                </div>
                @can('update', $workload)
                    <x-forms.button type="submit">Save</x-forms.button>
                @endcan
            </div>
        </form>

        @if ($enableSsl && $databaseType->sslPort() !== $databaseType->port())
            <div class="mt-3 text-sm text-neutral-600 dark:text-fg-dim">
                TLS port: {{ $databaseType->sslPort() }}@if ($databaseType === \App\Enums\NodeDatabaseType::CLICKHOUSE), HTTPS port: {{ \App\Enums\NodeDatabaseType::CLICKHOUSE_HTTPS_PORT }}@endif.
                The plain port {{ $databaseType->port() }} stays open. A client in the cluster needs a firewall rule for the TLS port.
            </div>
        @endif

        @if ($certificateNames !== [])
            <div class="mt-3 text-xs text-neutral-500 dark:text-fg-dim">
                Names of the certificate: {{ implode(', ', array_map(fn ($name) => \Illuminate\Support\Str::after($name, ':'), $certificateNames)) }}
            </div>
        @endif

        <x-application.settings-subsection id="ca-certificate-section" title="CA certificate"
            helper="One CA of the cluster signs the certificates of its databases. Clients use it with verify-ca or verify-full. It is public data. Each application of the cluster gets it at /etc/ssl/certs/coolify-ca.crt at its next deploy.">
            @if ($caCertificate)
                <div class="mb-3 flex flex-wrap items-center justify-between gap-3">
                    <div class="text-sm text-neutral-600 dark:text-fg-dim">Valid until:
                        <span>{{ $caValidUntil?->format('d.m.Y H:i:s') }}</span>
                    </div>
                    <div class="flex gap-2">
                        <x-forms.button wire:click="downloadCaCertificate">Download</x-forms.button>
                        @if ($canRegenerateCa)
                            <x-modal-confirmation title="Regenerate CA Certificate"
                                buttonTitle="Regenerate CA Certificate" isErrorButton :actions="[
                                    'A new CA certificate replaces the CA certificate of the cluster.',
                                    'Each database of the cluster with SSL gets a new certificate. Redeploy each of them to use it.',
                                    'Clients that trust the old CA certificate must get the new one.',
                                ]"
                                submitAction="regenerateCaCertificate" :confirmWithText="false" :confirmWithPassword="false" />
                        @endif
                    </div>
                </div>
                <x-forms.textarea id="caCertificatePem" label="PEM certificate" rows="8" monospace readonly />
            @else
                <div class="text-sm text-neutral-600 dark:text-fg-dim">
                    The cluster has no CA certificate yet. Coolify creates it when you enable SSL on the first database of the cluster.
                </div>
            @endif
        </x-application.settings-subsection>
    </x-application.settings-section>
</div>
