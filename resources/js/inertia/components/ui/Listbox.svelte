<script lang="ts" module>
    import type { Snippet } from 'svelte';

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

    /** One option value, or the array of values of a `multiple` listbox. */
    export type ListboxValue = string | number | null | (string | number)[];

    export type ListboxProps = {
        id: string;
        /** A `multiple` listbox binds an array of option values. */
        value?: ListboxValue;
        options: ListboxOption[];
        label?: string | null;
        /** HTML. */
        helper?: string | Snippet | null;
        error?: string;
        required?: boolean;
        disabled?: boolean;
        placeholder?: string;
        emptyText?: string;
        tooltip?: boolean;
        portal?: boolean;
        /** The bound value is an array of option values; the panel stays open while picking. */
        multiple?: boolean;
        /** A search field filters the options by label, value, description, and state. */
        searchable?: boolean;
        searchPlaceholder?: string;
        searchEmptyText?: string;
        /** With searchable: the search text can be chosen as a custom value. */
        allowCustom?: boolean;
        /** With multiple: always show a count such as "3 resources" instead of the selected labels. */
        countLabel?: string | null;
        /**
         * Called after a selection with the new value (wire:model.live / onChange). When it returns a
         * promise, the listbox is dimmed and ignores clicks until it settles, like the Blade `saving` state.
         */
        onchange?(value: ListboxValue): void | Promise<unknown>;
    };
</script>

