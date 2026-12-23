/**
 * A validation message that ends in a URL shows the URL as a "Set them here." link
 * (components/forms/input.blade.php).
 */
export function splitValidationLink(message: string): { text: string; link: string | null } {
    const match = message.match(/(https?:\/\/\S+)$/);
    if (!match) {
        return { text: message, link: null };
    }

    return { text: message.slice(0, -match[1].length).trim(), link: match[1] };
}
