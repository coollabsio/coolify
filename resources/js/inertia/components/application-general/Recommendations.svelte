<script lang="ts">
    // livewire/project/application/recommendations.blade.php (Livewire Project\Application\Recommendations): the
    // Recommendations section at the top of the General page. Sections\ApplicationGeneralSection sends the data.
    import { router } from '@inertiajs/svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { sectionRequest } from '@/components/resource/section';

    export type RecommendationsProps = {
        open: { value: string; title: string; why: string; severity: string; fixLabel: string; fixNeedsConfirmation: boolean }[];
        dismissed: { value: string; title: string }[];
    };

    let { recommendations, canUpdate, urls }: {
        recommendations: RecommendationsProps;
        canUpdate: boolean;
        urls: { apply: string; dismiss: string; restore: string };
    } = $props();

    let showDismissed = $state(false);
    let busy = $state<string | null>(null);

    /** applyFix(): the Livewire component reloads the page, so the General form loads the changed values. */
    async function applyFix(value: string): Promise<true> {
        busy = `apply-${value}`;
        const result = await sectionRequest(urls.apply, { recommendation: value }, { reload: [] });
        busy = null;
        if (result.ok) {
            router.reload({ only: ['sectionProps', 'layout'] });
        }
        return true;
    }

    /** dismiss() and restore(): the parent page refreshes, so the mark on the General menu item updates. */
    async function setDismissed(value: string, dismissed: boolean): Promise<void> {
        busy = `${dismissed ? 'dismiss' : 'restore'}-${value}`;
        await sectionRequest(dismissed ? urls.dismiss : urls.restore, { recommendation: value }, { reload: ['sectionProps', 'layout'] });
        busy = null;
    }
</script>

{#if recommendations.open.length > 0 || recommendations.dismissed.length > 0}
    <div class="mb-6">
        <SettingsSection id="recommendations-section" title="Recommendations"
            helper="Settings that Coolify recommends for this application. A change takes effect with the next deployment."
            actions={recommendations.dismissed.length > 0 ? toggleDismissed : undefined}>
            {#each recommendations.open as recommendation, index (recommendation.value)}
                <Callout type={recommendation.severity} title={recommendation.title} class={index > 0 ? 'mt-3' : undefined}>
                    <p>{recommendation.why}</p>
                    {#if canUpdate}
                        <div class="mt-2 flex flex-wrap items-center gap-2">
                            {#if recommendation.fixNeedsConfirmation}
                                <ModalConfirmation title={`${recommendation.title}?`} buttonTitle={recommendation.fixLabel}
                                    actions={[
                                        'The build pack of this application changes to Railpack.',
                                        'The next deployment builds the application with Railpack.',
                                    ]}
                                    warningMessage="Railpack reads RAILPACK_* variables and railpack.json, not NIXPACKS_* variables or nixpacks.toml. You can switch back in Build & deploy on this page."
                                    confirmWithText={false} confirmWithPassword={false} step2ButtonText="Confirm"
                                    onsubmit={() => applyFix(recommendation.value)} />
                            {:else}
                                <Button onclick={() => applyFix(recommendation.value)} loading={busy === `apply-${recommendation.value}`}>
                                    {recommendation.fixLabel}
                                </Button>
                            {/if}
                            <Button onclick={() => setDismissed(recommendation.value, true)} loading={busy === `dismiss-${recommendation.value}`}>Dismiss</Button>
                        </div>
                    {/if}
                </Callout>
            {/each}

            {#if recommendations.open.length === 0 && !showDismissed}
                <p class="text-sm text-neutral-600 dark:text-fg-dim">
                    You dismissed every recommendation for this application.
                </p>
            {/if}

            {#if recommendations.dismissed.length > 0 && showDismissed}
                <div class={recommendations.open.length > 0 ? 'mt-3' : undefined}>
                    {#each recommendations.dismissed as recommendation (recommendation.value)}
                        <div class="flex min-h-12 items-center gap-3 border-b border-neutral-200 py-2.5 last:border-b-0 dark:border-white/[0.07]">
                            <span class="min-w-0 flex-1 truncate text-sm">{recommendation.title}</span>
                            {#if canUpdate}
                                <Button onclick={() => setDismissed(recommendation.value, false)} loading={busy === `restore-${recommendation.value}`}>Restore</Button>
                            {/if}
                        </div>
                    {/each}
                </div>
            {/if}
        </SettingsSection>
    </div>
{/if}

{#snippet toggleDismissed()}
    <Button onclick={() => (showDismissed = !showDismissed)}>
        {showDismissed ? 'Hide dismissed' : `Show dismissed (${recommendations.dismissed.length})`}
    </Button>
{/snippet}
