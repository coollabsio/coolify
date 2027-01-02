import type { TransitionConfig } from 'svelte/transition';

/**
 * Svelte transitions that play the Alpine x-transition classes of the Blade shell
 * (same durations and timing functions), so both stacks animate alike.
 */

/** A CSS cubic-bezier() timing function as an easing function. */
export function cubicBezier(x1: number, y1: number, x2: number, y2: number): (t: number) => number {
    const sample = (a: number, b: number, t: number) => ((1 - 3 * b + 3 * a) * t + (3 * b - 6 * a)) * t * t + 3 * a * t;
    return (x: number) => {
        if (x <= 0 || x >= 1) {
            return x;
        }
        let low = 0;
        let high = 1;
        let t = x;
        for (let i = 0; i < 30; i++) {
            const value = sample(x1, x2, t);
            if (Math.abs(value - x) < 1e-5) {
                break;
            }
            if (value < x) {
                low = t;
            } else {
                high = t;
            }
            t = (low + high) / 2;
        }
        return sample(y1, y2, t);
    };
}

/**
 * An easing that reads a CSS custom property of the theme (resources/css/app.css @theme) on first use,
 * so a Tailwind class such as ease-out and its Svelte transition share one curve. `fallback` is the
 * same curve, for a page whose stylesheet has not loaded yet.
 */
function cssEasing(property: string, fallback: [number, number, number, number]): (t: number) => number {
    let easing: ((t: number) => number) | null = null;
    return (t: number) => {
        if (!easing) {
            const match = getComputedStyle(document.documentElement).getPropertyValue(property).match(/cubic-bezier\(([^)]+)\)/);
            const points = match ? match[1].split(',').map(Number) : [];
            const [x1, y1, x2, y2] = points.length === 4 && points.every(Number.isFinite) ? points : fallback;
            easing = cubicBezier(x1, y1, x2, y2);
        }
        return easing(t);
    };
}

/** The ease-in and ease-out classes: --ease-in is the Tailwind default, --ease-out the app's own curve. */
export const easeIn = cssEasing('--ease-in', [0.4, 0, 1, 1]);
export const easeOut = cssEasing('--ease-out', [0.23, 1, 0.32, 1]);
/** The iOS drawer curve of the mobile sheet (ease-[cubic-bezier(0.32,0.72,0,1)], the --ease-drawer token). */
export const easeDrawer = cssEasing('--ease-drawer', [0.32, 0.72, 0, 1]);
/** Alpine's x-transition modifiers set this timing function inline; it is no CSS token. */
export const easeDefault = cubicBezier(0.4, 0, 0.2, 1);

/** x-transition.opacity.duration.{duration}ms: the same duration in and out. */
export function alpineFade(_node: Element, { duration = 150 }: { duration?: number } = {}): TransitionConfig {
    return { duration, easing: easeDefault, css: (t) => `opacity: ${t}` };
}

/** transition-opacity with its own duration and easing. */
export function opacity(_node: Element, { duration, easing }: { duration: number; easing: (t: number) => number }): TransitionConfig {
    return { duration, easing, css: (t) => `opacity: ${t}` };
}

/** translate-x-full <-> translate-x-0. */
export function slideFromRight(_node: Element, { duration, easing }: { duration: number; easing: (t: number) => number }): TransitionConfig {
    return { duration, easing, css: (t) => `transform: translateX(${(1 - t) * 100}%)` };
}

/** opacity-0 scale-95 <-> opacity-100 scale-100. */
export function popover(_node: Element, { duration, easing }: { duration: number; easing: (t: number) => number }): TransitionConfig {
    return { duration, easing, css: (t) => `opacity: ${t}; transform: scale(${0.95 + 0.05 * t})` };
}

/** The dialog cards, duration-100: opacity-0 -translate-y-2 sm:scale-95 <-> opacity-100 translate-y-0 sm:scale-100. */
export function dialogCard(_node: Element, { easing }: { easing: (t: number) => number }): TransitionConfig {
    const scales = window.matchMedia('(min-width: 40rem)').matches;
    return {
        duration: 100,
        easing,
        css: (t) => `opacity: ${t}; transform: translateY(${(1 - t) * -0.5}rem)${scales ? ` scale(${0.95 + 0.05 * t})` : ''}`,
    };
}
