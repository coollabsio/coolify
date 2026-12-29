import type { Page } from '@playwright/test';

/**
 * Closes the reminders that slide in at the bottom of every page (real-time connection, sponsorship,
 * notifications) when one covers an element that a test wants to use. They can show at any time.
 */
export async function dismissPopups(page: Page): Promise<void> {
    // Both interfaces keep a dismissal here. The Svelte interface needs it: its buttons do not get the click event of the
    // handler below, because Svelte listens at the root and the event does not bubble.
    await page.addInitScript(() => {
        localStorage.setItem('popupRealtime', 'disabled');
        localStorage.setItem('popupSponsorship', Date.now().toString());
        localStorage.setItem('popupNotification', Date.now().toString());
    });
    // A CSS locator, not a role locator: an open modal marks the page behind it aria-hidden, and a role
    // locator then stops matching while the handler still runs, so the handler waits until the test ends.
    const dismiss = page
        .locator('button[aria-label^="Dismiss "]:is([aria-label$=" reminder"], [aria-label$=" warning"])')
        .filter({ visible: true })
        .first();
    await page.addLocatorHandler(
        dismiss,
        // An open modal makes the page behind it inert, so a pointer click cannot land. Send the click
        // event to the button; its own handler closes the reminder. The event does not bubble, because an
        // open picker closes on a click outside it. A short timeout keeps a reminder that closes on its own
        // from blocking the test. A second reminder can show after the first one closes, so do not wait for
        // the locator to hide.
        (button) => button.dispatchEvent('click', { bubbles: false }, { timeout: 2_000 }).catch(() => undefined),
        { noWaitAfter: true },
    );
}
