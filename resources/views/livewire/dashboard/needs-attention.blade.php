{{-- Hidden when empty, so the page gap does not count it. --}}
<div @class(['min-w-0', 'hidden' => $items->isEmpty()])>
    @if ($items->isNotEmpty())
        <section class="mb-0! min-w-0">
            <x-section-heading title="Needs attention" subtitle="The most urgent items of all dashboard tabs" />
            <div class="overflow-x-auto rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                @foreach ($items as $item)
                    <div wire:key="attention-{{ $item->key }}"
                        class="flex min-h-14 items-center gap-3 border-t border-neutral-200 px-4 py-2.5 text-[12px] transition-colors first:border-t-0 hover:bg-neutral-50 dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
                        <span class="flex size-5 shrink-0 items-center justify-center overflow-hidden rounded text-neutral-500 dark:text-fg-dim">
                            @if ($item->resource)
                                <x-resource-logo :resource="$item->resource" icon-class="size-3.5" />
                            @elseif ($item->icon)
                                <x-reicon :name="$item->icon" class="size-3.5" />
                            @endif
                        </span>
                        <div class="min-w-0 flex-1">
                            <span class="block truncate font-medium text-neutral-950 dark:text-fg" title="{{ $item->title }}">{{ $item->title }}</span>
                            @if (filled($item->subtitle))
                                <span class="block truncate text-[11px] text-neutral-500 dark:text-fg-faint">{{ $item->subtitle }}</span>
                            @endif
                        </div>
                        <span class="w-32 shrink-0">
                            <x-status-badge :type="$item->badgeType" :label="$item->badgeLabel" />
                        </span>
                        @if ($item->url)
                            <a href="{{ $item->url }}" {{ wireNavigate() }}
                                class="w-28 shrink-0 truncate font-medium underline-offset-2 hover:underline">{{ $item->actionLabel ?? 'Open' }}</a>
                        @else
                            <span class="w-28 shrink-0"></span>
                        @endif
                    </div>
                @endforeach
            </div>
        </section>
    @endif
</div>
