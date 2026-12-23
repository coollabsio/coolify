<script lang="ts">
    // livewire/upgrade.blade.php (the shell button, not the full button of the Updates settings page): the
    // "Update available" badge and the upgrade dialog with its progress. State: the `upgrade` shared prop
    // (App\Actions\Server\CheckCoolifyUpgrade, instance admins only); actions: Web\UpgradeController.
    import { onDestroy } from 'svelte';
    import type { TransitionConfig } from 'svelte/transition';
    import Button from '@/components/ui/Button.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { trapFocus } from '@/lib/focusTrap';
    import { portal } from '@/lib/portal';
    import { visit } from '@/lib/shell.svelte';
    import { easeIn, easeOut } from '@/lib/transitions';
    import UpgradeProgress from './UpgradeProgress.svelte';
    import { UpgradeFlow, type UpgradeState } from './upgradeFlow.svelte';

    // fullButton: the large button of the Updates settings page (Livewire\Upgrade with :full-button="true").
    let { upgrade, fullButton = false }: { upgrade: UpgradeState; fullButton?: boolean } = $props();

    const uid = $props.id();
    const flow = new UpgradeFlow(() => upgrade);
    onDestroy(() => flow.destroy());

    const channelLabel = $derived(
        upgrade.updateChannel === 'custom' ? 'Custom image' : upgrade.updateChannel.charAt(0).toUpperCase() + upgrade.updateChannel.slice(1) + ' channel',
    );

    // x-transition of the backdrop and the dialog: ease-out duration-100 in, ease-in duration-100 out.
    function fade(_node: Element, { easing }: { easing: (t: number) => number }): TransitionConfig {
        return { duration: 100, easing, css: (t) => `opacity: ${t}` };
    }
    // opacity-0 -translate-y-2 sm:scale-95 <-> opacity-100 translate-y-0 sm:scale-100
    function dialogTransition(_node: Element, { easing }: { easing: (t: number) => number }): TransitionConfig {
        const scales = window.matchMedia('(min-width: 640px)').matches;
        return {
            duration: 100,
            easing,
            css: (t) => `opacity: ${t}; transform: translateY(${(1 - t) * -0.5}rem)${scales ? ` scale(${0.95 + 0.05 * t})` : ''}`,
        };
    }

    // x-trap.inert.noscroll="modalOpen"
    function trap(node: HTMLElement): { destroy(): void } {
        const release = trapFocus(node);
        return { destroy: release };
    }

    const highlighted: Record<string, string> = { isHighlighted: '' };
</script>

