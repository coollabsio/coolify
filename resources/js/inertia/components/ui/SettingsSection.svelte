<script lang="ts" module>
    import type { Snippet } from 'svelte';
    import type { ClassValue } from 'svelte/elements';

    export type SettingsSectionProps = {
        title: string;
        /** Helper text, or a snippet for text with markup, behind the underlined title or the info icon. */
        description?: string | Snippet | null;
        helper?: string | Snippet | null;
        /** The body has no padding (lists and tables that reach the card edges). */
        flush?: boolean;
        /** Only the title row shows until the user opens the card. */
        collapsible?: boolean;
        open?: boolean;
        id?: string;
        class?: ClassValue;
        children?: Snippet;
        badges?: Snippet;
        actions?: Snippet;
    };
</script>

<script lang="ts">
    // components/application/settings-section.blade.php: the settings card with a title row (title, helper,
    // badges, actions) and a body. A collapsible card opens on the window event
    // `open-settings-section` with `detail.id` equal to its id, and scrolls into view.
    import { tick } from 'svelte';
    import Helper from './Helper.svelte';
    import Reicon from './Reicon.svelte';

    let { title, description = null, helper = null, flush = false, collapsible = false, open: initiallyOpen = false, id, class: className = '', children, badges, actions }: SettingsSectionProps = $props();

    const fallbackId = $props.id();
    // svelte-ignore state_referenced_locally
    let open = $state(initiallyOpen);
    let section = $state<HTMLElement>();
    const help = $derived(description ?? helper);
    const bodyId = $derived(collapsible ? `${id || `section-${fallbackId}`}-body` : undefined);
    // A card with nothing in its body shows only its title row.
    const hasBody = $derived(collapsible || children !== undefined);

    async function openFromEvent(event: Event): Promise<void> {
        if (!collapsible || !id || (event as CustomEvent<{ id?: string } | null>).detail?.id !== id) {
            return;
        }
        open = true;
        await tick();
        section?.scrollIntoView({ behavior: window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth', block: 'start' });
    }

    $effect(() => {
        window.addEventListener('open-settings-section', openFromEvent);

        return () => window.removeEventListener('open-settings-section', openFromEvent);
    });
</script>

<section bind:this={section} {id} class={['application-settings-section', className]} data-settings-section-title={title}>
    <header class={[(collapsible ? !open : !hasBody) && 'is-collapsed']}>
        <div class={['min-w-0 py-0.5', badges && 'flex flex-wrap items-baseline gap-x-2 gap-y-1']}>
            {#if collapsible}
                <h3 class={[help && 'flex items-center gap-1.5']}>
                    <button type="button" class="settings-section-toggle" onclick={() => (open = !open)}
                        aria-expanded={open ? 'true' : 'false'} aria-controls={bodyId}>
                        <Reicon name="chevron-down" class={['size-3.5 shrink-0 transition-transform duration-150', open ? 'rotate-0' : '-rotate-90']} />
                        <span>{title}</span>
                    </button>
                    {#if help}
                        <Helper helper={help} label={`More information about ${title}`} />
                    {/if}
                </h3>
            {:else if help}
                <h3>
                    <Helper helper={help} label={`More information about ${title}`}>
                        {#snippet trigger()}
                            <span class="underline underline-offset-4">{title}</span>
                        {/snippet}
                    </Helper>
                </h3>
            {:else}
                <h3>{title}</h3>
            {/if}
            {@render badges?.()}
        </div>
        {#if actions}
            <div class="flex min-w-0 max-w-full flex-wrap items-center gap-2">
                {@render actions()}
            </div>
        {/if}
    </header>
    {#if hasBody}
        <div id={bodyId} style={collapsible && !open ? 'display: none;' : undefined} class={['application-settings-section-body', flush && 'is-flush']}>
            {@render children?.()}
        </div>
    {/if}
</section>
