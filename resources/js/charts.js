// Chart helpers that the Livewire chart scripts (as globals from app.js) and the Svelte charts (imports) both use.

/**
 * Time lines for chart tooltips. By default only the browser time zone is shown;
 * the "Chart times" option on the Appearance page adds the UTC time.
 *
 * @param {number} timestamp
 * @param {{ seconds?: boolean }} [options]
 * @returns {string}
 */
export function chartTooltipTime(timestamp, { seconds = true } = {}) {
    const format = (timeZone) => new Date(timestamp).toLocaleString(undefined, {
        month: 'short',
        day: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
        ...(seconds ? { second: '2-digit' } : {}),
        hourCycle: 'h23',
        ...(timeZone ? { timeZone, timeZoneName: 'short' } : {}),
    });
    if (localStorage.getItem('chartTimes') !== 'utc') {
        return `<div class="apexcharts-tooltip-custom-title">${format()}</div>`;
    }
    const localTimeZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
    return `<div class="apexcharts-tooltip-custom-title">Your time: ${format(localTimeZone)}</div>
                <div class="apexcharts-tooltip-custom-title">UTC: ${format('UTC')}</div>`;
}

const chartSyncGroups = {};

/**
 * Shows the tooltip at the same time on every chart of a group while one of them is hovered.
 * ApexCharts' own chart.group needs equal widths and equal x ranges, so it does not
 * fit side-by-side cards. Instead, replay the hover as a mouse event at the matching x.
 * Charts can join a group from separate scripts; charts removed from the page drop out.
 *
 * @param {string} group
 * @param {Array<{ el: HTMLElement, w: { globals: { minX: number, maxX: number } } }>} charts
 */
export function syncChartTooltips(group, charts) {
    const grid = chart => chart.el.querySelector('.apexcharts-grid')?.getBoundingClientRect();
    const hoverArea = chart => chart.el.querySelector('.apexcharts-svg');
    const hide = chart => hoverArea(chart)?.dispatchEvent(new MouseEvent('mouseout', { clientX: 0, clientY: -1 }));
    const peers = source => chartSyncGroups[group].filter(chart => chart !== source && chart.el.isConnected);

    chartSyncGroups[group] = [
        ...(chartSyncGroups[group] ?? []).filter(chart => chart.el.isConnected),
        ...charts,
    ];

    charts.forEach(source => {
        source.el.addEventListener('mousemove', event => {
            // Replayed events are untrusted; skip them so charts do not echo each other.
            const rect = grid(source);
            const { minX, maxX } = source.w.globals;
            if (!event.isTrusted || !rect?.width || !(maxX > minX)) {
                return;
            }
            // ApexCharts hides the source tooltip outside the plot grid; hide the peers too.
            if (event.clientX < rect.left || event.clientX > rect.right || event.clientY < rect.top || event.clientY > rect.bottom) {
                peers(source).forEach(hide);
                return;
            }
            const timestamp = minX + (event.clientX - rect.left) / rect.width * (maxX - minX);

            peers(source).forEach(chart => {
                const target = grid(chart);
                const { minX: min, maxX: max } = chart.w.globals;
                if (!target?.width || !(max > min) || timestamp < min || timestamp > max) {
                    hide(chart);
                    return;
                }
                hoverArea(chart)?.dispatchEvent(new MouseEvent('mousemove', {
                    clientX: target.left + (timestamp - min) / (max - min) * target.width,
                    clientY: target.top + target.height / 2,
                }));
            });
        });
        source.el.addEventListener('mouseleave', () => peers(source).forEach(hide));
    });
}

/**
 * Chart legend in a card header: one entry per series with its last known value.
 *
 * @param {HTMLElement | null} element
 * @param {Array<{ name: string, color: string, data: Array<[number, number | null]> | null, formatter: (value: number) => string }>} items
 */
export function renderChartLegend(element, items) {
    if (!element) return;
    element.replaceChildren(...items.map(({ name, color, data, formatter }) => {
        const last = (data || []).findLast(point => point?.[1] !== null && point?.[1] !== undefined);
        const item = document.createElement('span');
        item.className = 'inline-flex items-center gap-1.5';
        const dot = document.createElement('span');
        dot.className = 'size-2 shrink-0 rounded-full';
        dot.style.backgroundColor = color;
        const label = document.createElement('span');
        label.className = 'text-neutral-500 dark:text-fg-dim';
        label.textContent = name;
        item.append(dot, label);
        if (last) {
            const value = document.createElement('span');
            value.className = 'font-medium tabular-nums text-black dark:text-fg';
            value.textContent = formatter(last[1]);
            item.append(value);
        }
        return item;
    }));
}
