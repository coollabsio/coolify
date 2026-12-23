// Align the menu with the end of its trigger group, including when a card header wraps.
export function anchorMenu(panel: HTMLElement, enabled = true) {
    const trigger = panel.parentElement;
    if (!enabled || !trigger) return;

    const position = () => {
        if (!panel.offsetWidth) return;

        const rect = trigger.getBoundingClientRect();
        const padding = 8;
        const gap = 4;
        const left = Math.min(rect.right, window.innerWidth - padding) - panel.offsetWidth;
        const below = rect.bottom + gap;
        const above = rect.top - gap - panel.offsetHeight;
        const top = below + panel.offsetHeight <= window.innerHeight - padding || above < padding ? below : above;

        panel.style.left = Math.max(padding, left) + 'px';
        panel.style.top = Math.max(padding, Math.min(top, window.innerHeight - padding - panel.offsetHeight)) + 'px';
    };

    panel.style.position = 'fixed';
    // Some menus stay mounted while hidden so their dialogs keep their state.
    const observer = new ResizeObserver(position);
    observer.observe(panel);
    observer.observe(trigger);
    window.addEventListener('resize', position);
    window.addEventListener('scroll', position, true);
    position();

    return {
        destroy() {
            observer.disconnect();
            window.removeEventListener('resize', position);
            window.removeEventListener('scroll', position, true);
        },
    };
}
