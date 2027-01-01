// Copies text that is ready. Browsers have no navigator.clipboard on plain HTTP (for example http://<ip>:8000),
// so execCommand copies there. The textarea goes next to the clicked element, not into <body>: the focus trap of
// a dialog pulls the focus back from nodes outside it, which clears the selection.
export async function copyText(text, anchor = document.activeElement) {
    if (navigator.clipboard?.writeText && window.isSecureContext) {
        await navigator.clipboard.writeText(text);
        return;
    }
    const previousFocus = document.activeElement;
    const textarea = document.createElement('textarea');
    textarea.value = text;
    textarea.setAttribute('readonly', '');
    textarea.setAttribute('tabindex', '-1');
    textarea.style.position = 'fixed';
    textarea.style.left = '-9999px';
    if (anchor && anchor !== document.body) {
        anchor.after(textarea);
    } else {
        document.body.append(textarea);
    }
    textarea.focus({ preventScroll: true });
    textarea.select();
    textarea.setSelectionRange(0, textarea.value.length);
    const copied = document.execCommand('copy');
    textarea.remove();
    previousFocus?.focus?.({ preventScroll: true });
    if (!copied) {
        throw new Error('Copy command was rejected.');
    }
}

// Copies text that can still be loading (for example logs from a Livewire call).
// WebKit (Safari and every iOS browser) accepts a clipboard write only while the
// click is still active, so an await before the write fails there. Giving
// ClipboardItem the pending Promise starts the write inside the click.
// https://webkit.org/blog/10855/async-clipboard-api/
export async function copyTextToClipboard(text, clipboard = globalThis.navigator?.clipboard, Item = globalThis.ClipboardItem) {
    const textPromise = Promise.resolve(text);
    if (clipboard?.write && Item) {
        try {
            const blob = textPromise.then((value) => new Blob([value], { type: 'text/plain' }));
            await clipboard.write([new Item({ 'text/plain': blob })]);
            return;
        } catch {
            // Rethrows when the text failed to load. Otherwise try writeText for
            // browsers that do not accept a Promise in ClipboardItem.
            await textPromise;
        }
    }
    const value = await textPromise;
    if (clipboard?.writeText) {
        await clipboard.writeText(value);
    } else {
        // Plain HTTP: execCommand works for some seconds after the click, so the text can load first.
        await copyText(value);
    }
}
