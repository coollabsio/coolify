import type { Attachment } from 'svelte/attachments';

/**
 * Alpine's x-show: `display: none` while hidden, and no style attribute left behind when shown.
 * Use as {@attach show(visible)}.
 */
export function show(visible: boolean): Attachment<HTMLElement | SVGElement> {
    return (element) => {
        if (visible) {
            element.style.removeProperty('display');
            if (!element.getAttribute('style')) {
                element.removeAttribute('style');
            }
        } else {
            element.style.setProperty('display', 'none');
        }
    };
}
