<script lang="ts">
    // livewire/dashboard/traffic-analytics.blade.php (Livewire\Dashboard\TrafficAnalytics, #[Lazy]): the team-wide
    // request KPIs with sparklines. Nothing shows until the first answer (the Livewire placeholder is empty), and
    // nothing when no server answered.
    import { onMount } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import Sparkline from '@/components/analytics/Sparkline.svelte';

    type Range = '24h' | '7d' | '30d';
    type Traffic = {
        range: Range;
        serverCount: number;
        overview: {
            requests: number;
            requestsCompact: string;
            requestsTitle: string;
            uniqueVisitors: string;
            uniqueVisitorsTitle: string;
            bandwidth: string;
            errorRate: number;
        } | null;
        uniquesApproximate: boolean;
        sparkCategories: number[];
        requestsSpark: number[];
        uniquesSpark: number[];
        bandwidthSpark: number[];
        errorsSpark: number[];
    };

    let { url, analyticsUrl }: { url: string; analyticsUrl: string } = $props();

    const chartId = 'dashboard-traffic';
    let traffic = $state<Traffic | null>(null);
    let loadingRange = $state<Range | null>(null);

    async function load(range: Range): Promise<void> {
        try {
            const response = await fetch(`${url}?range=${range}`, { headers: { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' } });
            if (response.ok) {
                traffic = (await response.json()) as Traffic;
            }
        } catch {
            // Like a failed Livewire request: the panel keeps its data.
        }
    }

    async function setRange(range: Range): Promise<void> {
        if (loadingRange) {
            return;
        }
        loadingRange = range;
        await load(range);
        loadingRange = null;
    }

    onMount(() => {
        load('24h');
    });

    const ranges: [Range, string][] = [['24h', '24 hours'], ['7d', '7 days'], ['30d', '30 days']];
    const tabButtonBase = 'relative inline-flex h-7 items-center justify-center rounded-md px-2.5 text-[12px] font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-40';
    const tabButtonActive = 'bg-white text-black shadow-sm ring-1 ring-neutral-200 dark:bg-white/[0.09] dark:text-fg dark:ring-white/[0.08]';
    const tabButtonInactive = 'text-neutral-500 hover:text-black dark:text-fg-faint dark:hover:text-fg';
    const tile = 'group flex flex-col bg-white px-4 py-3 transition-colors hover:bg-neutral-50 dark:bg-[color-mix(in_srgb,var(--color-app)_95%,white)] dark:hover:bg-[color-mix(in_srgb,var(--color-app)_93%,white)]';
</script>

<div class="contents">
    {#if traffic?.overview}
        {@const overview = traffic.overview}
        <section class="mb-0! min-w-0">
            <div class="mb-3 flex items-end justify-between gap-4">
                <div>
                    <h2 class="text-[14px]! leading-5! font-semibold! text-black dark:text-fg">
                        Traffic analytics
                    </h2>
                    <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-faint">
                        Team-wide request volume across servers with traffic analytics enabled
                    </p>
                </div>

                <div class="flex items-center gap-2">
                    <div class="inline-flex items-center gap-0.5 rounded-lg bg-neutral-100 p-1 dark:bg-white/[0.04]">
                        {#each ranges as [range, label] (range)}
                            <button type="button" onclick={() => setRange(range)} disabled={loadingRange !== null}
                                class={[tabButtonBase, traffic.range === range ? tabButtonActive : tabButtonInactive]}>
                                <span class={loadingRange === range ? 'invisible' : ''}>{label}</span>
                                {#if loadingRange === range}
                                    <Loading compact class="absolute" />
                                {/if}
                            </button>
                        {/each}
                    </div>
                    <AppLink href={analyticsUrl}
                        class="group inline-flex h-7 shrink-0 items-center gap-1.5 rounded-md border border-neutral-200 bg-white px-2.5 text-[12px] font-medium text-neutral-600 transition-[color,background-color,transform] duration-100 ease-out hover:bg-neutral-100 hover:text-black active:scale-[0.97] dark:border-white/[0.08] dark:bg-white/[0.06] dark:text-fg-dim dark:hover:bg-white/[0.1] dark:hover:text-fg">
                        Open analytics
                        <Reicon name="arrow-right" class="size-3 opacity-70 transition-transform duration-150 ease-out group-hover:translate-x-0.5" />
                    </AppLink>
                </div>
            </div>

            <!-- Sparkline KPI cards. Each links through to the full analytics page. -->
            <div class="grid grid-cols-1 gap-px overflow-hidden rounded-xl border border-neutral-200 bg-neutral-200 sm:grid-cols-2 lg:grid-cols-4 dark:border-white/[0.08] dark:bg-white/[0.07]">
                <AppLink href={analyticsUrl} class={tile}>
                    <span class="text-[11px] font-medium tracking-wide text-neutral-500 uppercase dark:text-fg-dim">Requests</span>
                    <span class="mt-1 text-xl font-semibold text-black tabular-nums dark:text-fg" title={overview.requestsTitle}>{overview.requestsCompact}</span>
                    <div class="mt-auto pt-3">
                        <Sparkline id="{chartId}-spark-requests" values={traffic.requestsSpark} categories={traffic.sparkCategories}
                            colorVar="--chart-status-3xx" label="Requests" />
                    </div>
                </AppLink>
                <AppLink href={analyticsUrl} class={tile}>
                    <span class="flex items-center text-[11px] font-medium tracking-wide text-neutral-500 uppercase dark:text-fg-dim">
                        Unique visitors
                        {#if traffic.uniquesApproximate}
                            <span title={`Summed across ${traffic.serverCount} servers; visitors seen on multiple servers may be double-counted.`}
                                class="ml-1.5 inline-flex items-center rounded-full bg-amber-100 px-1.5 py-0.5 text-[9px] font-medium tracking-wide text-amber-700 uppercase dark:bg-amber-500/10 dark:text-amber-400">~ approximate</span>
                        {/if}
                    </span>
                    <span class="mt-1 text-xl font-semibold text-black tabular-nums dark:text-fg" title={overview.uniqueVisitorsTitle}>{overview.uniqueVisitors}</span>
                    <div class="mt-auto pt-3">
                        <Sparkline id="{chartId}-spark-visitors" values={traffic.uniquesSpark} categories={traffic.sparkCategories}
                            colorVar="--chart-status-2xx" label="Visitors" />
                    </div>
                </AppLink>
                <AppLink href={analyticsUrl} class={tile}>
                    <span class="text-[11px] font-medium tracking-wide text-neutral-500 uppercase dark:text-fg-dim">Bandwidth</span>
                    <span class="mt-1 text-xl font-semibold text-black tabular-nums dark:text-fg">{overview.bandwidth}</span>
                    <div class="mt-auto pt-3">
                        <Sparkline id="{chartId}-spark-bandwidth" values={traffic.bandwidthSpark} categories={traffic.sparkCategories}
                            colorVar="--chart-spark-bandwidth" label="Bandwidth" format="bytes" />
                    </div>
                </AppLink>
                <AppLink href={analyticsUrl} class={tile}>
                    <span class="text-[11px] font-medium tracking-wide text-neutral-500 uppercase dark:text-fg-dim">Error rate</span>
                    <span class="mt-1 text-xl font-semibold text-black tabular-nums dark:text-fg">{overview.errorRate}%</span>
                    <div class="mt-auto pt-3">
                        <Sparkline id="{chartId}-spark-errors" values={traffic.errorsSpark} categories={traffic.sparkCategories}
                            colorVar="--chart-status-5xx" label="Errors" />
                    </div>
                </AppLink>
            </div>
        </section>
    {/if}
</div>
