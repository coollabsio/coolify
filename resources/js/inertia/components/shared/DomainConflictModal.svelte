<script lang="ts" module>
    import type { Snippet } from 'svelte';

    /** One entry of checkDomainUsage()['conflicts'] (bootstrap/helpers/domains.php). */
    export type DomainConflict = {
        domain: string;
        resource_name: string;
        resource_type: string;
        resource_link?: string | null;
        service_name?: string | null;
    };

    export type DomainConflictModalProps = {
        conflicts: DomainConflict[];
        /** Shown while true and there are conflicts (Blade showModal). Cancel, Escape, and Proceed set it to false. */
        open: boolean;
        /** Proceed anyway (Blade confirmAction). */
        onconfirm: () => void;
        /** The list in the "What will happen if you continue?" callout (Blade $consequences slot). */
        consequences?: Snippet;
    };
</script>

<script lang="ts">
    // components/domain-conflict-modal.blade.php: the dialog of a submit whose domain other resources use.
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { trapFocus } from '@/lib/focusTrap';
    import { portal } from '@/lib/portal';
    import { easeIn, easeOut } from '@/lib/transitions';
    import type { TransitionConfig } from 'svelte/transition';

    let { conflicts, open = $bindable(), onconfirm, consequences }: DomainConflictModalProps = $props();

    const shown = $derived(open && conflicts.length > 0);

    // x-transition ease-out/ease-in duration-100: opacity-0 -translate-y-2 sm:scale-95 <-> opacity-100 translate-y-0 sm:scale-100.
    function dialogTransition(_node: Element, { easing }: { easing: (t: number) => number }): TransitionConfig {
        const scales = window.matchMedia('(min-width: 40rem)').matches;
        return {
            duration: 100,
            easing,
            css: (t) => `opacity: ${t}; transform: translateY(${(1 - t) * -0.5}rem)${scales ? ` scale(${0.95 + 0.05 * t})` : ''};`,
        };
    }

    function trap(node: HTMLElement): { destroy(): void } {
        const release = trapFocus(node);
        return { destroy: release };
    }

    function close(): void {
        open = false;
    }
</script>

<svelte:window onkeydown={(event) => shown && event.key === 'Escape' && close()} />

{#if shown}
    <div class="relative z-40 h-auto w-auto">
        <div use:portal class="fixed inset-0 z-99 flex min-h-full items-center justify-center overflow-y-auto p-4">
            <div class="absolute inset-0 bg-black/50 backdrop-blur-[2px]"></div>
            <div use:trap role="dialog" aria-modal="true" aria-labelledby="domain-conflict-modal-title"
                in:dialogTransition={{ easing: easeOut }} out:dialogTransition={{ easing: easeIn }}
                class="application-settings-form application-settings-section relative w-full lg:min-w-[36rem] lg:max-w-2xl"
                style="box-shadow: 0 0 0 1px var(--coollabs-hairline), var(--shadow-modal)">
                <header>
                    <h3 id="domain-conflict-modal-title">Domain already in use</h3>
                    <button type="button" onclick={close} aria-label="Close"
                        class="flex size-7 items-center justify-center rounded-md text-neutral-500 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg">
                        <Reicon name="x" class="size-4" />
                    </button>
                </header>
                <div class="application-settings-section-body">
                    <Callout type="danger" title="Domain conflict detected" class="mb-4">
                        The following domain(s) are already in use by other resources. Using the same domain for
                        multiple resources can cause routing conflicts and unpredictable behavior.
                    </Callout>

                    <div class="mb-4">
                        <ul class="space-y-2">
                            {#each conflicts as conflict, index (index)}
                                <li class="flex items-start text-[12px] leading-5 text-red-600 dark:text-red-400">
                                    <div>
                                        <strong>{conflict.domain}</strong> is used by
                                        <!-- Blade puts the space after the name inside the link, so the underline covers it. -->
                                        {#if conflict.resource_type === 'instance' || !conflict.resource_link}<strong>{conflict.resource_name}</strong> {:else}<a
                                            href={conflict.resource_link} target="_blank" class="underline hover:text-red-400">{conflict.resource_name} </a>{/if}({conflict.resource_type}{#if conflict.service_name}: {conflict.service_name}{/if})
                                    </div>
                                </li>
                            {/each}
                        </ul>
                    </div>

                    <Callout type="warning" title="What will happen if you continue?" class="mb-4">
                        {#if consequences}
                            {@render consequences()}
                        {:else}
                            <ul class="mt-2 ml-4 list-disc">
                                <li>Only one resource will be accessible at this domain</li>
                                <li>The routing behavior will be unpredictable</li>
                                <li>You may experience service disruptions</li>
                                <li>SSL certificates might not work correctly</li>
                            </ul>
                        {/if}
                    </Callout>

                    <div class="mt-4 flex flex-wrap justify-end gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                        <Button onclick={close}>Cancel</Button>
                        <Button isError onclick={() => { close(); onconfirm(); }}>Proceed anyway</Button>
                    </div>
                </div>
            </div>
        </div>
    </div>
{/if}
