<script module lang="ts">
    export { default as layout } from '@/layouts/GuestLayout.svelte';
</script>

<script lang="ts">
    // resources/views/errors/{status}.blade.php with components/error-page.blade.php. App\Exceptions\Handler renders
    // it for an Inertia visit that fails, instead of the Blade page that Inertia would show in a modal.
    import Button from '@/components/ui/Button.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import { visit } from '@/lib/shell.svelte';
    import { sanitizeHTML } from '@/lib/sanitize';

    let { status, message = null, contactUrl, previousUrl, dashboardUrl }: {
        status: number;
        message?: string | null;
        contactUrl: string;
        previousUrl: string;
        dashboardUrl: string;
    } = $props();

    const pages: Record<number, { title: string; description: string }> = {
        400: { title: 'Bad request', description: 'The request could not be understood by the server due to malformed syntax.' },
        401: { title: 'You shall not pass!', description: "You don't have permission to access this page." },
        402: { title: 'Payment required', description: 'A valid subscription or payment is required to continue.' },
        403: { title: 'You shall not pass!', description: "You don't have permission to access this page." },
        404: { title: 'How did you get here?', description: "Sorry, we couldn't find the page you're looking for." },
        419: { title: 'This page is definitely old, not like you!', description: 'Your session has expired. Please log in again to continue.' },
        429: { title: 'Woah, slow down there!', description: "You're making too many requests. Please wait a few seconds before trying again." },
        500: { title: 'Wait, this is not cool...', description: 'There has been an error with the following error message:' },
        501: { title: 'Not available yet', description: 'This page is not available yet in this version of Coolify.' },
        503: { title: 'We are working on serious things.', description: 'Service unavailable. Be right back. Thanks for your patience.' },
    };

    const page = $derived(pages[status] ?? pages[500]);
    // errors/400.blade.php shows the message of the exception as the description.
    const description = $derived((status === 400 || status === 501) && message ? message : page.description);
    const sessionExpired = $derived(status === 419);
</script>

<div class="error-shell min-h-dvh">
    <div class="error-shell-content">
        <p class="error-code" class:error-code-danger={status === 500}>{status}</p>

        <h1 class="error-title">{page.title}</h1>

        <p class="error-description">{description}</p>

        {#if status === 500 && message}
            <div class="error-extra">
                <div class="error-message">{@html sanitizeHTML(message)}</div>
            </div>
        {:else if sessionExpired}
            <div class="error-extra">
                <details class="error-proxy-help">
                    <summary>Using a reverse proxy or Cloudflare Tunnel?</summary>
                    <ul>
                        <li>Set your domain in <strong>Settings &rarr; FQDN</strong> to match the URL you use to access Coolify.</li>
                        <li>Cloudflare users: disable <strong>Browser Integrity Check</strong> and <strong>Under Attack Mode</strong> for your Coolify domain, as these can interrupt login sessions.</li>
                        <li>If you can still access Coolify via <code>localhost</code>, log in there first to configure your FQDN.</li>
                    </ul>
                </details>
            </div>
        {/if}

        <div class="error-actions">
            {#if sessionExpired}
                <a href="/login"><Button>Back to login</Button></a>
            {:else}
                <a href={previousUrl}><Button>Go back</Button></a>
                <a href={dashboardUrl} use:visit><Button>Dashboard</Button></a>
            {/if}
            <a target="_blank" rel="noopener noreferrer" href={contactUrl}>
                <Button>
                    Contact support
                    <ExternalLink class="inline-flex size-3 text-current" />
                </Button>
            </a>
        </div>
    </div>
</div>
