export const INFRASTRUCTURE_FAILURE_STATUSES = new Set([502, 503, 504, 520, 521, 522, 523, 524, 525, 526, 527, 530]);

const USER_GESTURE_EVENTS = ['click', 'submit', 'keydown', 'input', 'change'];

// A request sent within this window of a trusted user gesture is treated as
// user-initiated. It must cover Alpine $nextTick deferrals and wire:model
// debounces, while staying short enough to exclude most wire:poll requests.
export const GESTURE_WINDOW_MS = 2_000;

const WARN_COOLDOWN_MS = 10_000;
const WARN_CONTENT_MAX_LENGTH = 2_000;

/**
 * The handler of a failed request of Livewire or Inertia (`label` names it in the console). `noResponse` marks a
 * request that got no HTTP response at all (a network error), which counts like an infrastructure status.
 */
export function createLivewireRequestFailureHandler({ now = Date.now, label = 'Livewire' } = {}) {
    let lastWarnAt = Number.NEGATIVE_INFINITY;
    let lastToastGestureAt = Number.NEGATIVE_INFINITY;

    return ({ status, content, preventDefault, gestureAt = Number.NEGATIVE_INFINITY, noResponse = false }) => {
        // While Coolify restarts for an upgrade, any request can fail (proxy errors, then the new
        // version answering the old page). The upgrade modal shows the progress, so show no error page.
        if (window.coolifyUpgradeInProgress) {
            preventDefault();
            return;
        }

        if (!noResponse && !INFRASTRUCTURE_FAILURE_STATUSES.has(status)) {
            return;
        }

        preventDefault();

        const currentTime = now();
        if (currentTime - lastWarnAt >= WARN_COOLDOWN_MS) {
            lastWarnAt = currentTime;
            console.warn(`${label} request failed`, {
                status,
                content: typeof content === 'string' ? content.slice(0, WARN_CONTENT_MAX_LENGTH) : content,
            });
        }

        // One toast per user gesture: a single click that fails several
        // component requests toasts once, while a retry (a new gesture)
        // always toasts again. Background requests carry no gesture.
        if (gestureAt > lastToastGestureAt) {
            lastToastGestureAt = gestureAt;
            window.toast?.('Action could not be completed', {
                type: 'danger',
                description: 'Coolify did not receive a response. Please try again.',
            });
        }
    };
}

/**
 * Returns the time of the trusted user gesture that a request sent now belongs to, or -Infinity for a
 * background request. Classify at send time: infrastructure failures (522/524) can arrive long after the
 * gesture, so the failure timestamp is meaningless.
 */
function trackUserGestures(documentObject, now) {
    let lastGestureAt = Number.NEGATIVE_INFINITY;

    const markUserGesture = (event) => {
        if (event.isTrusted) {
            lastGestureAt = now();
        }
    };

    USER_GESTURE_EVENTS.forEach((eventName) => {
        documentObject.addEventListener(eventName, markUserGesture, true);
    });

    return () => (now() - lastGestureAt <= GESTURE_WINDOW_MS ? lastGestureAt : Number.NEGATIVE_INFINITY);
}

export function registerLivewireRequestFailureHandler(Livewire, documentObject = document, { now = Date.now } = {}) {
    const gestureOfRequest = trackUserGestures(documentObject, now);
    const handleFailure = createLivewireRequestFailureHandler({ now });

    Livewire.hook('request', ({ fail }) => {
        const gestureAt = gestureOfRequest();

        fail((failure) => handleFailure({ ...failure, gestureAt }));
    });
}

/**
 * The same for the visits of the Inertia router (Svelte pages). `httpException` (a response that is no Inertia
 * page; by default Inertia shows it in a dialog) and `networkError` (no response) are the events of
 * @inertiajs/core 3. They do not name their visit, so a failure counts for the newest gesture of the visits in
 * flight (`start` to `finish`). A prefetch is never a user request.
 */
export function registerInertiaRequestFailureHandler(router, documentObject = document, { now = Date.now } = {}) {
    const gestureOfRequest = trackUserGestures(documentObject, now);
    const handleFailure = createLivewireRequestFailureHandler({ now, label: 'Inertia' });
    const visitsInFlight = new Map();
    const gestureAt = () => Math.max(Number.NEGATIVE_INFINITY, ...visitsInFlight.values());

    router.on('start', (event) => {
        visitsInFlight.set(event.detail.visit, event.detail.visit.prefetch ? Number.NEGATIVE_INFINITY : gestureOfRequest());
    });
    router.on('finish', (event) => {
        visitsInFlight.delete(event.detail.visit);
    });
    router.on('httpException', (event) => {
        const { status, data } = event.detail.response;
        handleFailure({ status, content: data, preventDefault: () => event.preventDefault(), gestureAt: gestureAt() });
    });
    router.on('networkError', (event) => {
        handleFailure({
            status: 0,
            content: String(event.detail.error),
            preventDefault: () => event.preventDefault(),
            gestureAt: gestureAt(),
            noResponse: true,
        });
    });
}
