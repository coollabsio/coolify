/** Event handlers for a log that follows its end: `onUp` runs when the user scrolls up with the wheel, a finger, or a key. */
export function scrollUpHandlers(onUp: () => void) {
    let lastTouchY = 0;

    return {
        onwheel: (event: WheelEvent) => {
            if (event.deltaY < 0) {
                onUp();
            }
        },
        ontouchstart: (event: TouchEvent) => {
            lastTouchY = event.touches[0].clientY;
        },
        ontouchmove: (event: TouchEvent) => {
            const currentY = event.touches[0].clientY;
            if (currentY > lastTouchY) {
                onUp();
            }
            lastTouchY = currentY;
        },
        onkeydown: (event: KeyboardEvent) => {
            if (['ArrowUp', 'PageUp', 'Home'].includes(event.key)) {
                onUp();
            }
        },
    };
}
