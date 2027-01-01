<script lang="ts" module>
    export type KeyOption = { id: number; name: string; description: string | null };
</script>

<script lang="ts">
    // The "Private repository" step of livewire/project/new/github-private-repository-deploy-key.blade.php and its cluster version.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';

    let { privateKeys, privateKeysUrl, onselect }: { privateKeys: KeyOption[]; privateKeysUrl: string; onselect: (id: number) => void } = $props();
</script>

<section class="application-settings-section">
    <div class="application-settings-section-header">
        <div>
            <h2>Private repository</h2>
            <p>Choose the SSH key Coolify will use to clone this repository.</p>
        </div>
    </div>
    <div class="application-settings-section-body p-0!">
        {#each privateKeys as key (key.id)}
            <button type="button"
                class="group flex w-full items-center gap-3 border-b border-neutral-200 px-4 py-3 text-left transition-colors last:border-b-0 hover:bg-neutral-50 dark:border-white/[0.06] dark:hover:bg-white/[0.025]"
                onclick={() => onselect(key.id)}>
                <div class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
                    <Reicon name="keys" />
                </div>
                <div class="min-w-0 flex-1">
                    <div class="truncate text-sm font-semibold text-black dark:text-fg">{key.name}</div>
                    <p class="mt-0.5 truncate text-xs text-neutral-500 dark:text-fg-dim">
                        {key.description || 'SSH deploy key'}
                    </p>
                </div>
            </button>
        {:else}
            <Empty title="No private keys" description="Create an SSH key before connecting a private repository." iconName="keys">
                <AppLink class="button" href={privateKeysUrl}>
                    Create private key
                </AppLink>
            </Empty>
        {/each}
    </div>
</section>
