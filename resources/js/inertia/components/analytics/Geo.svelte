<script lang="ts">
    // livewire/traffic/_geo.blade.php: the "Locations" card, a dotted WebGL globe (resources/js/traffic-globe.js,
    // cobe) beside the ranked country or city list. The Countries / Cities choice is saved per browser; hovering a row
    // rotates the globe to it.
    import Empty from '@/components/ui/Empty.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import type { AnalyticsData, GeoMarkers } from './types';

    type GlobeController = { update(markers: unknown[], dark: boolean): void; focus(target: string | [number, number]): void; resume(): void; destroy(): void };
    type GlobeWindow = Window & { mountTrafficGlobe?: (canvas: HTMLCanvasElement, markers: unknown[], dark: boolean) => GlobeController };

    let { chartId, geo }: { chartId: string; geo: AnalyticsData['geo'] } = $props();

    // Storage can be blocked (sandboxed iframe, privacy mode, full quota); the switch then works without saving.
    let view = $state<'countries' | 'cities'>((() => {
        try {
            return localStorage.getItem('traffic-geo-view') === 'cities' ? 'cities' : 'countries';
        } catch {
            return 'countries';
        }
    })());

    function setView(next: 'countries' | 'cities'): void {
        view = next;
        try {
            localStorage.setItem('traffic-geo-view', next);
        } catch {
            // Not saved.
        }
    }

    let canvas = $state<HTMLCanvasElement>();
    let controller: GlobeController | null = null;
    const hasData = $derived(geo.countries.length > 0);
    const isDark = (): boolean => document.documentElement.classList.contains('dark');
    // City markers in the Cities view; country markers when there are no cities.
    const markers = (markersOf: GeoMarkers, current: string): unknown[] => (current === 'cities' && markersOf.cities.length ? markersOf.cities : markersOf.countries);

    async function mountGlobe(element: HTMLCanvasElement): Promise<void> {
        // @ts-expect-error resources/js/traffic-globe.js has no types; it sets window.mountTrafficGlobe.
        await import('../../../traffic-globe.js');
        const mount = (window as GlobeWindow).mountTrafficGlobe;
        if (mount && element.isConnected && !controller) {
            controller = mount(element, markers(geo.markers, view), isDark());
        }
    }

    // The canvas exists only while there is country data; the globe mounts and unmounts with it.
    $effect(() => {
        const element = canvas;
        if (!element) {
            return;
        }
        mountGlobe(element);

        return () => {
            controller?.destroy();
            controller = null;
        };
    });

    $effect(() => {
        const next = markers(geo.markers, view);
        controller?.update(next, isDark());
    });

    const viewButton = 'h-7 rounded-md px-2.5 text-[12px] font-medium transition-colors';
    const viewButtonActive = 'bg-white text-black shadow-sm ring-1 ring-neutral-200 dark:bg-white/[0.09] dark:text-fg dark:ring-white/[0.08]';
    const viewButtonInactive = 'text-neutral-500 hover:text-black dark:text-fg-faint dark:hover:text-fg';
    const listClass = 'max-h-[320px] overflow-y-auto pr-1 scrollbar-thin scrollbar-track-transparent scrollbar-thumb-neutral-300 dark:scrollbar-thumb-white/10';
    const rowClass = 'group flex min-h-10 items-center gap-3 rounded-md px-2 py-1.5 transition-colors hover:bg-neutral-50 dark:hover:bg-white/[0.03]';
    const hideImage = (event: Event): void => {
        (event.currentTarget as HTMLImageElement).style.visibility = 'hidden';
    };
</script>

