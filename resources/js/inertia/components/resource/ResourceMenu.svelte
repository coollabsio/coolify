<script lang="ts">
    // The menu of components/{application,database,service}/configuration-sidebar.blade.php, with the deployment dot
    // (Livewire DeploymentDot), the server warning (Livewire ServerStatusBadge), the security dot, and the in-page
    // sections of the active item.
    import BetaBadge from '@/components/ui/BetaBadge.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { visit } from '@/lib/shell.svelte';
    import type { ResourceLayoutData, ResourceLive } from './types';

    let { layout, live }: { layout: ResourceLayoutData; live: ResourceLive } = $props();

    const ariaLabel = $derived({ application: 'Configuration sections', database: 'Database settings', service: 'Service settings' }[layout.type]);
    const securityDots: Record<string, { class: string; label: string }> = {
        update_now: { class: 'bg-error', label: 'Security: update now' },
        update_available: { class: 'bg-warning', label: 'Security: security update' },
    };

    let activeSection = $state('');

    function scrollTo(id: string): void {
        activeSection = id;
        if (layout.type === 'application') {
            history.replaceState(null, '', `#${id}`);
        }
        (window as unknown as { scrollToSettingsSection?: (target: string) => void }).scrollToSettingsSection?.(id);
    }
</script>

<nav aria-label={ariaLabel} class="grid grid-cols-1 gap-0.5">
    {#each layout.menu as group, groupIndex (group.group)}
        {#if groupIndex > 0}
            <div class="my-2 border-t border-neutral-200 dark:border-white/[0.06]" aria-hidden="true"></div>
        {/if}
        {#each group.items as item (item.key)}
            {#snippet link()}
                <a href={item.href} use:visit={item.navigate} class={['menu-item', item.active && 'menu-item-active']}>
                    <Reicon name={item.icon} class="menu-item-icon" />
                    <span class="menu-item-label">{item.label}</span>
                    {#if item.beta}
                        <BetaBadge class="ml-auto shrink-0" />
                    {/if}
                    {#if item.security && securityDots[item.security]}
                        <span role="img" aria-label={securityDots[item.security].label} data-tooltip={securityDots[item.security].label}
                            class={['ml-auto size-2 shrink-0 rounded-full', securityDots[item.security].class]}></span>
                    {/if}
                    {#if item.badge === 'deployment'}
                        <span class="ml-auto flex shrink-0 items-center">
                            {#if live.deploying}
                                <span role="img" aria-label="Deployment in progress" data-tooltip="Deployment in progress"
                                    class="size-2 animate-pulse rounded-full bg-warning"></span>
                            {/if}
                        </span>
                    {:else if item.badge === 'servers'}
                        <span class="shrink-0">
                            <span>
                                {#if live.serverWarning}
                                    <span title={live.serverWarning}>
                                        <svg class="w-4 h-4 text-error" viewBox="0 0 256 256" xmlns="http://www.w3.org/2000/svg">
                                            <path fill="currentColor"
                                                d="M240.26 186.1L152.81 34.23a28.74 28.74 0 0 0-49.62 0L15.74 186.1a27.45 27.45 0 0 0 0 27.71A28.31 28.31 0 0 0 40.55 228h174.9a28.31 28.31 0 0 0 24.79-14.19a27.45 27.45 0 0 0 .02-27.71m-20.8 15.7a4.46 4.46 0 0 1-4 2.2H40.55a4.46 4.46 0 0 1-4-2.2a3.56 3.56 0 0 1 0-3.73L124 46.2a4.77 4.77 0 0 1 8 0l87.44 151.87a3.56 3.56 0 0 1 .02 3.73M116 136v-32a12 12 0 0 1 24 0v32a12 12 0 0 1-24 0m28 40a16 16 0 1 1-16-16a16 16 0 0 1 16 16" />
                                        </svg>
                                    </span>
                                {/if}
                            </span>
                        </span>
                    {:else if item.badge === 'missing-env'}
                        <span class="ml-auto size-2 shrink-0 rounded-full bg-error" title="Required environment variables missing"></span>
                    {/if}
                </a>
                {#if item.active && item.sections.length}
                    <div class="nav-children flex flex-col gap-0.5 py-1">
                        {#each item.sections as section (section.id)}
                            <button type="button" class={['menu-subitem', activeSection === section.id && 'menu-subitem-active']} onclick={() => scrollTo(section.id)}>
                                {#if layout.type === 'service'}
                                    <span class="menu-item-label truncate text-left" title={section.label}>{section.label}</span>
                                {:else}
                                    <span class="menu-item-label text-left">{section.label}</span>
                                {/if}
                            </button>
                        {/each}
                    </div>
                {/if}
            {/snippet}
            {#if layout.type === 'application'}
                <!-- The application menu wraps each item (wire:key group). -->
                <div>{@render link()}</div>
            {:else}
                {@render link()}
            {/if}
        {/each}
    {/each}
</nav>
