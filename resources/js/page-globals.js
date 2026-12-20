// The page helpers that Livewire pages (as window globals from app.js) and Svelte pages (imports) both use.
// No Alpine or Livewire.

import { starredMenuCommands } from './starred-menu.js';

// Used by the command palette for vulnerability IDs.
export { vulnerabilitySearchItem } from './vulnerability-search.js';

/**
 * Smooth-scroll a settings section into view, then flash its border for 500ms
 * after the scroll has settled. Starting the flash immediately makes long
 * jumps (top → bottom) finish scrolling after the animation has already ended.
 *
 * @param {string|HTMLElement} target Section id or element
 */
export function scrollToSettingsSection(target) {
    const el = typeof target === 'string' ? document.getElementById(target) : target;
    if (!el) {
        return;
    }

    if (typeof el._sectionHighlightCleanup === 'function') {
        el._sectionHighlightCleanup();
    }

    const runHighlight = () => {
        el.classList.remove('is-section-highlight');
        // Force reflow so the 500ms highlight can re-run on repeated clicks.
        void el.offsetWidth;
        el.classList.add('is-section-highlight');
        el._sectionHighlightTimer = window.setTimeout(() => {
            el.classList.remove('is-section-highlight');
        }, 500);
    };

    let finished = false;
    let rafId = 0;
    let scrollEndHandler = null;

    const cleanup = () => {
        if (rafId) {
            window.cancelAnimationFrame(rafId);
            rafId = 0;
        }
        if (scrollEndHandler) {
            window.removeEventListener('scrollend', scrollEndHandler);
            scrollEndHandler = null;
        }
        if (el._sectionHighlightTimer) {
            window.clearTimeout(el._sectionHighlightTimer);
            el._sectionHighlightTimer = null;
        }
    };

    const finish = () => {
        if (finished) {
            return;
        }
        finished = true;
        cleanup();
        runHighlight();
    };

    el._sectionHighlightCleanup = () => {
        finished = true;
        cleanup();
        el.classList.remove('is-section-highlight');
        el._sectionHighlightCleanup = null;
    };

    el.scrollIntoView({ behavior: 'smooth', block: 'start' });

    // Prefer the native scrollend event when the browser fires it.
    scrollEndHandler = () => finish();
    window.addEventListener('scrollend', scrollEndHandler, { once: true });

    // Fallback: wait until the target's Y position is stable for a few frames
    // (covers browsers without scrollend, and no-op scrolls when already in view).
    let lastTop = null;
    let stableFrames = 0;
    let frames = 0;
    const maxFrames = 180; // ~3s safety cap

    const tick = () => {
        if (finished) {
            return;
        }

        frames += 1;
        const top = el.getBoundingClientRect().top;

        if (lastTop !== null && Math.abs(top - lastTop) < 0.5) {
            stableFrames += 1;
        } else {
            stableFrames = 0;
        }
        lastTop = top;

        // Skip the first couple frames so we don't flash before smooth scroll starts.
        if (frames > 4 && stableFrames >= 4) {
            finish();
            return;
        }

        if (frames >= maxFrames) {
            finish();
            return;
        }

        rafId = window.requestAnimationFrame(tick);
    };

    rafId = window.requestAnimationFrame(tick);
}

/**
 * Items for the "This page" scope of the command palette: the pages of the
 * settings sidebar (rendered by the server), then the visible sections of the
 * current page. Sections that the sidebar already lists are skipped. Last come the
 * starred-page commands of the resource menu (none without the Alpine starred-menu store).
 *
 * @returns {Array<{key?: string, label: string, breadcrumb: string, search_text: string, href: string, navigate?: boolean, element?: HTMLElement, action?: Function}>}
 */
export function currentPageSearchItems() {
    let items = [];
    try {
        items = JSON.parse(document.querySelector('[data-settings-search-items]')?.dataset.settingsSearchItems || '[]');
    } catch (e) {
        items = [];
    }

    const toPath = (href) => {
        const url = new URL(href, window.location.href);
        return url.pathname + url.hash;
    };
    const sidebarPaths = new Set(items.map((item) => toPath(item.href)));
    const headingSelector = ':scope > header :is(h1, h2, h3), :scope > .application-settings-section-header :is(h1, h2, h3)';

    document.querySelectorAll('.application-settings-section').forEach((section, index) => {
        if (section.closest('[role=dialog], .command-palette') || section.getClientRects().length === 0) {
            return;
        }
        if (section.id && sidebarPaths.has(window.location.pathname + '#' + section.id)) {
            return;
        }
        const label = (section.dataset.settingsSectionTitle ?? section.querySelector(headingSelector)?.textContent ?? '')
            .replace(/\s+/g, ' ')
            .trim();
        if (!label) {
            return;
        }
        items.push({ label, breadcrumb: 'Section', search_text: label + ' section', href: 'section-' + index, element: section });
    });

    return [...items, ...starredMenuCommands()];
}

// When a settings sub-section link navigates across pages (href="route#section-id"),
// scroll to that section once the destination page has rendered.
export function scrollToHashSettingsSection() {
    const hash = window.location.hash;
    if (!hash || hash.length < 2) {
        return;
    }
    const id = decodeURIComponent(hash.slice(1));
    window.requestAnimationFrame(() => scrollToSettingsSection(id));
}