{#snippet flagOf(flag: string | null, flag2x: string | null)}
    {#if flag}
        <img src={flag} srcset="{flag2x} 2x" alt="" loading="lazy" width="20" height="15"
            class="h-[15px] w-5 shrink-0 rounded-[2px] object-cover ring-1 ring-black/5 dark:ring-white/10" onerror={hideImage}>
    {:else}
        <span class="w-5 shrink-0 text-center text-[14px] leading-none" aria-hidden="true">🌐</span>
    {/if}
{/snippet}

<SettingsSection id="analytics-country-section" title="Locations" helper="Request volume by visitor country and city for the selected range." flush>
    {#snippet actions()}
        {#if hasData}
            <div class="inline-flex items-center gap-0.5 rounded-lg bg-neutral-100 p-1 dark:bg-white/[0.04]" role="group" aria-label="Location detail">
                {#each [['countries', 'Countries'], ['cities', 'Cities']] as [key, label] (key)}
                    <button type="button" onclick={() => setView(key as 'countries' | 'cities')} aria-pressed={view === key ? 'true' : 'false'}
                        class="{viewButton} {view === key ? viewButtonActive : viewButtonInactive}">{label}</button>
                {/each}
            </div>
        {/if}
    {/snippet}

    <div class="flex flex-col">
        {#if !hasData}
            <Empty size="sm" title="No data" description="No country data for the selected range." iconName="network" />
        {:else}
            <div class="grid grid-cols-1 items-start gap-4 border-b border-neutral-200 p-4 lg:grid-cols-[2fr_3fr] dark:border-white/[0.07]">
                <div class="flex items-center justify-center">
                    <div class="relative aspect-square w-full max-w-[320px]">
                        <canvas bind:this={canvas} id="{chartId}-globe" class="h-full w-full [touch-action:none]" style="width: 100%; height: 100%;"></canvas>
                    </div>
                </div>

                <div class="min-w-0">
                    <div class={listClass} hidden={view !== 'countries'}>
                        {#each geo.countries as row (row.key)}
                            <!-- svelte-ignore a11y_no_static_element_interactions -->
                            <div class={rowClass}
                                onmouseenter={() => row.code !== '' && controller?.focus(row.code)}
                                onmouseleave={() => row.code !== '' && controller?.resume()}>
                                {@render flagOf(row.flag, row.flag2x)}
                                <span class="min-w-0 flex-1 truncate text-[12px] text-black dark:text-fg">{row.name}</span>
                                <div class="hidden h-1 w-16 shrink-0 overflow-hidden rounded-full bg-neutral-100 sm:block dark:bg-white/[0.06]">
                                    <div class="h-full rounded-full bg-[var(--chart-status-3xx)]" style="width: {row.width}%;"></div>
                                </div>
                                <span class="w-12 shrink-0 text-right text-[12px] font-medium tabular-nums text-black dark:text-fg" title={row.requestsTitle}>{row.requestsText}</span>
                                <span class="hidden w-16 shrink-0 text-right text-[11px] tabular-nums text-neutral-400 sm:inline dark:text-fg-faint">{row.bytesText}</span>
                            </div>
                        {/each}
                    </div>

                    <div class={listClass} hidden={view !== 'cities'}>
                        {#each geo.cities as row (row.key)}
                            <!-- svelte-ignore a11y_no_static_element_interactions -->
                            <div class={rowClass}
                                onmouseenter={() => row.lat !== null && row.lon !== null && controller?.focus([row.lat, row.lon])}
                                onmouseleave={() => row.lat !== null && row.lon !== null && controller?.resume()}>
                                {@render flagOf(row.flag, row.flag2x)}
                                <span class="flex min-w-0 flex-1 items-baseline gap-2" title={row.label}>
                                    <span class="truncate text-[12px] text-black dark:text-fg">{row.name}</span>
                                    {#if row.detail !== ''}
                                        <span class="hidden shrink-0 text-[11px] text-neutral-400 md:inline dark:text-fg-faint">{row.detail}</span>
                                    {/if}
                                </span>
                                <div class="hidden h-1 w-16 shrink-0 overflow-hidden rounded-full bg-neutral-100 sm:block dark:bg-white/[0.06]">
                                    <div class="h-full rounded-full bg-[var(--chart-status-3xx)]" style="width: {row.width}%;"></div>
                                </div>
                                <span class="w-12 shrink-0 text-right text-[12px] font-medium tabular-nums text-black dark:text-fg" title={row.requestsTitle}>{row.requestsText}</span>
                                <span class="hidden w-16 shrink-0 text-right text-[11px] tabular-nums text-neutral-400 sm:inline dark:text-fg-faint">{row.bytesText}</span>
                            </div>
                        {:else}
                            <Empty size="sm" title="No city data" description="No city data for the selected range." iconName="network" />
                        {/each}
                    </div>
                </div>
            </div>

            {#if geo.attribution}
                <p class="px-4 py-2 text-[11px] text-neutral-400 dark:text-fg-faint">{geo.attribution}</p>
            {/if}
        {/if}
    </div>
</SettingsSection>
