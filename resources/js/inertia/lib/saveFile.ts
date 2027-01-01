/** Saves a text in the browser as a file. */
export function saveFile(content: string, name: string, type = 'text/plain'): void {
    const url = URL.createObjectURL(new Blob([content], { type }));
    const link = document.createElement('a');
    link.href = url;
    link.download = name;
    link.click();
    URL.revokeObjectURL(url);
}

/** The current UTC time for a file name, for example 2026-01-31-09-30-00. */
export function fileTimestamp(): string {
    return new Date().toISOString().slice(0, 19).replace(/[T:]/g, '-');
}
