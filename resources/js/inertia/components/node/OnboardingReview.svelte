<script lang="ts" module>
    import type { ListboxOption, ListboxValue } from '@/components/ui/Listbox.svelte';

    export type ReviewStep = {
        form: { clusterMode: 'existing' | 'new'; clusterUuid: string; clusterName: string };
        clusters: ListboxOption[];
        hostDetails: Record<string, string>;
    };
</script>

<script lang="ts">
    // Step 2 of livewire/node/onboarding.blade.php: the cluster of the server.
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import { sectionRequest } from '@/components/resource/section';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { toast } from '@/lib/toast';
    import OnboardingDetails from './OnboardingDetails.svelte';

    let { review, installUrl }: { review: ReviewStep; installUrl: string } = $props();

    let clusterMode = $state(untrack(() => review.form.clusterMode));
    let clusterUuid = $state<ListboxValue>(untrack(() => review.form.clusterUuid));
    let clusterName = $state(untrack(() => review.form.clusterName));
    let cleanName = $state(untrack(() => review.form.clusterName));
    let errors = $state<Record<string, string>>({});
    let installing = $state(false);

    const modes = [
        { value: 'existing', title: 'Existing cluster', description: 'Add this server to a cluster.' },
        { value: 'new', title: 'New cluster', description: 'Create a private cluster.' },
    ] as const;

    async function install(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (installing) {
            return;
        }
        installing = true;
        cleanName = clusterName;
        const answer = await sectionRequest(installUrl, { clusterMode, clusterUuid, clusterName }, { reload: [] });
        errors = answer.errors;
        if (answer.ok) {
            router.reload({ onFinish: () => (installing = false) });
            return;
        }
        installing = false;
        if (Object.keys(errors).length > 0) {
            answer.body?.toasts?.forEach((item) => toast(item.type, item.title, item.description));
        }
    }
</script>

{#snippet detail(label: string, value: string)}
    <div>
        <dt class="text-neutral-500 dark:text-fg-faint">{label}</dt>
        <dd class="mt-0.5 font-medium">{value}</dd>
    </div>
{/snippet}

<form onsubmit={install}>
    <SettingsSection title="Server connected" helper="Review the cluster. Coolify will install missing components.">
        {#snippet badges()}<StatusBadge status="Connected" type="success" />{/snippet}
        {#snippet actions()}
            <Button type="submit" isHighlighted disabled={installing}>{installing ? 'Starting...' : 'Install server'}</Button>
        {/snippet}
        {#if review.clusters.length > 0}
            <div class="grid gap-3 sm:grid-cols-2" role="radiogroup" aria-label="Cluster">
                {#each modes as mode (mode.value)}
                    <label class="flex cursor-pointer items-start gap-2.5 rounded-lg border border-neutral-200 bg-white p-3 text-[12px] transition-colors hover:bg-neutral-50 has-[:checked]:border-coollabs/40 has-[:checked]:bg-coollabs/[0.06] dark:border-white/[0.08] dark:bg-white/[0.03] dark:hover:bg-white/[0.05] dark:has-[:checked]:border-warning/40 dark:has-[:checked]:bg-warning/[0.07]">
                        <input type="radio" name="clusterMode" bind:group={clusterMode} value={mode.value}
                            class="mt-0.5 size-4 shrink-0 border-neutral-300 text-coollabs focus:ring-coollabs dark:border-white/20 dark:bg-transparent dark:text-warning dark:focus:ring-warning">
                        <span class="min-w-0">
                            <strong class="block text-[13px] font-semibold text-black dark:text-fg">{mode.title}</strong>
                            <span class="text-neutral-500 dark:text-fg-dim">{mode.description}</span>
                        </span>
                    </label>
                {/each}
            </div>
        {/if}
        <div class="mt-4">
            {#if clusterMode === 'existing' && review.clusters.length > 0}
                <Listbox id="clusterUuid" label="Cluster" required placeholder="Select a cluster" options={review.clusters} bind:value={clusterUuid} error={errors.clusterUuid} />
            {:else}
                <Input id="clusterName" label="Cluster name" required bind:value={clusterName} dirty={clusterName !== cleanName} error={errors.clusterName} />
            {/if}
        </div>
        <OnboardingDetails summary="Technical details" class="mt-4">
            <dl class="grid grid-cols-2 gap-3 border-t border-neutral-200 p-3 text-[12px] dark:border-white/[0.08] sm:grid-cols-3">
                {#each Object.entries(review.hostDetails) as [label, value] (label)}
                    {@render detail(label, value)}
                {/each}
            </dl>
        </OnboardingDetails>
    </SettingsSection>
</form>
