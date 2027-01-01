@php($meta = $server->server_metadata)
<dl
    class="mt-4 grid gap-x-6 gap-y-5 border-t border-neutral-200 pt-4 sm:grid-cols-2 lg:grid-cols-3 dark:border-white/[0.08]">
    @foreach (\App\Support\ServerDetails::rows($server) as $detailLabel => $detailValue)
        <div>
            <dt class="text-xs font-medium text-neutral-500 dark:text-fg-dim">
                {{ $detailLabel }}
            </dt>
            <dd class="mt-1 text-sm font-medium text-neutral-950 dark:text-fg">
                {{ $detailValue }}
            </dd>
        </div>
    @endforeach
</dl>
@if ($server->detectedGpus() !== [])
    <div class="mt-5">
        <p class="text-xs font-medium text-neutral-500 dark:text-fg-dim">GPUs</p>
        <x-server.gpu-list :server="$server" class="mt-2" />
    </div>
@endif
