@props([
    'hostname',
    'status', // App\Enums\DomainDnsStatus
    'provider' => null,
    'addresses' => [], // public addresses of the ingress Nodes; the records to create for Manual and not connected
    'masked' => false, // hide the addresses behind the `shown` Alpine state of the parent, as on the Domains page
    'pulse' => false,
])

@php
    $userCreatesRecords = in_array($status, [\App\Enums\DomainDnsStatus::NotConnected, \App\Enums\DomainDnsStatus::Manual], true);
@endphp

<div {{ $attributes }}>
    <x-status-badge :status="$status->label($provider)" :type="$status->badgeType()" :pulse="$pulse" />
    @if ($status === \App\Enums\DomainDnsStatus::NotConnected)
        <div class="pt-1 text-[12px] whitespace-normal text-neutral-500 dark:text-fg-dim">
            {{ $provider }} serves this domain. Add a {{ $provider }} token with automatic DNS in the
            <a class="underline" wire:navigate href="{{ route('security.integration-tokens') }}">DNS settings of the team</a>,
            so Coolify changes the record. Until then, create the records yourself.
        </div>
    @elseif ($status === \App\Enums\DomainDnsStatus::Manual)
        <div class="pt-1 text-[12px] whitespace-normal text-neutral-500 dark:text-fg-dim">Create the records at your DNS provider.</div>
    @endif
    @if ($userCreatesRecords)
        @if ($addresses === [])
            <div class="pt-1 text-[12px] whitespace-normal text-neutral-500 dark:text-fg-dim">No ingress server of the cluster has a public address yet.</div>
        @else
            <ul class="pt-1 font-mono text-[12px] text-neutral-700 dark:text-fg">
                @foreach ($addresses as $address)
                    <li style="overflow-wrap: anywhere">{{ $hostname }} {{ dnsRecordTypeForIp($address) }}
                        @if ($masked)
                            <span x-show="shown" x-cloak>{{ $address }}</span><span x-show="!shown" class="tracking-widest text-neutral-400 dark:text-fg-faint" aria-hidden="true">••••••••</span>
                        @else
                            {{ $address }}
                        @endif
                    </li>
                @endforeach
            </ul>
        @endif
    @endif
</div>
