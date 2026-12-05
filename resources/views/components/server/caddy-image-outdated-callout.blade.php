@props(['image'])

@php use App\Models\Server; @endphp

<x-callout type="warning" title="Caddy proxy image is outdated" {{ $attributes }}>
    The proxy configuration uses <span class="font-mono">{{ $image }}</span>.
    @if (Server::caddyDockerProxyImageVersion($image) < Server::MINIMUM_CURRENT_CADDY_PROXY_VERSION)
        Per-resource traffic analytics and current Caddy features need version 2.9 or newer.
    @endif
    To fix this, change the image in the proxy configuration to
    <span class="font-mono">{{ Server::RECOMMENDED_CADDY_PROXY_IMAGE }}</span>, then restart the proxy.
    {{ $slot }}
</x-callout>
