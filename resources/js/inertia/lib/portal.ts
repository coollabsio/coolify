/**
 * Moves an element to <body>, like Alpine's x-teleport="body", so no ancestor with a transform,
 * filter, or overflow can clip or move it.
 */
export function portal(node: HTMLElement): { destroy(): void } {
    document.body.appendChild(node);

    return {
        destroy() {
            node.remove();
        },
    };
}
