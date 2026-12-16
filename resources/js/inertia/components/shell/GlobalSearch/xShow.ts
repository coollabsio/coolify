/**
 * Alpine's x-show with x-transition class strings (x-transition:enter="…", :enter-start, :enter-end, :leave, …),
 * so the palette and its dialogs animate with the same Tailwind classes as livewire/global-search.blade.php.
 * The element starts hidden (display: none) unless `shown` is true on mount.
 */
export type ClassTransition = {
    enter: string;
    enterStart?: string;
    enterEnd?: string;
    leave: string;
    leaveStart?: string;
    leaveEnd?: string;
};

type Params = { shown: boolean; transition?: ClassTransition };

const split = (classes: string | undefined): string[] => (classes ?? '').split(' ').filter(Boolean);

/** Alpine reads the duration from the computed transition-duration, else the animation-duration. */
function durationOf(node: HTMLElement): number {
    const style = getComputedStyle(node);
    const seconds = (value: string) => Number(value.replace(/,.*/, '').replace('s', '')) || 0;
    return (seconds(style.transitionDuration) || seconds(style.animationDuration)) * 1000;
}

export function xShow(node: HTMLElement, params: Params): { update(params: Params): void; destroy(): void } {
    let current = params.shown;
    let timer: ReturnType<typeof setTimeout> | null = null;
    let frame: number | null = null;
    let applied: string[] = [];

    const clear = () => {
        if (timer !== null) {
            clearTimeout(timer);
        }
        if (frame !== null) {
            cancelAnimationFrame(frame);
        }
        timer = null;
        frame = null;
        node.classList.remove(...applied);
        applied = [];
    };

    const run = (during: string[], start: string[], end: string[], done: () => void) => {
        applied = [...during, ...start, ...end];
        node.classList.add(...during, ...start);
        frame = requestAnimationFrame(() => {
            frame = null;
            node.classList.remove(...start);
            node.classList.add(...end);
            timer = setTimeout(() => {
                timer = null;
                node.classList.remove(...during, ...end);
                applied = [];
                done();
            }, durationOf(node));
        });
    };

    node.style.display = current ? '' : 'none';

    return {
        update(next: Params) {
            if (next.shown === current) {
                return;
            }
            current = next.shown;
            clear();
            const transition = next.transition;
            if (current) {
                node.style.display = '';
                if (transition) {
                    run(split(transition.enter), split(transition.enterStart), split(transition.enterEnd), () => {});
                }
            } else if (transition) {
                run(split(transition.leave), split(transition.leaveStart), split(transition.leaveEnd), () => (node.style.display = 'none'));
            } else {
                node.style.display = 'none';
            }
        },
        destroy: clear,
    };
}
