@php
    $label = 'text-sm font-medium text-neutral-950 dark:text-fg';
    $muted = 'text-xs text-neutral-500 dark:text-fg-dim';
@endphp

<div>
    <x-application.settings-section id="post-quantum-section" title="Post quantum readiness"
        helper="Post quantum cryptography stays safe when quantum computers can break today's encryption.<br><br>The key exchange matters now, because traffic recorded today could be decrypted later. The certificate matters only once such a computer exists.">
        <div class="overflow-x-auto">
            <div class="grid min-w-[44rem] grid-cols-[10rem_13rem_12rem_minmax(0,1fr)] items-start gap-x-6 gap-y-3"
                wire:init="checkDomains"
                x-data="{
                    browser: (() => {
                        for (const [name, pattern, minimum] of [
                            ['Firefox', /Android.*Firefox\/(\d+)/, 145],
                            ['Firefox', /Firefox\/(\d+)/, 132],
                            ['Edge', /Edg\/(\d+)/, 131],
                            ['Chrome', /Chrome\/(\d+)/, 131],
                            ['Safari', /Version\/(\d+)[\d.]* (Mobile\/\S+ )?Safari/, 26],
                        ]) {
                            const version = navigator.userAgent.match(pattern)?.[1];
                            if (version) return { name: `${name} ${version}`, postQuantum: Number(version) >= minimum };
                        }
                        return { name: 'Unknown', postQuantum: null };
                    })(),
                }">
                <span></span>
                <span class="{{ $muted }} flex items-center gap-1">
                    Key exchange
                    <x-helper helper="Agrees on the keys that encrypt the traffic. Post quantum keeps traffic recorded today private, also from a future quantum computer." />
                </span>
                <span class="{{ $muted }} flex items-center gap-1">
                    Certificate
                    <x-helper helper="Proves that the domain is yours. The CA is the authority that signed it.<br><br>Only a working quantum computer could forge it, so recorded traffic is not at risk. Interim means P-384 or RSA 3072+, the strongest choice until post quantum certificates arrive." />
                </span>
                <span class="{{ $muted }} flex items-center gap-1">
                    TLS
                    <x-helper helper="Modern means TLS 1.2 or newer, with forward secrecy.<br><br>TLS 1.0 and 1.1 are deprecated. Without forward secrecy, a server key that leaks later decrypts the recorded traffic." />
                </span>

                <div class="min-w-0">
                    <p class="{{ $label }}">Your browser</p>
                    <p class="{{ $muted }}" x-text="browser.name"></p>
                </div>
                <div class="min-w-0">
                    <template x-if="browser.postQuantum === true"><x-post-quantum-algorithm name="X25519MLKEM768" /></template>
                    <template x-if="browser.postQuantum === false"><x-post-quantum-algorithm name="X25519" /></template>
                    <template x-if="browser.postQuantum === null"><x-post-quantum-algorithm /></template>
                </div>
                <span class="{{ $muted }}">—</span>
                <span class="{{ $muted }}">—</span>

                @if ($proxy)
                    <div class="min-w-0">
                        <p class="{{ $label }}">Proxy</p>
                        <p class="{{ $muted }} truncate">{{ $proxy }}</p>
                    </div>
                    <div class="flex min-w-0 items-center gap-2">
                        <x-post-quantum-algorithm :name="match ($server->proxySupportsPostQuantumTls()) { true => 'X25519MLKEM768', false => 'X25519', null => null }" />
                        @if ($server->proxySupportsPostQuantumTls() === false)
                            <a class="{{ $muted }} underline" href="{{ route('server.proxy', ['server_uuid' => $server->uuid]) }}" {{ wireNavigate() }}>Update</a>
                        @endif
                    </div>
                    <span class="{{ $muted }}">—</span>
                    <span class="{{ $muted }}">—</span>
                @endif

                <div class="{{ $muted }} col-span-4 mt-3 flex items-center gap-1 border-t border-neutral-200 pt-5 font-medium dark:border-white/[0.08]">
                    Domains
                    <x-helper helper="Checked from Coolify. With the Cloudflare proxy, visitors connect to Cloudflare, and Cloudflare connects to your proxy. Each connection has its own settings, so each gets a row." />
                </div>

                @if ($domains === null)
                    <p class="{{ $muted }} col-span-4">Checking the domains...</p>
                @else
                    @forelse ($domains as $domain => $hops)
                        <p class="{{ $label }} {{ $hops === null ? '' : 'col-span-4' }} truncate" wire:key="post-quantum-domain-{{ $domain }}">{{ $domain }}</p>
                        @if ($hops === null)
                            <span class="{{ $muted }} col-span-3 leading-5">No HTTPS</span>
                        @else
                            @foreach ($hops as $hop)
                                <span class="{{ $muted }} pl-3 leading-5">{{ $hop['from'] }} → {{ $hop['to'] }}</span>
                                @if ($hop['key_exchange'])
                                    @php
                                        $tlsIssues = array_filter([$hop['old_tls'] ? "{$hop['old_tls']} accepted" : null, $hop['rsa_key_exchange'] ? 'no forward secrecy' : null]);
                                    @endphp
                                    <x-post-quantum-algorithm :name="$hop['key_exchange']" />
                                    <div class="flex min-w-0 flex-col items-start">
                                        <x-post-quantum-algorithm :name="$hop['certificate']" type="certificate" />
                                        @if ($hop['ca'])
                                            <p class="{{ $muted }} font-mono">CA {{ $hop['ca'] }}</p>
                                        @endif
                                    </div>
                                    <span class="flex min-w-0 flex-wrap items-center gap-x-2">
                                        <x-status-badge :label="$tlsIssues ? 'Outdated' : 'Modern'" :type="$tlsIssues ? 'warning' : 'success'" />
                                        <span class="{{ $muted }}">{{ $tlsIssues ? ucfirst(implode(', ', $tlsIssues)) : 'TLS 1.2+' }}</span>
                                    </span>
                                @else
                                    <span class="{{ $muted }} col-span-3 leading-5">Could not connect from Coolify</span>
                                @endif
                            @endforeach
                        @endif
                    @empty
                        <p class="{{ $muted }} col-span-4">No domains.</p>
                    @endforelse
                @endif
            </div>
        </div>

        @if ($steps->isNotEmpty())
            <p class="mt-5 text-[13px] font-medium text-neutral-950 dark:text-fg">How to fix</p>
            <ul class="mt-1 flex list-disc flex-col gap-1 pl-5 text-[13px] leading-5 text-neutral-700 dark:text-fg">
                @foreach ($steps as $step)
                    <li>{{ $step }}</li>
                @endforeach
            </ul>
        @endif

        <p class="mt-5 text-[13px] leading-5 text-neutral-600 dark:text-fg-dim">
            Let's Encrypt plans post quantum certificates for 2027. Until then, Coolify requests P-384 certificates, the
            recommended interim.
        </p>
    </x-application.settings-section>
</div>
