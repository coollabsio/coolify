@php
    $label = 'text-sm font-medium text-neutral-950 dark:text-fg';
    $muted = 'text-xs text-neutral-500 dark:text-fg-dim';
@endphp

<div>
    <x-application.settings-section id="post-quantum-section" title="Post quantum readiness"
        helper="Post quantum cryptography stays safe when quantum computers can break today's encryption.<br><br>The key exchange matters now, because traffic recorded today could be decrypted later. The certificate matters only once such a computer exists.">
        <div class="grid grid-cols-[minmax(0,1fr)_auto_auto] items-center gap-x-6 gap-y-3 sm:grid-cols-[14rem_16rem_minmax(0,1fr)]"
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
                <x-helper helper="Encrypts the traffic. A post quantum key exchange keeps traffic that someone records now private, also against a future quantum computer." />
            </span>
            <span class="{{ $muted }} flex items-center gap-1">
                Certificate
                <x-helper helper="Proves that the domain is yours. Shows the weakest key of the certificate chain. Only a working quantum computer could forge it, so recorded traffic is not at risk." />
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
            @endif

            <p class="{{ $muted }} col-span-3 mt-3 border-t border-neutral-200 pt-5 font-medium dark:border-white/[0.08]">Domains</p>

            @if ($domains === null)
                <p class="{{ $muted }} col-span-3">Checking the domains...</p>
            @else
                @forelse ($domains as $domain => $result)
                    <p class="{{ $label }} truncate" wire:key="post-quantum-domain-{{ $domain }}">{{ $domain }}</p>
                    @if ($result === null)
                        <span class="{{ $muted }} col-span-2">No HTTPS</span>
                    @elseif ($result['key_exchange'])
                        <x-post-quantum-algorithm :name="$result['key_exchange']" />
                        <x-post-quantum-algorithm :name="$result['certificate']" type="certificate" />
                    @else
                        <span class="{{ $muted }} col-span-2">Could not connect from Coolify</span>
                    @endif
                @empty
                    <p class="{{ $muted }} col-span-3">No domains.</p>
                @endforelse
            @endif
        </div>

        <p class="mt-5 text-[13px] leading-5 text-neutral-600 dark:text-fg-dim">
            Let's Encrypt plans post quantum certificates for 2027. Until then, Coolify requests P-384 certificates, the
            recommended interim.
        </p>
    </x-application.settings-section>
</div>
