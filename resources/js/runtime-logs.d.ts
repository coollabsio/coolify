export type LogLevel = 'error' | 'warning' | 'debug' | 'info';

export type LogLine = Readonly<{
    id: number;
    ts: string;
    text: string;
    source: string;
    sourceColor: string;
    lower: string;
    level: LogLevel;
}>;

export type LogFilters = Record<LogLevel, boolean>;

export const MAX_CLIENT_LOG_LINES: number;
export const STREAM_INTERVAL_MS: number;
export function formatLogDetails(content: string): string;
export function isExpandableLog(content: string, truncated: boolean): boolean;
export function getLogLevel(content: string): LogLevel;
export function parseLogLines(output: string | null | undefined, nextId: () => number): LogLine[];
export function newLinesSince(existing: LogLine[], incoming: LogLine[]): LogLine[];
export function lastTimestamp(lines: LogLine[]): string | null;
export function isFindShortcut(event: KeyboardEvent): boolean;
export function readLogFilters(saved: string | null): LogFilters;
export function filterLogLines(lines: LogLine[], filters: LogFilters, query: string): LogLine[];
export function highlightSegments(text: string, query: string): { text: string; match: boolean }[];
export function createTimestampFormatter(timeZone?: string | null): ((ts: string) => string) & { formatter: Intl.DateTimeFormat };
export function prefersTextView(stored: string | null): boolean;
export function initializeRuntimeLogsComponent(): void;
