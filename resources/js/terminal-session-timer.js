export const MAX_TERMINAL_SESSION_SECONDS = 8 * 60 * 60;
export const TERMINAL_SESSION_WARNING_SECONDS = 30 * 60;
export const TERMINAL_SESSION_DANGER_SECONDS = 5 * 60;

export function formatTerminalSessionRemainingTime(seconds) {
    const remainingSeconds = Math.max(0, Math.ceil(seconds));

    if (remainingSeconds === 0) {
        return 'expired';
    }

    const totalMinutes = Math.floor(remainingSeconds / 60);
    const hours = Math.floor(totalMinutes / 60);
    const minutes = totalMinutes % 60;
    const secondsPart = remainingSeconds % 60;

    if (hours === 0) {
        return `${minutes}m ${String(secondsPart).padStart(2, '0')}s`;
    }

    return `${hours}h ${String(minutes).padStart(2, '0')}m ${String(secondsPart).padStart(2, '0')}s`;
}

/** The label of the session timer, or '' before a session started. */
export function terminalSessionRemainingLabel(remainingSeconds) {
    if (remainingSeconds === null) {
        return '';
    }

    return `Session expires in ${formatTerminalSessionRemainingTime(remainingSeconds)}`;
}

/** The colors of the session timer: red in the last 5 minutes, yellow in the last 30 minutes. */
export function terminalSessionTimerClass(remainingSeconds) {
    if (remainingSeconds === null) {
        return 'text-neutral-300 bg-black/70 border-white/10';
    }

    if (remainingSeconds <= TERMINAL_SESSION_DANGER_SECONDS) {
        return 'text-red-200 bg-red-950/80 border-red-500/40';
    }

    if (remainingSeconds <= TERMINAL_SESSION_WARNING_SECONDS) {
        return 'text-yellow-200 bg-yellow-950/80 border-yellow-500/40';
    }

    return 'text-neutral-300 bg-black/70 border-white/10';
}
