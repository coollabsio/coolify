<script lang="ts">
    // The "Move to another server" dialog of livewire/project/cluster-application/show.blade.php (moveWorkload). A
    // selection loads the texts for the selected servers (App\Support\ClusterMoveOptions).
    import { untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import type { ClusterMove } from './clusterTypes';
    import { sectionRequest } from './section';

    let { open = $bindable(false), move: initialMove, name, kind, actionUrl, onmoved }: {
        open?: boolean;
        move: ClusterMove;
        name: string;
        kind: string;
        actionUrl: (action: string) => string;
        onmoved: (redirect: string) => void;
    } = $props();

    let selectedMove = $state<ClusterMove | null>(null);
    let source = $state(untrack(() => initialMove.sources[0]?.value ?? ''));
    let target = $state('');
    let errors = $state<Record<string, string>>({});
    let moving = $state(false);
    let request = 0;

    const move = $derived(selectedMove ?? initialMove);

    $effect(() => {
        const { sources } = initialMove;
        untrack(() => {
            selectedMove = null;
            if (!sources.some((option) => option.value === source)) {
                source = sources[0]?.value ?? '';
            }
        });
    });

    async function loadOptions(): Promise<void> {
        const current = ++request;
        const result = await sectionRequest<{ move: ClusterMove | null }>(actionUrl('move-options'), { moveSource: source, moveTarget: target }, { reload: [] });
        if (current === request && result.ok && result.body?.move) {
            selectedMove = result.body.move;
        }
    }

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        moving = true;
        const result = await sectionRequest<{ redirect?: string }>(actionUrl('move'), { moveSource: source, moveTarget: target }, { reload: [] });
        moving = false;
        errors = result.errors;
        if (result.ok && result.body?.redirect) {
            target = '';
            open = false;
            onmoved(result.body.redirect);
        }
    }
</script>

<ModalInput title="Move to another server" subtitle={name} bind:open>
    {#snippet content()}<button type="button">Move</button>{/snippet}
    <form onsubmit={submit} class="flex flex-col gap-4">
        {#if move.sources.length > 1}
            <Listbox id="cluster-application-move-source" label="From server" placeholder="Select a server" options={move.sources}
                bind:value={source} onchange={loadOptions} error={errors.moveSource} portal required />
        {/if}
        <Listbox id="cluster-application-move-target" label="Target server" placeholder="Select a server" options={move.targets}
            bind:value={target} onchange={loadOptions} error={errors.moveTarget} portal required />
        {#if move.group.length > 0}
            <div class="text-[12px] text-neutral-500 dark:text-fg-dim">
                <p class="font-medium text-warning">These services share a volume with this one and move with it:</p>
                <ul class="list-disc pl-4">
                    {#each move.group as service (service)}
                        <li class="font-mono">{service}</li>
                    {/each}
                </ul>
                <p>They all stop for the final copy of the volumes and start on the target server in their depends_on order.</p>
            </div>
        {/if}
        {#if move.image}
            {#if move.image.error}
                <Callout type="warning" title="The image cannot move">{move.image.error}</Callout>
            {:else}
                <p class="text-[12px] text-neutral-500 dark:text-fg-dim">The target server copies the image from the source server. Only the missing layers move.</p>
            {/if}
        {/if}
        {#if move.recovery}
            <div class="flex flex-col gap-2 text-[12px] text-neutral-500 dark:text-fg-dim">
                <p class="font-medium text-error">Server {move.recovery.source} is offline.</p>
                {#if move.recovery.error}
                    <p class="text-error">{move.recovery.error}</p>
                {:else}
                    <p>The {kind} starts on the target server. Its old container on {move.recovery.source} is removed when that server comes back.</p>
                {/if}
            </div>
        {:else}
            <p class="text-[12px] text-neutral-500 dark:text-fg-dim">
                The {kind} keeps running on its current server until it is ready on the target server.
            </p>
        {/if}
        <div class="flex justify-end">
            <Button type="submit" isHighlighted loading={moving} disabled={Boolean(move.recovery?.error) || Boolean(move.image?.error)}>
                {move.recovery ? 'Recover on target server' : `Move ${kind}`}
            </Button>
        </div>
    </form>
</ModalInput>
