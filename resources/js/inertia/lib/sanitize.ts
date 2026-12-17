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
            if (node.getAttribute('target') === '_blank') {
                node.setAttribute('rel', 'noopener noreferrer');
            }
        }
    });
    hooked = true;
}

export function sanitizeHTML(html: string): string {
    if (!html) {
        return '';
    }
    if (!hooked) {
        addHook();
    }

    return DOMPurify.sanitize(html, config) as string;
}
