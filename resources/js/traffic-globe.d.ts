export type TrafficGlobeController = {
    update(markers: unknown[], dark: boolean): void;
    /** An ISO-A2 country code or a [lat, lon] pair. */
    focus(target: string | [number, number]): void;
    resume(): void;
    destroy(): void;
};

export function mountTrafficGlobe(canvas: HTMLCanvasElement, markers: unknown[], dark: boolean): TrafficGlobeController;
