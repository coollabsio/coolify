<script lang="ts">
    // The "Load pull requests" dialog of livewire/project/cluster-application/previews.blade.php.
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import SkeletonList from '@/components/ui/skeleton/List.svelte';
    import { sectionRequest } from '../../section';

    type PullRequest = { number: number; title: string; html_url: string; from_fork: boolean };

    let { host, url, deploying, ondeploy }: {
        host: string;
        url: string;
        /** The number of the pull request that is being deployed. */
        deploying: number | null;
        ondeploy: (number: number) => void;
    } = $props();

    let pullRequests = $state<PullRequest[]>([]);
    let rateLimitRemaining = $state<number | null>(null);
    let loading = $state(false);

    async function load(): Promise<void> {
        loading = true;
        const { body } = await sectionRequest<{ pullRequests?: PullRequest[]; rateLimitRemaining?: number | null }>(url, {}, { reload: [] });
        loading = false;
        // A failed load keeps the loaded list.
        pullRequests = body?.pullRequests ?? pullRequests;
        rateLimitRemaining = body?.pullRequests ? (body.rateLimitRemaining ?? null) : 0;
    }
</script>

<ModalInput title="Pull requests" subtitle="Load open pull requests from {host}, then deploy a preview." isLarge>
    {#snippet content()}
        <Button onclick={load} {loading}>Load pull requests</Button>
    {/snippet}
    {#snippet headerActions()}
        {#if rateLimitRemaining !== null}
            <span class="text-xs text-neutral-500 dark:text-fg-dim">{rateLimitRemaining} requests remaining</span>
        {/if}
        <Button onclick={load} {loading}>Refresh</Button>
    {/snippet}

    <div class="-m-4">
        {#if loading}
            <SkeletonList rows={3} label="Loading pull requests" />
        {:else}
            {#each pullRequests as pullRequest (pullRequest.number)}
                <div class="flex flex-col gap-3 border-b border-neutral-200 px-4 py-3.5 last:border-b-0 sm:flex-row sm:items-center dark:border-white/[0.07]">
                    <div class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 font-mono text-xs font-semibold text-neutral-600 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:text-fg-dim dark:ring-white/[0.07]">
                        #{pullRequest.number}
                    </div>
                    <div class="min-w-0 flex-1">
                        <h4 class="truncate text-sm font-semibold text-black dark:text-fg">{pullRequest.title}</h4>
                        <div class="mt-1 flex items-center gap-2 text-xs text-neutral-500 dark:text-fg-dim">
                            {#if pullRequest.from_fork}
                                <span class="font-semibold text-warning">From a fork</span>
                            {/if}
                            <a target="_blank" rel="noopener noreferrer" class="inline-flex items-center gap-1 hover:text-coollabs dark:hover:text-brand-light" href={pullRequest.html_url}>
                                Open on {host}
                                <ExternalLink />
                            </a>
                        </div>
                    </div>
                    <div class="flex shrink-0 items-center gap-2">
                        <Button onclick={() => ondeploy(pullRequest.number)} loading={deploying === pullRequest.number}>Deploy preview</Button>
                    </div>
                </div>
            {:else}
                <Empty size="sm" title="No open pull requests" description="No open pull requests were found for this repository." iconName="sources" />
            {/each}
        {/if}
    </div>
</ModalInput>
