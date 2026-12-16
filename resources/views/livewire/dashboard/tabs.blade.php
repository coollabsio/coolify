<nav aria-label="Dashboard" class="flex min-w-0 shrink-0">
    <div class="flex max-w-full min-w-0 items-center gap-0.5 overflow-x-auto rounded-[10px] border border-neutral-200 bg-neutral-100 p-1 dark:border-white/[0.07] dark:bg-white/[0.035]">
        @foreach ($tabs as $tab)
            <a href="{{ route($tab['route']) }}" {{ wireNavigate() }} wire:key="dashboard-tab-{{ $tab['key'] }}"
                @if ($tab['key'] === $active) aria-current="page" @endif
                @class(['app-tab shrink-0', 'app-tab-active' => $tab['key'] === $active])>
                {{ $tab['label'] }}
                @if ($tab['count'] > 0)
                    <span class="text-[11px] font-semibold tabular-nums opacity-60">{{ $tab['count'] }}</span>
                @endif
            </a>
        @endforeach
    </div>
</nav>
