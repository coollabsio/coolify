<script lang="ts" module>
    export type ListboxOption = {
        value: string | number;
        label: string;
        description?: string | null;
        disabled?: boolean;
        dot?: 'success' | 'warning' | 'error' | 'neutral' | null;
        state?: string | null;
        /** A group header that cannot be selected. */
        header?: boolean;
    };
</script>

<script lang="ts">
    // components/forms/listbox.blade.php, single select without search. The panel is fixed, so it
    // escapes overflow containers such as modal bodies; portal also moves it to <body>.
    import { portal as portalAction } from '@/lib/portal';
    import FieldError from './FieldError.svelte';
    import Helper from './Helper.svelte';

    let {
        id,
        value = $bindable(null),
        options,
        label = null,
        helper = null,
        error,
        required = false,
        disabled = false,
        placeholder = 'Select…',
        emptyText = 'No options available.',
        tooltip = true,
        portal = false,
        onchange,
    }: {
        id: string;
        value?: string | number | null;
        options: ListboxOption[];
        label?: string | null;
        /** HTML. */
        helper?: string | null;
        error?: string;
        required?: boolean;
        disabled?: boolean;
        placeholder?: string;
        emptyText?: string;
        tooltip?: boolean;
        portal?: boolean;
        onchange?: (value: string | number) => void;
    } = $props();

    const triggerId = $derived(`${id}-trigger`);
    const panelId = $derived(`${id}-panel`);
    let open = $state(false);
    let positioned = $state(false);
    let panelStyle = $state('');
    let trigger = $state<HTMLButtonElement>();
    let panel = $state<HTMLDivElement>();

    const selectedOption = $derived(options.find((option) => String(option.value) === String(value)) ?? null);
    const current = $derived(selectedOption?.label ?? placeholder);
    const dotClasses: Record<string, string> = { success: 'bg-success', warning: 'bg-warning', error: 'bg-error', neutral: 'bg-neutral-400' };

    function choose(option: ListboxOption): void {
        if (option.header || option.disabled) {
            return;
        }
        open = false;
        if (String(option.value) === String(value)) {
            return;
        }
        value = option.value;
        onchange?.(option.value);
    }

    function toggle(): void {
        open = !open;
        positioned = false;
    }

    function positionPanel(): void {
        if (!open || !trigger || !panel) {
            return;
        }
        const gap = 4;
        const edge = 12;
        const triggerRect = trigger.getBoundingClientRect();
        const minWidth = `${triggerRect.width}px`;
        const maxWidth = `${window.innerWidth - edge * 2}px`;
        panel.style.width = 'max-content';
        panel.style.minWidth = minWidth;
        panel.style.maxWidth = maxWidth;
        const panelWidth = Math.min(Math.max(triggerRect.width, panel.offsetWidth), window.innerWidth - edge * 2);
        const panelHeight = Math.min(panel.scrollHeight, 256);
        const fitsBelow = window.innerHeight - triggerRect.bottom - gap >= panelHeight;
        const top = fitsBelow ? triggerRect.bottom + gap : Math.max(edge, triggerRect.top - gap - panelHeight);
        const left = Math.min(Math.max(edge, triggerRect.left), window.innerWidth - panelWidth - edge);

        panelStyle = `top: ${top}px; left: ${left}px; width: ${panelWidth}px; min-width: ${minWidth}; max-width: ${maxWidth};`;
        positioned = true;
    }

    $effect(() => {
        if (open && panel) {
            requestAnimationFrame(positionPanel);
        }
    });

    function closeOnOutsideClick(event: MouseEvent): void {
        const target = event.target as Node;
        if (open && !trigger?.parentElement?.contains(target) && !panel?.contains(target)) {
            open = false;
        }
    }

    function usePortal(node: HTMLElement): { destroy(): void } | undefined {
        return portal ? portalAction(node) : undefined;
    }
</script>

<svelte:window onclick={closeOnOutsideClick} onresize={positionPanel} onscrollcapture={positionPanel} />

<div class="w-full min-w-0">
    {#if label}
        <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
            <label for={triggerId} class="mb-0! flex items-center gap-1.5 leading-4">
                {label}
                {#if required}
                    <span class="text-helper">*</span>
                {/if}
            </label>
            {#if helper}
                <Helper {helper} />
            {/if}
        </div>
    {/if}
    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <div class="relative min-w-0" onkeydown={(event) => event.key === 'Escape' && (open = false)}>
        <button bind:this={trigger} id={triggerId} type="button" class="listbox-trigger" onclick={toggle} {disabled}
            aria-haspopup="listbox" aria-expanded={open} title={tooltip ? current : undefined}>
            <span class="listbox-trigger-label flex items-center gap-2">
                {#if selectedOption?.dot}
                    <span class="size-1.5 shrink-0 rounded-full {dotClasses[selectedOption.dot] ?? ''}"></span>
                {/if}
                <span class="min-w-0 truncate">{current}</span>
                {#if selectedOption?.state}
                    <span class="shrink-0 text-xs text-neutral-500 dark:text-fg-dim">{selectedOption.state}</span>
                {/if}
            </span>
            <svg xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="2"
                stroke="currentColor" class="size-3.5 shrink-0 opacity-60">
                <path stroke-linecap="round" stroke-linejoin="round" d="m8 9 4-4 4 4m0 6-4 4-4-4" />
            </svg>
        </button>
        {#if open}
            <div use:usePortal bind:this={panel} id={panelId} class="listbox-panel" role="listbox"
                style="position: fixed; z-index: 9999; visibility: {positioned ? 'visible' : 'hidden'}; {panelStyle}">
                {#if options.length === 0}
                    <div class="px-3 py-2 text-[13px] text-neutral-500 dark:text-fg-dim">{emptyText}</div>
                {/if}
                {#each options as option (String(option.value))}
                    <div>
                        {#if option.header}
                            <div class="mt-1 border-t border-neutral-100 px-3 pt-2 pb-1 text-[10px] font-semibold tracking-wide text-neutral-400 uppercase dark:border-white/[0.06] dark:text-fg-faint">{option.label}</div>
                        {:else}
                            <button type="button" class={['listbox-option', option.disabled && 'listbox-option-disabled']} role="option"
                                aria-selected={String(option.value) === String(value)} onclick={() => choose(option)}>
                                <span class="flex min-w-0 items-center gap-2 text-left">
                                    {#if option.dot}
                                        <span class="size-1.5 shrink-0 rounded-full {dotClasses[option.dot] ?? ''}"></span>
                                    {/if}
                                    <span class="flex min-w-0 flex-col items-start">
                                        <span class="flex min-w-0 items-baseline gap-2">
                                            <span class="truncate">{option.label}</span>
                                            {#if option.state}
                                                <span class="shrink-0 text-xs text-neutral-500 dark:text-fg-dim">{option.state}</span>
                                            {/if}
                                        </span>
                                        {#if option.description}
                                            <span class="text-xs whitespace-normal text-neutral-500 dark:text-fg-dim">{option.description}</span>
                                        {/if}
                                    </span>
                                </span>
                                {#if String(option.value) === String(value)}
                                    <svg xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="2.5"
                                        stroke="currentColor" class="ml-auto size-3.5 shrink-0">
                                        <path stroke-linecap="round" stroke-linejoin="round" d="m4.5 12.75 6 6 9-13.5" />
                                    </svg>
                                {/if}
                            </button>
                        {/if}
                    </div>
                {/each}
            </div>
        {/if}
    </div>
    {#if error}
        <label class="label">
            <span class="text-red-500 label-text-alt"><FieldError message={error} /></span>
        </label>
    {/if}
</div>
