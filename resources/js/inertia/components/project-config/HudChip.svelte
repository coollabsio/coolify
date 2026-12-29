<script lang="ts">
    // components/project-config/hud-chip.blade.php: the top bar chip of a resource that coolify.json manages, with a
    // popover that explains it.
    import type { ConfigLink } from '@/components/resource/types';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { clickOutside } from '@/lib/shell.svelte';
    import { fly, fade } from 'svelte/transition';

    let { configLink }: { configLink: ConfigLink } = $props();

    let open = $state(false);
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && (open = false)} />

<div class="relative" use:clickOutside={() => (open = false)}>
    <button type="button" aria-label="Managed by coolify.json" aria-haspopup="dialog" aria-expanded={open} onclick={() => (open = !open)}
        class="flex h-8 items-center justify-center gap-1.5 rounded-lg px-2 text-neutral-600 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-dim dark:hover:bg-white/[0.06] dark:hover:text-fg">
        <Reicon name="file-content" class="size-4" />
        <span class="hidden text-xs font-medium lg:inline">coolify.json</span>
    </button>
    {#if open}
        <div role="dialog" aria-label="Managed by coolify.json" in:fly={{ y: -4, duration: 150 }} out:fade={{ duration: 100 }}
            class="surface-popover fixed top-14 left-1/2 z-[1100] w-[calc(100vw-2rem)] max-w-sm -translate-x-1/2 rounded-lg p-3 lg:absolute lg:top-full lg:right-0 lg:left-auto lg:mt-2 lg:translate-x-0">
            <div class="flex items-start gap-2.5">
                <span class="flex size-7 shrink-0 items-center justify-center rounded-md bg-neutral-100 text-neutral-600 dark:bg-white/[0.06] dark:text-fg-dim">
                    <Reicon name="file-content" class="size-4" />
                </span>
                <div class="min-w-0 flex-1">
                    <p class="text-[13px] font-semibold leading-4 text-neutral-950 dark:text-fg">Managed by coolify.json</p>
                    <p class="mt-1 text-[12px] leading-4 text-neutral-600 dark:text-fg-dim">
                        {#if !configLink.url}
                            Settings come from a coolify.json file.
                        {:else if configLink.isGit}
                            Settings come from <code>{configLink.filePath}</code> in <span class="break-all">{configLink.repository}</span>
                            on {configLink.branch}{#if configLink.commit}, commit <code>{configLink.commit}</code>{/if}.
                            Change the file and push to update them.
                        {:else}
                            Settings come from a coolify.json file applied through the API.
                        {/if}
                        Deploys, logs, and the terminal work as usual.
                    </p>
                    {#if configLink.url}
                        <AppLink href={configLink.url}
                            class="mt-2 inline-flex items-center gap-0.5 text-[12px] font-semibold text-coollabs transition-colors hover:text-coollabs-100 dark:text-brand-light dark:hover:text-brand-light/80">
                            Open Config as code
                            <Reicon name="arrow-right" class="size-2.5" />
                        </AppLink>
                    {/if}
                </div>
            </div>
        </div>
    {/if}
</div>
