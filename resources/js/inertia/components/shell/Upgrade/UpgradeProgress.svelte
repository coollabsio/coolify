<script lang="ts">
    // components/upgrade-progress.blade.php. UI steps: 1 Preparing, 2 Helper, 3 Image, 4 Restart
    // (UpgradeFlow maps the backend steps 1-6 to them).
    import Reicon from '@/components/ui/Reicon.svelte';

    let { currentStep }: { currentStep: number } = $props();

    const steps = [
        { number: 1, label: 'Preparing' },
        { number: 2, label: 'Helper' },
        { number: 3, label: 'Image' },
        { number: 4, label: 'Restart' },
    ];
</script>

<div class="w-full">
    <div
        class="grid grid-cols-4 overflow-hidden rounded-[10px] border border-neutral-200 bg-white dark:border-white/[0.08] dark:bg-white/[0.05]">
        {#each steps as { number, label } (number)}
            <div class={[
                'flex min-h-10 items-center justify-center gap-2 border-r border-neutral-200 px-2 text-[11px] font-medium last:border-r-0 dark:border-white/[0.08] sm:px-3',
                currentStep === number && 'bg-neutral-100 text-neutral-900 dark:bg-white/[0.08] dark:text-fg',
                currentStep > number && 'text-emerald-600 dark:text-emerald-400',
                currentStep < number && 'text-neutral-500 dark:text-fg-dim',
            ]}>
                <span class={[
                    'flex size-5 shrink-0 items-center justify-center rounded-full border text-[10px] font-semibold',
                    currentStep === number && 'border-neutral-300 bg-white dark:border-white/[0.16] dark:bg-white/[0.1]',
                    currentStep > number && 'border-emerald-500/25 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400',
                    currentStep < number && 'border-neutral-200 dark:border-white/[0.1]',
                ]}>
                    {#if currentStep > number}
                        <Reicon name="check-circle" class="size-3" />
                    {:else if currentStep === number}
                        <svg class="spinner-current size-3 animate-spin text-current" xmlns="http://www.w3.org/2000/svg"
                            fill="none" viewBox="0 0 24 24" aria-hidden="true">
                            <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor"
                                stroke-width="4"></circle>
                            <path class="opacity-75" fill="currentColor"
                                d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z">
                            </path>
                        </svg>
                    {:else}
                        <span>{number}</span>
                    {/if}
                </span>
                <span class="hidden truncate sm:inline">{label}</span>
            </div>
        {/each}
    </div>
</div>
