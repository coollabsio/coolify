<script lang="ts">
    // components/deployment/configuration-diff.blade.php: the changes of a configuration diff, by section.
    import Reicon from '@/components/ui/Reicon.svelte';
    import type { ConfigurationChange, ConfigurationDiff } from './types';

    let { diff, compact = true }: { diff: ConfigurationDiff | null | undefined; compact?: boolean } = $props();

    let expandedRows = $state<Record<string, boolean>>({});

    const sections = $derived.by(() => {
        const groups = new Map<string, ConfigurationChange[]>();
        for (const change of diff?.changes ?? []) {
            const label = String(change.section_label ?? '');
            groups.set(label, [...(groups.get(label) ?? []), change]);
        }
        return [...groups.entries()];
    });

    /** Str::limit($value, 24). */
    function limit(value: string): string {
        const characters = [...value];
        return characters.length > 24 ? `${characters.slice(0, 24).join('').trimEnd()}...` : value;
    }
</script>

{#if (diff?.changes ?? []).length > 0}
    <div class={compact ? 'space-y-3' : 'space-y-5'}>
        {#each sections as [sectionLabel, changes] (sectionLabel)}
            <div>
                <h4 class={['font-semibold uppercase tracking-wide text-neutral-500 dark:text-fg-faint', compact ? 'mb-1 text-[10px]' : 'mb-2 text-[11px]']}>
                    {sectionLabel}
                </h4>

                <div class="overflow-x-auto rounded-md ring-1 ring-neutral-200 dark:ring-white/[0.08]">
                    <div class="min-w-[560px]">
                        <div class={['grid grid-cols-[minmax(8rem,0.75fr)_minmax(12rem,1fr)_1.25rem_minmax(12rem,1fr)_1.5rem] items-center text-[10px] font-medium text-neutral-500 dark:bg-white/[0.04] dark:text-fg-faint bg-neutral-100', compact ? 'gap-2 px-2 py-1' : 'gap-3 px-3 py-2']}>
                            <div>Field</div>
                            <div>Current</div>
                            <div></div>
                            <div>New</div>
                            <div></div>
                        </div>

                        <div class="divide-y divide-neutral-200 bg-white dark:divide-white/[0.07] dark:bg-transparent">
                            {#each changes as change, index (String(change.key ?? index))}
                                {@const changeKey = String(change.key ?? '')}
                                {@const expandable = Boolean(change.expandable)}
                                {@const oldDisplay = String(change.old_display_value ?? '')}
                                {@const newDisplay = String(change.new_display_value ?? '')}
                                {@const oldFull = change.old_full_value == null ? oldDisplay : String(change.old_full_value)}
                                {@const newFull = change.new_full_value == null ? newDisplay : String(change.new_full_value)}
                                {@const label = String(change.label ?? '')}
                                {@const rowExpandable = expandable || [...label].length > 24}
                                {@const expanded = Boolean(expandedRows[changeKey])}
                                <div class={['grid grid-cols-[minmax(8rem,0.75fr)_minmax(12rem,1fr)_1.25rem_minmax(12rem,1fr)_1.5rem] items-start transition-colors hover:bg-neutral-50 dark:hover:bg-white/[0.025]', compact ? 'gap-2 px-2 py-1.5 text-xs' : 'gap-3 px-3 py-2.5 text-sm']}>
                                    <div class="min-w-0 font-medium text-neutral-900 dark:text-fg">
                                        {#if rowExpandable}
                                            <div class={['break-words', !expanded && 'truncate']}>{expanded ? label : limit(label)}</div>
                                        {:else}
                                            {label}
                                        {/if}
                                        {#if change.impact === 'build'}
                                            <span title="This change alters the image, so Coolify must build it again."
                                                class="mt-0.5 flex w-fit items-center rounded px-1 text-[10px] font-medium leading-4 bg-amber-100 text-amber-800 dark:bg-warning/10 dark:text-warning">
                                                Rebuild
                                            </span>
                                        {:else}
                                            <span title="A restart applies this change. The current image is reused."
                                                class="mt-0.5 flex w-fit items-center rounded px-1 text-[10px] font-medium leading-4 bg-neutral-100 text-neutral-600 dark:bg-white/[0.06] dark:text-fg-dim">
                                                Restart
                                            </span>
                                        {/if}
                                    </div>

                                    <div class="min-w-0 text-red-600 dark:text-red-400">
                                        {#if expandable}
                                            <div class={['break-words', expanded ? 'whitespace-pre-wrap' : 'truncate']}>{expanded ? oldFull : oldDisplay}</div>
                                        {:else}
                                            <div class="truncate">{oldDisplay}</div>
                                        {/if}
                                    </div>

                                    <div class="flex justify-center pt-0.5 text-neutral-400 dark:text-fg-faint">
                                        <Reicon name="arrow-right" class="size-3" />
                                    </div>

                                    <div class="min-w-0 text-emerald-600 dark:text-emerald-400">
                                        {#if expandable}
                                            <div class={['break-words', expanded ? 'whitespace-pre-wrap' : 'truncate']}>{expanded ? newFull : newDisplay}</div>
                                        {:else}
                                            <div class="truncate">{newDisplay}</div>
                                        {/if}
                                    </div>

                                    <div class="flex justify-end">
                                        {#if rowExpandable}
                                            <button type="button" onclick={() => (expandedRows[changeKey] = !expanded)} aria-expanded={expanded} title="Toggle full value"
                                                class="flex size-5 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-neutral-700 dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg">
                                                <Reicon name={expanded ? 'eye-off2' : 'eye'} class="size-3" />
                                            </button>
                                        {/if}
                                    </div>
                                </div>
                            {/each}
                        </div>
                    </div>
                </div>
            </div>
        {/each}
    </div>
{/if}