<script lang="ts">
    // components/forms/listbox.blade.php. The panel is fixed, so it escapes overflow containers such as
    // modal bodies; portal also moves it to <body>.
    import { portal as portalAction } from '@/lib/portal';
    import { easeIn, easeOut } from '@/lib/transitions';
    import { untrack } from 'svelte';
    import type { TransitionConfig } from 'svelte/transition';
    import FieldError from './FieldError.svelte';
    import Helper from './Helper.svelte';
    import Reicon from './Reicon.svelte';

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
        multiple = false,
        searchable = false,
        searchPlaceholder = 'Search…',
        searchEmptyText = 'No matching options',
        allowCustom = false,
        countLabel = null,
        onchange,
    }: ListboxProps = $props();

    const triggerId = $derived(`${id}-trigger`);
    const panelId = $derived(`${id}-panel`);
    let open = $state(false);
    let positioned = $state(false);
    let saving = $state(false);
    let query = $state('');
    let panelStyle = $state('');
    let trigger = $state<HTMLButtonElement>();
    let panel = $state<HTMLDivElement>();
    let search = $state<HTMLInputElement>();

    const dotClasses: Record<string, string> = { success: 'bg-success', warning: 'bg-warning', error: 'bg-error', neutral: 'bg-neutral-400' };

    const selected = $derived(Array.isArray(value) ? value : []);
    const selectedOption = $derived(multiple ? null : (options.find((option) => String(option.value) === String(value)) ?? null));
    const selectedLabels = $derived(options.filter((option) => !option.header && isSelected(option)).map((option) => option.label));

    /** Str::plural for the count labels in use ("resource", "server"). */
    function plural(word: string): string {
        return /(s|x|z|ch|sh)$/i.test(word) ? `${word}es` : /[^aeiou]y$/i.test(word) ? `${word.slice(0, -1)}ies` : `${word}s`;
    }

    const current = $derived.by(() => {
        if (multiple) {
            const count = selectedLabels.length;
            if (count === 0) {
                return placeholder;
            }
            if (countLabel) {
                return `${count} ${count === 1 ? countLabel : plural(countLabel)}`;
            }
            return count <= 2 ? selectedLabels.join(', ') : `${count} selected`;
        }
        if (selectedOption) {
            return selectedOption.label;
        }
        return allowCustom && value !== null && value !== '' ? String(value) : placeholder;
    });
    const title = $derived(multiple ? selectedLabels.join(', ') || placeholder : current);

    const visibleOptions = $derived.by(() => {
        const needle = query.toLowerCase().trim();
        if (!searchable || needle === '') {
            return options;
        }
        return options.filter((option) => !option.header && [option.label, option.value, option.description, option.state]
            .some((text) => String(text ?? '').toLowerCase().includes(needle)));
    });

    const customOption = $derived.by((): ListboxOption | null => {
        const text = query.trim();
        if (!searchable || !allowCustom || text === '' || options.some((option) => !option.header && String(option.value) === text)) {
            return null;
        }
        return { value: text, label: text };
    });

    function isSelected(option: ListboxOption): boolean {
        return multiple
            ? selected.some((item) => String(item) === String(option.value))
            : String(option.value) === String(value);
    }

    async function choose(option: ListboxOption): Promise<void> {
        if (option.header || option.disabled || saving) {
            return;
        }
        let next: ListboxValue;
        if (multiple) {
            // Replace the whole array, so a bound form sees one change per click.
            next = isSelected(option)
                ? selected.filter((item) => String(item) !== String(option.value))
                : [...selected, option.value];
        } else {
            open = false;
            if (String(option.value) === String(value)) {
                return;
            }
            next = option.value;
        }
        value = next;
        const result = onchange?.(next);
        if (result instanceof Promise) {
            saving = true;
            try {
                await result;
            } finally {
                saving = false;
            }
        }
    }

    function chooseOnlyMatch(): void {
        // Like the Blade component, a group header counts as a match, so Enter picks nothing then.
        const matches = visibleOptions.filter((option) => !option.disabled);
        if (matches.length === 1) {
            choose(matches[0]);
        } else if (customOption) {
            choose(customOption);
        }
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

        // Svelte does not write an unchanged style again, so undo the width of the measurement here.
        panel.style.width = `${panelWidth}px`;
        panelStyle = `top: ${top}px; left: ${left}px; width: ${panelWidth}px; min-width: ${minWidth}; max-width: ${maxWidth};`;
        if (!positioned) {
            // A visibility: hidden panel cannot take focus, so show it before focusing the search field.
            panel.style.visibility = 'visible';
            search?.focus();
        }
        positioned = true;
    }

    $effect(() => {
        // Position right after the panel mounts, so the search field can take focus before the next keystroke.
        if (open && panel) {
            untrack(positionPanel);
        }
    });

    $effect(() => {
        if (!open) {
            query = '';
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

    /** x-transition of the panel: opacity-0 -translate-y-1 scale-[0.98], 100 ms ease-out in, 75 ms ease-in out. */
    function panelTransition(_node: Element, { duration, easing }: { duration: number; easing: (t: number) => number }): TransitionConfig {
        return { duration, easing, css: (t) => `opacity: ${t}; transform: translateY(${(t - 1) * 0.25}rem) scale(${0.98 + 0.02 * t})` };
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
    <div class={['relative min-w-0', saving && 'pointer-events-none opacity-70']} onkeydown={(event) => event.key === 'Escape' && (open = false)}>
        <button bind:this={trigger} id={triggerId} type="button" class="listbox-trigger" onclick={toggle} {disabled}
            aria-haspopup="listbox" aria-expanded={open} title={tooltip ? title : undefined}>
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
            <div use:usePortal bind:this={panel} id={panelId} class={['listbox-panel', searchable && 'searchable-listbox-panel']} role="listbox"
                aria-multiselectable={multiple ? 'true' : undefined}
                in:panelTransition={{ duration: 100, easing: easeOut }} out:panelTransition={{ duration: 75, easing: easeIn }}
                style="position: fixed; z-index: 9999; visibility: {positioned ? 'visible' : 'hidden'}; {panelStyle}">
                {#if searchable}
                    <div class="searchable-listbox-search">
                        <Reicon name="search"
                            class="pointer-events-none absolute top-1/2 left-3 size-3 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                        <input bind:this={search} type="search" bind:value={query} autocomplete="off"
                            placeholder={searchPlaceholder} class="searchable-listbox-search-input"
                            onkeydown={(event) => {
                                if (event.key === 'Enter') {
                                    event.preventDefault();
                                    chooseOnlyMatch();
                                } else if (event.key === 'Escape') {
                                    event.stopPropagation();
                                    open = false;
                                }
                            }} />
                    </div>
                    <div class="searchable-listbox-options">
                        {@render list()}
                    </div>
                {:else}
                    {@render list()}
                {/if}
            </div>
        {/if}
    </div>
    {#if error}
        <label class="label">
            <span class="text-red-500 label-text-alt"><FieldError message={error} /></span>
        </label>
    {/if}
</div>

{#snippet list()}
    {#if visibleOptions.length === 0 && !customOption}
        <div class="px-3 py-2 text-[13px] text-neutral-500 dark:text-fg-dim">
            {#if searchable}<span>{options.length === 0 ? emptyText : searchEmptyText}</span>{:else}{emptyText}{/if}
        </div>
    {/if}
    {#each visibleOptions as option (String(option.value))}
        <div>
            {#if option.header}
                <div class="mt-1 border-t border-neutral-100 px-3 pt-2 pb-1 text-[10px] font-semibold tracking-wide text-neutral-400 uppercase dark:border-white/[0.06] dark:text-fg-faint">{option.label}</div>
            {:else}
                <button type="button" class={['listbox-option', option.disabled && 'listbox-option-disabled']} role="option"
                    aria-selected={isSelected(option)} onclick={() => choose(option)}>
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
                    {#if isSelected(option)}
                        <svg xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="2.5"
                            stroke="currentColor" class="ml-auto size-3.5 shrink-0">
                            <path stroke-linecap="round" stroke-linejoin="round" d="m4.5 12.75 6 6 9-13.5" />
                        </svg>
                    {/if}
                </button>
            {/if}
        </div>
    {/each}
    {#if customOption}
        <button type="button" class="listbox-option" role="option" aria-selected="false" onclick={() => customOption && choose(customOption)}>
            <span class="truncate">Use <span class="font-mono">{customOption.label}</span></span>
        </button>
    {/if}
{/snippet}
