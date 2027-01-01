/**
 * Alpine's x-trap.inert.noscroll of the modals and the mobile drawer: keeps Tab focus inside the element, hides
 * everything else from assistive technology (aria-hidden on the siblings up to <body>), stops the page
 * from scrolling, and gives focus back on release.
 */
const TABBABLE = 'a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

/**
 * True when `node` is inside another modal dialog that opened after `container` (later in the DOM, for example a
 * port warning over an open form dialog). Like focus-trap's trap stack, the lower trap then leaves the focus alone;
 * two traps that both pull the focus back would call each other without end.
 */
export function isInLaterDialog(container: Element, node: Node | null): boolean {
    const dialog = node instanceof Element ? node.closest('[aria-modal="true"]') : null;

    return dialog !== null && !container.contains(dialog) && !dialog.contains(container)
        && (container.compareDocumentPosition(dialog) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;
}

export function trapFocus(
    el: HTMLElement,
    { noscroll = true, initialFocus }: {
        noscroll?: boolean;
        /** The element to focus first (modal-input focuses its first field); else the first tabbable element. */
        initialFocus?: () => HTMLElement | null | undefined;
    } = {},
): () => void {
    const previouslyFocused = document.activeElement as HTMLElement | null;
    const undos: (() => void)[] = [];

    // .inert
    const crawlSiblingsUp = (node: Element) => {
        if (node === document.body || !node.parentElement) {
            return;
        }
        Array.from(node.parentElement.children).forEach((sibling) => {
            if (sibling === node) {
                crawlSiblingsUp(node.parentElement as Element);
            } else {
                const hadAttribute = sibling.hasAttribute('aria-hidden');
                sibling.setAttribute('aria-hidden', 'true');
                undos.push(() => hadAttribute || sibling.removeAttribute('aria-hidden'));
            }
        });
    };

    // .noscroll (x-trap.inert without it leaves the page scrollable)
    const root = document.documentElement;
    const overflow = root.style.overflow;
    const paddingRight = root.style.paddingRight;
    const scrollbarWidth = window.innerWidth - root.clientWidth;
    const scrollbarGutter = window.getComputedStyle(root).scrollbarGutter;
    if (noscroll) {
        root.style.overflow = 'hidden';
        if (!scrollbarGutter || scrollbarGutter === 'auto') {
            root.style.paddingRight = `${scrollbarWidth}px`;
        }
        undos.push(() => {
            root.style.overflow = overflow;
            root.style.paddingRight = paddingRight;
        });
    }

    // getClientRects, not offsetParent: a fixed element inside the dialog has no offsetParent.
    const tabbables = () => Array.from(el.querySelectorAll<HTMLElement>(TABBABLE)).filter((node) => node.getClientRects().length > 0 || node === document.activeElement);
    const onKeydown = (event: KeyboardEvent) => {
        if (event.key !== 'Tab' || isInLaterDialog(el, document.activeElement)) {
            return;
        }
        const nodes = tabbables();
        if (nodes.length === 0) {
            event.preventDefault();
            return;
        }
        const first = nodes[0];
        const last = nodes[nodes.length - 1];
        if (event.shiftKey && (document.activeElement === first || !el.contains(document.activeElement))) {
            event.preventDefault();
            last.focus();
        } else if (!event.shiftKey && (document.activeElement === last || !el.contains(document.activeElement))) {
            event.preventDefault();
            first.focus();
        }
    };
    const onFocusIn = (event: FocusEvent) => {
        if (!el.contains(event.target as Node) && !isInLaterDialog(el, event.target as Node)) {
            tabbables()[0]?.focus();
        }
    };
    // Alpine activates the trap after 15 ms. By then a dialog that a portal moves to <body> (the portal action of a
    // parent runs after the trap action of its child) is in its place, so the siblings up from there get aria-hidden.
    const timer = window.setTimeout(() => {
        crawlSiblingsUp(el);
        (initialFocus?.() ?? tabbables()[0])?.focus();
        document.addEventListener('keydown', onKeydown, true);
        document.addEventListener('focusin', onFocusIn);
    }, 15);

    return () => {
        window.clearTimeout(timer);
        document.removeEventListener('keydown', onKeydown, true);
        document.removeEventListener('focusin', onFocusIn);
        while (undos.length) {
            undos.pop()?.();
        }
        previouslyFocused?.focus?.();
    };
}

/** x-trap.inert.noscroll as an action: traps the focus while the element exists. */
export function trap(node: HTMLElement): { destroy(): void } {
    return { destroy: trapFocus(node) };
}