<div title={upgrade.isUpgradeAvailable ? 'New version available' : 'No upgrade available'}>
    {#if upgrade.isUpgradeAvailable}
        <div class={['relative w-auto h-auto', flow.modalOpen && 'z-40']}>
            {#if fullButton}
                <Button isHighlighted onclick={() => (flow.modalOpen = true)}>
                    {flow.showProgress ? 'Updating…' : 'Upgrade now'}
                </Button>
            {:else if flow.showProgress}
                <button type="button" title="Upgrade in progress" aria-label="Upgrade in progress"
                    onclick={() => (flow.modalOpen = true)}
                    class="inline-flex h-[18px] cursor-pointer items-center rounded-full bg-coollabs/10 px-1.5 text-[9.5px] font-semibold leading-none text-coollabs ring-1 ring-inset ring-coollabs/25 transition-colors hover:bg-coollabs/15 dark:bg-warning/15 dark:text-warning dark:ring-warning/25 dark:hover:bg-warning/20">
                    Updating
                </button>
            {:else}
                <button type="button" title="Update available" aria-label="Update available"
                    onclick={() => (flow.modalOpen = true)}
                    class="inline-flex h-[18px] cursor-pointer items-center rounded-full bg-coollabs/10 px-1.5 text-[9.5px] font-semibold leading-none text-coollabs ring-1 ring-inset ring-coollabs/25 transition-colors hover:bg-coollabs/15 dark:bg-warning/15 dark:text-warning dark:ring-warning/25 dark:hover:bg-warning/20">
                    Update available
                </button>
            {/if}
            {#if flow.modalOpen}
                <div use:portal class="fixed inset-0 z-99 flex min-h-full items-center justify-center overflow-y-auto p-4">
                    <div in:fade|global={{ easing: easeOut }} out:fade|global={{ easing: easeIn }}
                        class="absolute inset-0 w-full h-full bg-black/50 backdrop-blur-[2px]"></div>
                    <div use:trap in:dialogTransition|global={{ easing: easeOut }} out:dialogTransition|global={{ easing: easeIn }}
                        role="dialog" aria-modal="true" aria-labelledby="{uid}-upgrade-title"
                        class="application-settings-form application-settings-section relative flex max-h-[calc(100dvh-2rem)] w-full flex-col lg:min-w-[36rem] lg:max-w-2xl"
                        style="box-shadow: 0 0 0 1px var(--coollabs-hairline), var(--shadow-modal)">

                        <header class="flex-nowrap!">
                            <div class="min-w-0 flex-1">
                                <h3 id="{uid}-upgrade-title" class="truncate">
                                    {flow.upgradeComplete ? 'Upgrade complete' : flow.showProgress ? 'Upgrading…' : 'Upgrade available'}
                                </h3>
                                <p class="mt-0.5 text-[12px] leading-4" style="color: var(--coollabs-subtle)">
                                    {upgrade.currentVersion} <span class="mx-0.5">&rarr;</span>
                                    {upgrade.latestVersion}
                                </p>
                                <p class="mt-0.5 text-[12px] leading-4" style="color: var(--coollabs-subtle)">
                                    {channelLabel}
                                    <span class="mx-0.5">&middot;</span>
                                    <a href={upgrade.settingsUrl} use:visit onclick={() => (flow.modalOpen = false)}
                                        class="font-medium text-coollabs underline decoration-coollabs/30 underline-offset-2 hover:decoration-coollabs dark:text-brand-light dark:decoration-brand-light/30 dark:hover:decoration-brand-light">Change
                                        channel</a>
                                </p>
                            </div>
                            {#if !flow.showProgress || flow.upgradeError}
                                <button type="button"
                                    onclick={() => (flow.upgradeError ? flow.closeErrorModal() : (flow.modalOpen = false))}
                                    class="flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-neutral-500 outline-0 transition-colors hover:bg-neutral-100 hover:text-black focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-accent dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg"
                                    aria-label="Close">
                                    <Reicon name="x" />
                                </button>
                            {/if}
                        </header>

                        <div class="application-settings-section-body min-h-0 flex-1 overflow-y-auto">
                            {#if flow.showProgress}
                                <!-- Progress View -->
                                <div class="flex flex-col gap-4">
                                    <UpgradeProgress currentStep={flow.currentStep} />

                                    <div class="flex items-center justify-center gap-1.5 text-[12px]"
                                        style="color: var(--coollabs-subtle)">
                                        <span>Elapsed time</span>
                                        <span class="font-mono text-neutral-700 dark:text-fg">{flow.elapsedLabel}</span>
                                    </div>

                                    <div
                                        class="flex items-center gap-2.5 rounded-lg border border-neutral-200 bg-neutral-50 px-3 py-2.5 dark:border-white/[0.08] dark:bg-white/[0.03]">
                                        {#if !flow.upgradeComplete && !flow.upgradeError}
                                            <svg class="loading-indicator size-4 shrink-0 animate-spin"
                                                xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24"
                                                aria-hidden="true">
                                                <circle class="opacity-25" cx="12" cy="12" r="10"
                                                    stroke="currentColor" stroke-width="4"></circle>
                                                <path class="opacity-75" fill="currentColor"
                                                    d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z">
                                                </path>
                                            </svg>
                                        {/if}
                                        {#if flow.upgradeComplete}
                                            <Reicon name="check-circle" class="shrink-0 text-emerald-600 dark:text-emerald-400" />
                                        {/if}
                                        {#if flow.upgradeError}
                                            <Reicon name="alert-circle" class="shrink-0 text-red-600 dark:text-red-400" />
                                        {/if}
                                        <span class="min-w-0 text-[13px] leading-5 text-neutral-700 dark:text-fg">{flow.currentStatus}</span>
                                    </div>

                                    {#if flow.upgradeComplete}
                                        <div class="flex flex-col items-center gap-3">
                                            <p class="text-[12px]" style="color: var(--coollabs-subtle)">
                                                Reloading in
                                                <span class="font-semibold text-coollabs dark:text-brand-light">{flow.successCountdown}</span>
                                                seconds…
                                            </p>
                                            <p class="text-center text-[11px] leading-4" style="color: var(--coollabs-subtle)">
                                                If the page does not reload automatically, reload it manually.
                                            </p>
                                            <button {...highlighted} class="button" type="button" onclick={() => flow.reloadNow()}>
                                                Reload now
                                            </button>
                                        </div>
                                    {/if}

                                    {#if flow.upgradeError}
                                        <div class="flex flex-col gap-3">
                                            <p class="text-[12px] leading-5" style="color: var(--coollabs-subtle)">
                                                Check the logs on the server at
                                                <span class="font-mono text-neutral-700 dark:text-fg">/data/coolify/source/upgrade*</span>.
                                            </p>
                                            <div
                                                class="flex flex-wrap justify-end gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                                                <button class="button" type="button" onclick={() => flow.closeErrorModal()}>
                                                    Close
                                                </button>
                                            </div>
                                        </div>
                                    {/if}
                                </div>
                            {:else}
                                <!-- Confirmation View -->
                                <div class="flex flex-col gap-4">
                                    <!-- components/callout.blade.php, type warning -->
                                    <div class="relative rounded-lg border px-3 py-2.5 border-warning-700/25 bg-warning-700/[0.07] dark:border-warning-400/20 dark:bg-warning-400/[0.06] ">
                                        <div class="flex items-start gap-2.5">
                                            <Reicon name="alert-triangle" class="mt-0.5 shrink-0 text-warning-700 dark:text-warning-400" />
                                            <div class="min-w-0 flex-1 ">
                                                <div class="text-[12px] font-semibold text-warning-900 dark:text-warning-400">Caution</div>
                                                <div class="mt-0.5 text-[12px] leading-5 text-warning-900/75 dark:text-warning-400/70">
                                                    <p>Any deployments running during the update process will fail.</p>
                                                </div>
                                            </div>
                                        </div>
                                    </div>

                                    {#if !['nightly', 'custom'].includes(upgrade.updateChannel)}
                                        <p class="text-[13px] leading-5 text-neutral-700 dark:text-fg">
                                            Read the
                                            <a class="font-medium text-coollabs underline decoration-coollabs/30 underline-offset-2 hover:decoration-coollabs dark:text-brand-light dark:decoration-brand-light/30 dark:hover:decoration-brand-light"
                                                href="https://github.com/coollabsio/coolify/releases/tag/v{upgrade.latestVersion}"
                                                target="_blank" rel="noopener noreferrer">release notes of
                                                {upgrade.latestVersion}</a>
                                            before you upgrade.
                                        </p>
                                    {/if}

                                    <p class="text-[12px] leading-5" style="color: var(--coollabs-subtle)">
                                        If something goes wrong, check the
                                        <a class="font-medium text-coollabs underline decoration-coollabs/30 underline-offset-2 hover:decoration-coollabs dark:text-brand-light dark:decoration-brand-light/30 dark:hover:decoration-brand-light"
                                            href="https://coolify.io/docs/upgrade" target="_blank"
                                            rel="noopener noreferrer">upgrade guide</a>
                                        or the logs on the server at
                                        <span class="font-mono text-neutral-700 dark:text-fg">/data/coolify/source/upgrade*</span>.
                                    </p>

                                    <div
                                        class="flex flex-wrap items-center justify-end gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                                        {#if upgrade.devMode}
                                            <button class="button" type="button" onclick={() => flow.simulateUpgrade()}>
                                                Simulate
                                            </button>
                                        {/if}
                                        <button {...highlighted} class="button" type="button" onclick={() => flow.confirmed()}>
                                            Upgrade now
                                        </button>
                                    </div>
                                </div>
                            {/if}
                        </div>
                    </div>
                </div>
            {/if}
        </div>
    {:else if fullButton}
        <p class="text-sm text-neutral-600 dark:text-fg-dim">Coolify is up to date.</p>
    {/if}
</div>
