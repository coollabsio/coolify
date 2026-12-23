<script lang="ts">
    // The "Switch to labels managed by Coolify?" dialog of livewire/project/application/general.blade.php: the hosts
    // that only the manual labels route. Escape and Cancel call oncancel, "Switch anyway" calls onconfirm.
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import { trapFocus } from '@/lib/focusTrap';
    import { portal } from '@/lib/portal';

    let { hosts, onconfirm, oncancel }: { hosts: string[]; onconfirm: () => void; oncancel: () => void } = $props();

    function trap(node: HTMLElement): { destroy(): void } {
        const release = trapFocus(node);
        return { destroy: release };
    }
</script>

<svelte:window onkeydown={(event) => hosts.length > 0 && event.key === 'Escape' && oncancel()} />

{#if hosts.length > 0}
    <div class="relative h-auto w-auto">
        <div use:portal class="fixed inset-0 z-99 flex min-h-full items-center justify-center overflow-y-auto p-4">
            <div class="absolute inset-0 bg-black/50 backdrop-blur-[2px]"></div>
            <div use:trap role="dialog" aria-modal="true" aria-labelledby="managed-labels-switch-title"
                class="application-settings-form application-settings-section relative w-full lg:min-w-[36rem] lg:max-w-2xl"
                style="box-shadow: 0 0 0 1px var(--coollabs-hairline), var(--shadow-modal)">
                <header>
                    <h3 id="managed-labels-switch-title">Switch to labels managed by Coolify?</h3>
                </header>
                <div class="application-settings-section-body">
                    <Callout type="warning" title="These hosts will stop working" class="mb-4">
                        Coolify makes the labels from the domains on the Domains page. Your labels route these hosts, but the domains do not contain them:
                        <ul class="mt-2 ml-4 list-disc">
                            {#each hosts as url (url)}
                                <li><strong>{url}</strong></li>
                            {/each}
                        </ul>
                        <p class="mt-2">To keep them, add them on the Domains page after the switch, then redeploy.</p>
                    </Callout>
                    <div class="mt-4 flex flex-wrap justify-end gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                        <Button onclick={oncancel}>Cancel</Button>
                        <Button isError onclick={onconfirm}>Switch anyway</Button>
                    </div>
                </div>
            </div>
        </div>
    </div>
{/if}
