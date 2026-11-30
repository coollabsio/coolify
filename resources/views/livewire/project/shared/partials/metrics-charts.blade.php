    <x-application.settings-section id="cpu-metrics-section" title="CPU usage"
        helper="CPU usage of the container, as in docker stats. 100% means one CPU core is fully busy, so a container that uses more than one core can go above 100%. The maximum is the number of cores × 100%.">
        <x-slot:actions>
            <div wire:ignore id="{!! $chartId !!}-cpu-legend" class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs"></div>
        </x-slot:actions>
        <div wire:ignore id="{!! $chartId !!}-cpu" class="min-h-[240px] w-full"></div>

        @script
        <script>
            (() => {
                checkTheme();

                const cpuChart = new ApexCharts(document.getElementById('{!! $chartId !!}-cpu'), {
                    chart: {
                        height: 240,
                        type: 'area',
                        toolbar: {
                            show: false
                        },
                        zoom: {
                            enabled: false
                        },
                        animations: {
                            enabled: true
                        },
                        background: 'transparent',
                    },
                    series: [{
                        name: 'CPU',
                        data: [],
                    }],
                    colors: [cpuColor],
                    stroke: {
                        curve: 'smooth',
                        width: 2,
                    },
                    fill: {
                        type: 'gradient',
                        gradient: {
                            opacityFrom: 0.28,
                            opacityTo: 0.02,
                            stops: [0, 90, 100],
                        },
                    },
                    dataLabels: {
                        enabled: false,
                    },
                    grid: {
                        borderColor: 'rgba(128, 128, 128, 0.14)',
                        strokeDashArray: 4,
                    },
                    legend: {
                        show: false,
                    },
                    xaxis: {
                        type: 'datetime',
                        labels: {
                            datetimeUTC: true,
                            style: {
                                colors: textColor,
                            },
                        },
                    },
                    yaxis: {
                        min: 0,
                        max: max => max > 0 ? max * 1.2 : 1,
                        forceNiceScale: true,
                        labels: {
                            style: {
                                colors: textColor,
                            },
                            formatter: value => {
                                const precision = Math.abs(value) < 1 ? 2 : 1;

                                return `${Number(value.toFixed(precision))}%`;
                            },
                        },
                    },
                    noData: {
                        text: 'Loading CPU metrics…',
                        style: {
                            color: textColor,
                        },
                    },
                    tooltip: {
                        shared: false,
                        intersect: false,
                        followCursor: false,
                        fixed: {
                            enabled: false,
                        },
                        marker: {
                            show: false,
                        },
                        custom: ({ series, seriesIndex, dataPointIndex, w }) => {
                            const value = series[seriesIndex][dataPointIndex];
                            const timestamp = w.globals.seriesX[seriesIndex][dataPointIndex];
                            const date = new Date(timestamp);

                            return `<div class="apexcharts-tooltip-custom">
                                <div class="apexcharts-tooltip-custom-value">CPU: <span class="apexcharts-tooltip-value-bold">${value}%</span></div>
                                <div class="apexcharts-tooltip-custom-title">${date.toLocaleString(undefined, { timeZone: 'UTC', hour12: false })} UTC</div>
                            </div>`;
                        },
                    },
                });

                cpuChart.render();
                window.syncChartTooltips('{!! $chartId !!}', [cpuChart]);

                Livewire.on('refreshChartData-{!! $chartId !!}-cpu', chartData => {
                    checkTheme();
                    cpuChart.updateOptions({
                        colors: [cpuColor],
                        series: [{
                            name: 'CPU',
                            data: chartData[0].seriesData,
                        }],
                        xaxis: {
                            type: 'datetime',
                            labels: {
                                datetimeUTC: true,
                                style: {
                                    colors: textColor,
                                },
                            },
                        },
                        yaxis: {
                            min: 0,
                            max: max => max > 0 ? max * 1.2 : 1,
                            forceNiceScale: true,
                            labels: {
                                style: {
                                    colors: textColor,
                                },
                                formatter: value => {
                                    const precision = Math.abs(value) < 1 ? 2 : 1;

                                    return `${Number(value.toFixed(precision))}%`;
                                },
                            },
                        },
                        noData: {
                            text: 'No CPU metrics available',
                            style: {
                                color: textColor,
                            },
                        },
                    });
                    renderChartLegend(document.getElementById('{!! $chartId !!}-cpu-legend'), [{
                        name: 'CPU',
                        color: cpuColor,
                        data: chartData[0].seriesData,
                        formatter: value => `${Number(value.toFixed(Math.abs(value) < 1 ? 2 : 1))}%`,
                    }]);
                });
            })();
        </script>
        @endscript
    </x-application.settings-section>

    <x-application.settings-section id="memory-metrics-section" title="Memory usage"
        helper="Memory consumed by the application container, measured in megabytes.">
        <x-slot:actions>
            <div wire:ignore id="{!! $chartId !!}-memory-legend" class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs"></div>
        </x-slot:actions>
        <div wire:ignore id="{!! $chartId !!}-memory" class="min-h-[240px] w-full"></div>

        @script
        <script>
            (() => {
                checkTheme();

                const formatMemory = value => value >= 1024 ? `${Number((value / 1024).toFixed(1))} GB` : `${Math.round(value)} MB`;

                const memoryChart = new ApexCharts(document.getElementById('{!! $chartId !!}-memory'), {
                    chart: {
                        height: 240,
                        type: 'area',
                        toolbar: {
                            show: false
                        },
                        zoom: {
                            enabled: false
                        },
                        animations: {
                            enabled: true
                        },
                        background: 'transparent',
                    },
                    series: [{
                        name: 'Memory',
                        data: [],
                    }],
                    colors: [ramColor],
                    stroke: {
                        curve: 'smooth',
                        width: 2,
                    },
                    fill: {
                        type: 'gradient',
                        gradient: {
                            opacityFrom: 0.28,
                            opacityTo: 0.02,
                            stops: [0, 90, 100],
                        },
                    },
                    dataLabels: {
                        enabled: false,
                    },
                    grid: {
                        borderColor: 'rgba(128, 128, 128, 0.14)',
                        strokeDashArray: 4,
                    },
                    legend: {
                        show: false,
                    },
                    xaxis: {
                        type: 'datetime',
                        labels: {
                            datetimeUTC: true,
                            style: {
                                colors: textColor,
                            },
                        },
                    },
                    yaxis: {
                        min: 0,
                        max: max => max > 0 ? max * 1.2 : 1,
                        forceNiceScale: true,
                        labels: {
                            style: {
                                colors: textColor,
                            },
                            formatter: formatMemory,
                        },
                    },
                    noData: {
                        text: 'Loading memory metrics…',
                        style: {
                            color: textColor,
                        },
                    },
                    tooltip: {
                        shared: false,
                        intersect: false,
                        followCursor: false,
                        fixed: {
                            enabled: false,
                        },
                        marker: {
                            show: false,
                        },
                        custom: ({ series, seriesIndex, dataPointIndex, w }) => {
                            const value = series[seriesIndex][dataPointIndex];
                            const timestamp = w.globals.seriesX[seriesIndex][dataPointIndex];
                            const date = new Date(timestamp);

                            return `<div class="apexcharts-tooltip-custom">
                                <div class="apexcharts-tooltip-custom-value">Memory: <span class="apexcharts-tooltip-value-bold">${value} MB</span></div>
                                <div class="apexcharts-tooltip-custom-title">${date.toLocaleString(undefined, { timeZone: 'UTC', hour12: false })} UTC</div>
                            </div>`;
                        },
                    },
                });

                memoryChart.render();
                window.syncChartTooltips('{!! $chartId !!}', [memoryChart]);

                Livewire.on('refreshChartData-{!! $chartId !!}-memory', chartData => {
                    checkTheme();
                    memoryChart.updateOptions({
                        colors: [ramColor],
                        series: [{
                            name: 'Memory',
                            data: chartData[0].seriesData,
                        }],
                        xaxis: {
                            type: 'datetime',
                            labels: {
                                datetimeUTC: true,
                                style: {
                                    colors: textColor,
                                },
                            },
                        },
                        yaxis: {
                            min: 0,
                            max: max => max > 0 ? max * 1.2 : 1,
                            forceNiceScale: true,
                            labels: {
                                style: {
                                    colors: textColor,
                                },
                                formatter: formatMemory,
                            },
                        },
                        noData: {
                            text: 'No memory metrics available',
                            style: {
                                color: textColor,
                            },
                        },
                    });
                    renderChartLegend(document.getElementById('{!! $chartId !!}-memory-legend'), [{
                        name: 'Memory',
                        color: ramColor,
                        data: chartData[0].seriesData,
                        formatter: formatMemory,
                    }]);
                });
            })();
        </script>
        @endscript
    </x-application.settings-section>
