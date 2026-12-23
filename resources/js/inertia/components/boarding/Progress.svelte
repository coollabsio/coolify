<script lang="ts">
    // components/boarding-progress.blade.php: the three steps of the onboarding.
    import Reicon from '@/components/ui/Reicon.svelte';

    let { currentStep = 1, totalSteps = 3 }: { currentStep?: number; totalSteps?: number } = $props();

    const steps = $derived(Array.from({ length: totalSteps }, (_, index) => index + 1));
    const labels: Record<number, string> = { 1: 'Server', 2: 'Connection' };
</script>

<div class="mx-auto mb-6 w-full max-w-3xl">
    <div
        class="grid grid-cols-3 overflow-hidden rounded-[10px] border border-neutral-200 bg-white dark:border-white/[0.08] dark:bg-white/[0.05]">
        {#each steps as step (step)}
            <div class={[
                'flex min-h-10 items-center justify-center gap-2 border-r border-neutral-200 px-3 text-[11px] font-medium last:border-r-0 dark:border-white/[0.08]',
                step === currentStep && 'bg-coollabs/[0.07] text-coollabs dark:bg-brand/10 dark:text-brand-light',
                step !== currentStep && 'text-neutral-500 dark:text-fg-dim',
            ]}>
                <span class={[
                    'flex size-5 items-center justify-center rounded-full border text-[10px] font-semibold',
                    step === currentStep && 'border-coollabs/25 bg-coollabs/10 dark:border-brand-light/25 dark:bg-brand/15',
                    step < currentStep && 'border-emerald-500/25 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400',
                    step > currentStep && 'border-neutral-200 dark:border-white/[0.1]',
                ]}>
                    {#if step < currentStep}
                        <Reicon name="check-circle" class="size-3" />
                    {:else}
                        {step}
                    {/if}
                </span>
                <span class="hidden sm:inline">
                    {labels[step] ?? 'Complete'}
                </span>
            </div>
        {/each}
    </div>
</div>
