{{-- Hidden when empty, so the page gap does not count it. --}}
<div @class(['min-w-0', 'hidden' => $items->isEmpty()])>
    @if ($items->isNotEmpty())
        <section class="mb-0! min-w-0">
            <x-section-heading title="Needs attention" subtitle="The most urgent items of all dashboard tabs" />
            <div class="overflow-x-auto rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                @foreach ($items as $item)
                    <div wire:key="attention-{{ $item->key }}"
                        class="relative grid min-h-14 grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3 gap-y-1 sm:grid-cols-[auto_minmax(0,1fr)_8rem] border-t border-neutral-200 px-4 py-2.5 text-[12px] transition-colors first:border-t-0 has-[a]:hover:bg-neutral-50 dark:border-white/[0.07] dark:has-[a]:hover:bg-white/[0.025]">
                        <span class="flex size-5 items-center justify-center overflow-hidden rounded text-neutral-500 dark:text-fg-dim">
                            @if ($item->resource)
                                <x-resource-logo :resource="$item->resource" icon-class="size-3.5" />
                            @elseif ($item->icon)
                                <x-reicon :name="$item->icon" class="size-3.5" />
                            @endif
                        </span>
                        <div class="min-w-0 wrap-anywhere">
                            <span class="block sm:truncate font-medium text-neutral-950 dark:text-fg" title="{{ $item->title }}">{{ $item->title }}</span>
                            @if (filled($item->subtitle))
                                <span class="block sm:truncate text-[11px] text-neutral-500 dark:text-fg-faint">{{ $item->subtitle }}</span>
                            @endif
                        </div>
                        <span class="min-w-0 max-sm:col-start-2">
                            <x-status-badge :type="$item->badgeType" :label="$item->badgeLabel" />
                        </span>
                        @if ($item->url)
                            <a href="{{ $item->url }}" {{ wireNavigate() }}
                                class="absolute inset-0 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-coollabs"
                                aria-label="{{ implode(' — ', array_filter([$item->actionLabel ?? 'Open', $item->title, $item->subtitle])) }}"></a>
                        @endif
                    </div>
                @endforeach
            </div>
        </section>
    @endif
</div>
