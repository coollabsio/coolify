import DOMPurify, { type Config } from 'dompurify';

/**
 * window.sanitizeHTML of layouts/base.blade.php (Livewire pages): the HTML that toasts may render. Same lists,
 * the same link rules, and the same removal of Alpine directives (x-*, @*, :*).
 */
const URL_RE = /^(https?:|mailto:)/i;

const config: Config = {
    ALLOWED_TAGS: ['a', 'b', 'br', 'code', 'del', 'div', 'em', 'i', 'mark', 'p', 'pre', 's', 'span', 'strong', 'u'],
    ALLOWED_ATTR: ['class', 'href', 'target', 'title', 'rel'],
    ALLOW_DATA_ATTR: false,
    FORBID_TAGS: ['script', 'object', 'embed', 'applet', 'iframe', 'form', 'input', 'button', 'select', 'textarea', 'details', 'summary', 'dialog', 'style'],
    FORBID_ATTR: ['onerror', 'onload', 'onclick', 'onmouseover', 'onfocus', 'onblur', 'onchange', 'onsubmit', 'ontoggle', 'style'],
    KEEP_CONTENT: true,
    RETURN_DOM: false,
    RETURN_DOM_FRAGMENT: false,
    SANITIZE_DOM: true,
    SANITIZE_NAMED_PROPS: true,
    // Keeps template-like text, such as a Compose variable. The lists above and the hook below remove every directive.
    SAFE_FOR_TEMPLATES: false,
    ALLOWED_URI_REGEXP: URL_RE,
    // ALLOWED_URI_REGEXP also checks attributes that DOMPurify does not count as URI-safe: target="_blank" would go.
    ADD_URI_SAFE_ATTR: ['target', 'rel'],
};

let hooked = false;

function addHook(): void {
    DOMPurify.addHook('afterSanitizeAttributes', (node) => {
        if (!(node instanceof Element)) {
            return;
        }
        for (const attr of Array.from(node.attributes)) {
            if (attr.name.startsWith('x-') || attr.name.startsWith('@') || attr.name.startsWith(':')) {
                node.removeAttribute(attr.name);
            }
        }
        if (node.nodeName === 'A' && node.hasAttribute('href')) {
            if (!URL_RE.test(node.getAttribute('href') || '')) {
                node.removeAttribute('href');
            }
        }
        // Keeps only target="_blank", always without access to this page.
        if (node.hasAttribute('target') && node.getAttribute('target') !== '_blank') {
            node.removeAttribute('target');
        }
        if (node.getAttribute('target') === '_blank') {
            node.setAttribute('rel', 'noopener noreferrer');
        } else {
            node.removeAttribute('rel');
        }
    });
    hooked = true;
}

/** The Markdown block tags of the WhatsNew changelog (ChangelogService), on top of the toast tags. */
const changelogConfig: Config = { ...config, ALLOWED_TAGS: [...(config.ALLOWED_TAGS as string[]), 'h1', 'h2', 'h3', 'h4', 'ul', 'ol', 'li', 'blockquote', 'hr'] };

export function sanitizeHTML(html: string, { changelog = false }: { changelog?: boolean } = {}): string {
    if (!html) {
        return '';
    }
    if (!hooked) {
        addHook();
    }

    return DOMPurify.sanitize(html, changelog ? changelogConfig : config) as string;
}
