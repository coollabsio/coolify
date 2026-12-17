{{-- Helper of the Repository URL field (Livewire public repository page). Svelte: components/resource-create/RepositoryUrlHelper.svelte. --}}
<div class="flex flex-col gap-2">
    <div class="text-helper">{{ __('repository.url.examples') }}</div>
    <div class="grid grid-cols-[auto_1fr] items-baseline gap-x-3 gap-y-0.5">
        <span>{{ __('repository.url.public') }}</span><code class="font-mono text-[12px]">https://…</code>
        <span>{{ __('repository.url.private') }}</span><code class="font-mono text-[12px]">git@…</code>
    </div>
    <div>{{ __('repository.url.branch') }}</div>
    <ul class="flex flex-col gap-1.5">
        @foreach (\App\Actions\Project\NewResource\ResolveGitRepository::URL_EXAMPLES as $example)
            <li class="flex flex-col items-start gap-0.5"><code class="font-mono text-[12px]">{!! collect(explode('/', \Illuminate\Support\Str::after($example['url'], 'https://')))->map(fn ($part) => '<span class="whitespace-nowrap">'.e($part).'</span>')->implode('/<wbr>') !!}</code><code class="rounded bg-black/10 px-1 font-mono text-[11px] dark:bg-white/10">{{ $example['branch'] }}</code></li>
        @endforeach
    </ul>
</div>
