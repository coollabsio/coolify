<script lang="ts">
    // components/icon-tooltip.blade.php: one tooltip for every icon-only button or link of the page (aria-label,
    // title, or data-tooltip). It also moves the title of these buttons to aria-label.
    import { onMount, tick } from 'svelte';
    import { easeIn, easeOut, opacity } from '@/lib/transitions';

    let visible = $state(false);
    let positioned = $state(false);
    let text = $state('');
    let x = $state(0);
    let y = $state(0);
    let below = $state(false);
    let wrap = $state(false);
    let tooltip = $state<HTMLDivElement>();
    let activeTarget: HTMLElement | null = null;

    function label(target: HTMLElement): string | null {
        return target.dataset.tooltip || target.getAttribute('aria-label') || target.title;
    }

    // Close and dismiss (X) buttons are obvious, so they get no tooltip.
    function isDismiss(target: HTMLElement): boolean {
        return /^(close|dismiss)\b/i.test(label(target) || '');
    }

    function isIconAction(target: HTMLElement): boolean {
        if (target.matches('[data-icon-tooltip-ignore]')) return false;
        if (isDismiss(target)) return false;
        if (target.matches('[data-tooltip], .icon-button')) return true;
        return target.hasAttribute('aria-label') && target.childElementCount === 1 && !!target.firstElementChild?.matches('svg');
    }

    function prepare(root: ParentNode | null): void {
        root?.querySelectorAll?.<HTMLElement>('button[title], a[title], [data-tooltip]').forEach((target) => {
            const dismiss = isDismiss(target);
            if (!dismiss && !isIconAction(target)) return;
            const targetLabel = label(target) ?? '';
            if (!dismiss) target.dataset.iconTooltip = targetLabel;
            if (!target.getAttribute('aria-label')) target.setAttribute('aria-label', targetLabel);
            target.removeAttribute('title');
        });
    }

    function findTarget(event: Event): HTMLElement | null {
        const target = (event.target as Element | null)?.closest?.<HTMLElement>('button, a, [data-tooltip]') ?? null;
        if (target?.matches('.menu-item, .menu-subitem') && target.closest('nav')) return null;
        return target && isIconAction(target) ? target : null;
    }

    function show(event: Event): void {
        const target = findTarget(event);
        if (!target) return;
        if (target === activeTarget && visible) return;
        const targetText = target.dataset.tooltip || target.dataset.iconTooltip || target.getAttribute('aria-label');
        if (!targetText) return;
        activeTarget = target;
        text = targetText;
        // Long sentences opt in to wrapping with data-tooltip-wrap; short labels stay on one line.
        wrap = target.hasAttribute('data-tooltip-wrap');
        positioned = false;
        visible = true;
        const rect = target.getBoundingClientRect();
        below = rect.top < 48;
        x = rect.left + rect.width / 2;
        y = below ? rect.bottom + 8 : rect.top - 8;
        tick().then(() => {
            const width = tooltip?.offsetWidth || 0;
            x = Math.max(8, Math.min(window.innerWidth - width - 8, x - width / 2));
            tick().then(() => (positioned = true));
        });
    }

    function hide(event?: Event): void {
        const related = (event as MouseEvent | FocusEvent | undefined)?.relatedTarget as Node | null | undefined;
        if (related && activeTarget?.contains(related)) return;
        visible = false;
        positioned = false;
        activeTarget = null;
    }

    onMount(() => {
        prepare(document);
        const observer = new MutationObserver((mutations) => mutations.forEach((mutation) => mutation.addedNodes.forEach((node) => {
            if (node.nodeType !== Node.ELEMENT_NODE) return;
            const element = node as HTMLElement;
            prepare(element);
            if (element.matches?.('button[title], a[title], [data-tooltip]')) prepare(element.parentElement);
        })));
        observer.observe(document.body, { childList: true, subtree: true });
        const onHide = () => hide();
        // Removing a focused node fires focusout while Svelte tears down a block, where setting state throws state_unsafe_mutation.
        const onFocusOut = (event: FocusEvent) => queueMicrotask(() => hide(event));
        document.addEventListener('mouseover', show);
        document.addEventListener('mouseout', hide);
        document.addEventListener('focusin', show);
        document.addEventListener('focusout', onFocusOut);
        document.addEventListener('click', onHide);
        window.addEventListener('scroll', onHide, true);
        window.addEventListener('resize', onHide);

        return () => {
            observer.disconnect();
            document.removeEventListener('mouseover', show);
            document.removeEventListener('mouseout', hide);
            document.removeEventListener('focusin', show);
            document.removeEventListener('focusout', onFocusOut);
            document.removeEventListener('click', onHide);
            window.removeEventListener('scroll', onHide, true);
            window.removeEventListener('resize', onHide);
        };
    });
</script>

{#if visible}
    <div bind:this={tooltip} role="tooltip" style="left: {x}px; top: {y}px;"
        in:opacity={{ duration: 100, easing: easeOut }} out:opacity={{ duration: 75, easing: easeIn }}
        class={['pointer-events-none fixed z-[10000] rounded-lg border border-neutral-700 bg-neutral-900 px-2 py-1 text-xs font-medium text-white shadow-dropdown dark:border-white/10 dark:bg-raised',
            below ? '' : '-translate-y-full', positioned ? 'visible' : 'invisible', wrap ? 'max-w-xs whitespace-normal' : 'whitespace-nowrap']}>{text}</div>
{/if}
