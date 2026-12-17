// The passkey client. Svelte pages import it. Livewire pages load this file with @vite (profile/passkeys.blade.php,
// components/auth/passkey-verify.blade.php) and read the window globals below after the `passkeys:ready` event.
import { Passkeys } from '@laravel/passkeys';

export { Passkeys };

/** The default name of a new passkey, for example "Chrome on Mac". */
export function passkeyDeviceName() {
    const ua = navigator.userAgent;
    const browser = /Edg\//.test(ua) ? 'Edge'
        : /Firefox\//.test(ua) ? 'Firefox'
        : /Chrome\//.test(ua) ? 'Chrome'
        : /Safari\//.test(ua) ? 'Safari'
        : 'Browser';
    const os = /iPhone|iPad/.test(ua) ? 'iOS'
        : /Android/.test(ua) ? 'Android'
        : /Mac/.test(ua) ? 'Mac'
        : /Windows/.test(ua) ? 'Windows'
        : /Linux/.test(ua) ? 'Linux'
        : 'device';

    return `${browser} on ${os}`;
}

window.Passkeys = Passkeys;
window.passkeyDeviceName = passkeyDeviceName;
window.dispatchEvent(new CustomEvent('passkeys:ready'));
