@php
    $label = 'text-sm font-medium text-neutral-950 dark:text-fg';
    $muted = 'text-xs text-neutral-500 dark:text-fg-dim';
    $isPostQuantumKeyExchange = \App\Support\PostQuantum::isPostQuantum($keyExchange);
@endphp

<div class="application-settings-form w-full" wire:init="checkWhenUnknown">
    <x-application.settings-section id="server-post-quantum-section" title="Post quantum readiness"
        helper="Post quantum cryptography stays safe when quantum computers can break today's encryption.<br><br>The key exchange matters now, because SSH traffic recorded today could be decrypted later. The host key and the Coolify key matter only once such a computer exists.">
        <x-slot:actions>
            <div class="flex items-center gap-2">
                <x-forms.button wire:click="check" class="normal-case!">
                    <x-reicon name="refresh" class="size-3.5" />
                    Check
                </x-forms.button>
                @if ($privateKey && ! $privateKey->isPostQuantum() && $server->acceptsPostQuantumSshKeys())
                    @can('update', $privateKey)
                        <livewire:security.private-key.rotate :privateKeyId="$privateKey->id" keyType="mldsa44-ed25519"
                            wire:key="post-quantum-rotate-{{ $privateKey->id }}" />
                    @endcan
                @endif
            </div>
        </x-slot:actions>

        <div class="grid grid-cols-[11rem_minmax(0,1fr)] items-center gap-x-6 gap-y-4" wire:loading.class="opacity-50"
            wire:target="check,checkWhenUnknown">
            <span class="{{ $label }}">SSH server</span>
            <span class="{{ $muted }} font-mono">{{ $software ?? 'Unknown' }}</span>

            <span class="{{ $label }}">Key exchange</span>
            <x-post-quantum-algorithm :name="$keyExchange" />

            <div>
                <p class="{{ $label }}">Host key</p>
                <p class="{{ $muted }}">Proves the server's identity</p>
            </div>
            <x-post-quantum-algorithm :name="$hostKey" type="key" />

            <div>
                <p class="{{ $label }}">Coolify key</p>
                <p class="{{ $muted }}">Coolify logs in with it</p>
            </div>
            <div class="flex min-w-0 items-center gap-2">
                <x-post-quantum-algorithm :name="$privateKey ? strtok($privateKey->public_key, ' ') : null" type="key" />
                @if ($privateKey)
                    <a class="{{ $muted }} truncate underline" href="{{ route('server.private-key', ['server_uuid' => $server->uuid]) }}" {{ wireNavigate() }}>{{ $privateKey->name }}</a>
                @endif
            </div>
        </div>

        @if ($isPostQuantumKeyExchange === false)
            <p class="mt-5 text-[13px] leading-5 text-neutral-600 dark:text-fg-dim">
                Update OpenSSH on the server to 9.0 or newer for a post quantum key exchange, for example with
                Ubuntu 24.04 or Debian 12.
            </p>
        @elseif ($isPostQuantumKeyExchange && $privateKey && ! $privateKey->isPostQuantum())
            <p class="mt-5 text-[13px] leading-5 text-neutral-600 dark:text-fg-dim">
                The post quantum key exchange already keeps the SSH traffic private with this key. Post quantum keys
                need OpenSSH 10.6 or newer on the server, and many SSH
                clients and GitHub do not support them yet.
            </p>
        @endif
    </x-application.settings-section>
</div>
