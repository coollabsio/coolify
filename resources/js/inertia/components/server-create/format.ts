import type { ListboxValue } from '@/components/ui/Listbox.svelte';

/** PHP number_format($value, $decimals): rounded half away from zero, "," between thousands, "." before decimals. */
export function numberFormat(value: unknown, decimals = 0): string {
    const number = typeof value === 'number' ? value : parseFloat(String(value ?? ''));
    if (!Number.isFinite(number)) {
        return (0).toFixed(decimals);
    }
    const factor = 10 ** decimals;
    const rounded = (Math.sign(number) * Math.round(Math.abs(number) * factor + 1e-9)) / factor;
    const [whole, fraction] = Math.abs(rounded).toFixed(decimals).split('.');
    const grouped = whole.replace(/\B(?=(\d{3})+(?!\d))/g, ',');
    return `${rounded < 0 ? '-' : ''}${grouped}${fraction !== undefined ? `.${fraction}` : ''}`;
}

/** str($word)->plural($count) for the summary words in use ("key", "firewall", "network"). */
export function plural(word: string, count: number): string {
    return count === 1 ? word : `${word}s`;
}

/** The number of options selected in a multiple Listbox. */
export function selectedCount(value: ListboxValue): number {
    return Array.isArray(value) ? value.length : 0;
}

/** The "extra SSH keys" item of the advanced options summary, or no item. */
export function extraSshKeysText(sshKeyIds: ListboxValue): string[] {
    const count = selectedCount(sshKeyIds);

    return count > 0 ? [`${count} extra SSH ${plural('key', count)}`] : [];
}

/** The text of a PHP value in string concatenation: "?" stands in for null. */
export function text(value: unknown, fallback = '?'): string {
    if (value === null || value === undefined) {
        return fallback;
    }
    if (typeof value === 'boolean') {
        return value ? '1' : '';
    }
    return String(value);
}
