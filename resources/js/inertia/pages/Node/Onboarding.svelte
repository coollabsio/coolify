<script lang="ts">
    // livewire/node/onboarding.blade.php (Livewire\Node\Onboarding): connect a server, choose its cluster, and follow the
    // installation. The server decides the step; `?server=` in the URL keeps it over a reload.
    import { pollProps } from '@/components/cluster/poll.svelte';
    import OnboardingConnect, { type ConnectionStep } from '@/components/node/OnboardingConnect.svelte';
    import OnboardingImageStorage from '@/components/node/OnboardingImageStorage.svelte';
    import OnboardingInstallation, { type InstallationStep } from '@/components/node/OnboardingInstallation.svelte';
    import OnboardingReview, { type ReviewStep } from '@/components/node/OnboardingReview.svelte';
    import BackLink from '@/components/ui/BackLink.svelte';

    let { step, connection, review, installation, urls }: {
        step: 1 | 2 | 3;
        /** The data of the current step; null for the other steps. */
        connection: ConnectionStep | null;
        review: ReviewStep | null;
        installation: InstallationStep | null;
        urls: {
            servers: string;
            privateKeys: string;
            projects: string;
            connect: string;
            node: { show: string; install: string; retry: string; imageStorage: string } | null;
        };
    } = $props();

    // wire:poll.2s="refreshStatus".
    pollProps(() => installation !== null && !['ready', 'failed'].includes(installation.status), ['step', 'installation'], 2);

    const steps = [[1, 'Connect'], [2, 'Install'], [3, 'Ready']] as const;
</script>

<div class="application-settings-form w-full">
    <header class="mb-5">
        <BackLink href={urls.servers}>Servers</BackLink>
        <h1 class="text-[24px]! leading-7! font-semibold! tracking-tight!">Add cluster server</h1>
        <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">Connect a server. Coolify installs and configures the required components.</p>
    </header>

    <ol class="mb-6 grid grid-cols-3 overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
        {#each steps as [number, label] (number)}
            <li class={['flex items-center gap-2 border-r border-neutral-200 px-3 py-3 last:border-r-0 dark:border-white/[0.08]',
                step >= number ? 'text-black dark:text-fg' : 'text-neutral-400 dark:text-fg-faint']}>
                <span class={['flex size-6 shrink-0 items-center justify-center rounded-full text-[11px] font-semibold',
                    step >= number ? 'bg-coollabs text-white' : 'bg-neutral-100 dark:bg-white/[0.06]']}>{number}</span>
                <span class="text-[12px] font-semibold">{label}</span>
            </li>
        {/each}
    </ol>

    {#if connection}
        <OnboardingConnect {connection} privateKeysUrl={urls.privateKeys} connectUrl={urls.connect} />
    {:else if review && urls.node}
        <OnboardingReview {review} installUrl={urls.node.install} />
    {:else if installation && urls.node}
        <div>
            <OnboardingInstallation {installation} nodeUrl={urls.node.show} retryUrl={urls.node.retry} projectsUrl={urls.projects} />
            {#if installation.imageStorage}
                <OnboardingImageStorage imageStorage={installation.imageStorage} saveUrl={urls.node.imageStorage} />
            {/if}
        </div>
    {/if}
</div>
