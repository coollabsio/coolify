<script lang="ts" module>
    import type { Snippet } from 'svelte';
    import type { ClassValue } from 'svelte/elements';

    export type SettingsSubsectionProps = {
        title: string;
        /** Helper text, or a snippet for text with markup, behind the info icon after the title. */
        helper?: string | Snippet | null;
        /** The first sub-section of a card has no top divider. */
        first?: boolean;
        id?: string;
        class?: ClassValue;
        children?: Snippet;
        actions?: Snippet;
    };
</script>

<script lang="ts">
    // components/application/settings-subsection.blade.php: a titled part of a SettingsSection card, with a
    // divider above it (except the first one) and optional actions at the end of the title row.
    import Helper from './Helper.svelte';

    let { title, helper = null, first = false, id, class: className = '', children, actions }: SettingsSubsectionProps = $props();
</script>

<section {id} class={[!first && 'mt-5 border-t border-neutral-200 pt-5 dark:border-white/[0.07]', className]}>
    <div class="mb-3 flex flex-wrap items-center justify-between gap-3">
        <h3 class="flex items-center gap-1.5 text-sm! font-semibold! text-black dark:text-fg">
            {title}
            {#if helper}
                <Helper {helper} label={`More information about ${title}`} />
            {/if}
        </h3>
        {#if actions}
            <div class="flex min-w-0 flex-wrap items-center gap-2">
                {@render actions()}
            </div>
        {/if}
    </div>
    {@render children?.()}
</section>
