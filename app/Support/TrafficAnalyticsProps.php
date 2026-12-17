<?php

namespace App\Support;

use App\Enums\TrafficIpMode;

/**
 * The Svelte props of the traffic analytics data (livewire/analytics.blade.php and its livewire/traffic/_* partials):
 * the result of LoadTrafficAnalytics with the display texts that the Blade views compute with PHP helpers
 * (compactNumber, formatBytes, formatLatency, countryName, deviceLabel, …), so both stacks show the same text.
 * The client sorts and pages the rows by their `sort` values (resources/js/traffic-table.js).
 */
class TrafficAnalyticsProps
{
    private const STATUS_COLORS = ['2xx' => '#3b82f6', '3xx' => '#eab308', '4xx' => '#ec4899', '5xx' => '#a855f7'];

    /** The breakdown sections after the device chart, in the order of the Blade page. */
    private const BREAKDOWN_SECTIONS = [
        'protocol' => ['Top HTTP versions', 'Request volume by negotiated HTTP protocol version.'],
        'cache' => ['Top cache statuses', 'Reverse-proxy cache outcome (hit, miss, bypass, …) by request count.'],
        'status' => ['Top status codes', 'Most frequent HTTP response status codes for the selected range.'],
        'referer' => ['Referrers', null],
        'browser' => ['Browsers', null],
        'os' => ['Operating systems', null],
        'agent' => ['AI agents & bots', 'Bot and AI-crawler traffic (GPTBot, ClaudeBot, Googlebot, …) by request count.'],
        'ip' => [null, null],
        'useragent' => ['Top user agents', 'Most frequent raw User-Agent strings for the selected range.'],
    ];

    /**
     * @param  array<string, mixed>  $data  the `data` of LoadTrafficAnalytics::handle()
     * @param  array<string, mixed>  $chart  LoadTrafficAnalytics::chartPayload()
     * @return array<string, mixed>
     */
    public static function make(array $data, string $ipMode, array $chart): array
    {
        $overview = $data['overview'];
        $requests = (int) ($overview['requests'] ?? 0);
        $errors = (int) ($overview['s4xx'] ?? 0) + (int) ($overview['s5xx'] ?? 0);
        $bandwidth = (int) ($overview['bytesIn'] ?? 0) + (int) ($overview['bytesOut'] ?? 0);
        $breakdowns = $data['breakdowns'];

        return [
            'overview' => [
                'requests' => compactNumber($requests),
                'requestsTitle' => number_format($requests).' requests',
                'uniques' => compactNumber((int) ($overview['uniqueVisitors'] ?? 0)),
                'uniquesTitle' => number_format((int) ($overview['uniqueVisitors'] ?? 0)).' unique visitors',
                'bandwidth' => formatBytes($bandwidth),
                'errorRate' => ($requests === 0 ? 0.0 : round(($errors / $requests) * 100, 2)).'%',
                'latency' => formatLatency($overview['latencyP95'] ?? 0),
            ],
            'latencyApproximate' => (bool) $data['latencyApproximate'],
            'uniquesApproximate' => (bool) $data['uniquesApproximate'],
            'chart' => $chart,
            'hasRequestSeries' => array_sum($chart['requestsSpark']) > 0,
            'statusCodes' => self::statusCodes($overview),
            'topHosts' => self::hosts($data['topHosts']),
            'topApps' => self::apps($data['topApps']),
            'topPaths' => self::paths($data['topPaths']),
            'geo' => self::geo((array) ($breakdowns['country'] ?? []), trafficCityRows((array) ($breakdowns['city'] ?? [])), $data['attribution']),
            'hasDeviceData' => array_sum($chart['deviceSeries']) > 0,
            'breakdowns' => self::breakdowns($breakdowns, $ipMode),
        ];
    }

    /**
     * @param  array<string, mixed>  $overview
     * @return array{total: int, codes: list<array{label: string, count: int, text: string, title: string, color: string, width: float, pct: string}>}
     */
    private static function statusCodes(array $overview): array
    {
        $counts = [];
        foreach (array_keys(self::STATUS_COLORS) as $label) {
            $counts[$label] = (int) ($overview['s'.$label] ?? 0);
        }
        $total = array_sum($counts);

        return [
            'total' => $total,
            'codes' => array_map(fn (string $label): array => [
                'label' => $label,
                'count' => $counts[$label],
                'text' => compactNumber($counts[$label]),
                'number' => number_format($counts[$label]),
                'color' => self::STATUS_COLORS[$label],
                'width' => $total > 0 ? round($counts[$label] / $total * 100, 3) : 0,
                'pct' => $total > 0 ? round($counts[$label] / $total * 100, 1).'%' : '0%',
            ], array_keys(self::STATUS_COLORS)),
        ];
    }

    /**
     * The requests and bandwidth texts and the bar width of one row.
     *
     * @return array{requestsText: string, requestsTitle: string, bytesText: string, width: float}
     */
    private static function volume(int $requests, int $bytes, int $maxRequests): array
    {
        return [
            'requestsText' => compactNumber($requests),
            'requestsTitle' => number_format($requests).' requests',
            'bytesText' => formatBytes($bytes),
            'width' => min(100, round(($requests / $maxRequests) * 100, 1)),
        ];
    }

    /**
     * @param  array<int, array<string, mixed>>  $hosts
     * @return list<array<string, mixed>>
     */
    private static function hosts(array $hosts): array
    {
        $max = max(1, (int) collect($hosts)->max('requests'));

        return array_values(array_map(function (array $row) use ($max): array {
            $host = (string) ($row['host'] ?? '');
            $requests = (int) ($row['requests'] ?? 0);
            $bandwidth = (int) ($row['bandwidth'] ?? 0);

            return [
                'key' => md5($host),
                'host' => $host,
                'pinned' => $host === '',
                'sort' => ['name' => $host, 'requests' => $requests, 'bytesOut' => $bandwidth],
                ...self::volume($requests, $bandwidth, $max),
            ];
        }, $hosts));
    }

    /**
     * @param  array<int, array<string, mixed>>  $apps
     * @return list<array<string, mixed>>
     */
    private static function apps(array $apps): array
    {
        $max = max(1, (int) collect($apps)->max('requests'));

        return array_values(array_map(fn (array $row): array => [
            'key' => (string) $row['uuid'],
            'name' => (string) $row['name'],
            'domain' => $row['domain'] ?? null,
            'link' => $row['link'] ?? null,
            'isService' => ! empty($row['isService']),
            'sort' => ['name' => (string) $row['name'], 'requests' => (int) $row['requests'], 'bytesOut' => (int) $row['bandwidth']],
            ...self::volume((int) $row['requests'], (int) $row['bandwidth'], $max),
        ], $apps));
    }

    /**
     * @param  array<int, array<string, mixed>>  $paths
     * @return list<array<string, mixed>>
     */
    private static function paths(array $paths): array
    {
        $max = max(1, (int) collect($paths)->max('requests'));

        return array_values(array_map(function (array $path) use ($max): array {
            $domain = $path['domain'] ?? null;
            $pathStr = (string) ($path['path'] ?? '');
            $isOther = $pathStr === '__other__';
            $requests = (int) ($path['requests'] ?? 0);
            $s4xx = (int) ($path['s4xx'] ?? 0);
            $s5xx = (int) ($path['s5xx'] ?? 0);
            $bytesOut = (int) ($path['bytesOut'] ?? 0);
            $p95 = (float) ($path['p95'] ?? 0);
            $errorRate = $requests > 0 ? round((($s4xx + $s5xx) / $requests) * 100, 1) : 0;

            return [
                'key' => md5($domain."\n".$pathStr),
                'path' => $pathStr,
                'domain' => $domain,
                'isOther' => $isOther,
                'pinned' => $isOther,
                'href' => $domain && ! $isOther ? 'https://'.$domain.$pathStr : null,
                's4xx' => $s4xx,
                's4xxText' => compactNumber($s4xx),
                's4xxTitle' => number_format($s4xx).' client-error responses',
                's5xx' => $s5xx,
                's5xxText' => compactNumber($s5xx),
                's5xxTitle' => number_format($s5xx).' server-error responses',
                'errorRate' => $errorRate,
                'errorRateText' => $errorRate.'%',
                'p95Text' => formatLatency($p95),
                'p95Title' => 'p95 latency: '.number_format($p95, 1).' ms',
                'sort' => ['name' => $pathStr.' '.$domain, 'requests' => $requests, 's4xx' => $s4xx, 's5xx' => $s5xx, 'errorRate' => $errorRate, 'bytesOut' => $bytesOut, 'p95' => $p95],
                ...self::volume($requests, $bytesOut, $max),
            ];
        }, $paths));
    }

    /**
     * livewire/traffic/_geo.blade.php: the country rows (invalid codes merged into one Unknown row), the city rows,
     * and the globe markers.
     *
     * @param  array<int, array<string, mixed>>  $countries
     * @param  array<int, array<string, mixed>>  $cities  trafficCityRows()
     * @return array<string, mixed>
     */
    private static function geo(array $countries, array $cities, ?string $attribution): array
    {
        $rows = collect($countries)
            ->map(fn ($r) => [
                'value' => strtoupper((string) data_get($r, 'value', '')),
                'requests' => (int) data_get($r, 'requests', 0),
                'bytesOut' => (int) data_get($r, 'bytesOut', 0),
            ])
            ->filter(fn ($r) => $r['requests'] > 0);

        [$known, $unknown] = $rows->partition(
            fn ($r) => preg_match('/^[A-Z]{2}$/', $r['value']) && countryName($r['value']) !== 'Unknown'
        );

        $countryRows = $known->values();
        if ($unknown->isNotEmpty()) {
            $countryRows->push(['value' => '', 'requests' => $unknown->sum('requests'), 'bytesOut' => $unknown->sum('bytesOut')]);
        }
        $countryRows = $countryRows->sortByDesc('requests')->values();
        $maxRequests = max(1, (int) $countryRows->max('requests'));
        $maxCityRequests = max(1, (int) collect($cities)->max('requests'));

        return [
            'countries' => $countryRows->map(fn (array $row): array => [
                'key' => $row['value'] === '' ? 'unknown' : $row['value'],
                'code' => $row['value'],
                'name' => $row['value'] === '' ? 'Unknown' : countryName($row['value']),
                'flag' => $row['value'] === '' ? null : countryFlagUrl($row['value']),
                'flag2x' => $row['value'] === '' ? null : countryFlagUrl($row['value'], '48x36'),
                ...self::volume($row['requests'], $row['bytesOut'], $maxRequests),
            ])->all(),
            'cities' => array_map(fn (array $row): array => [
                'key' => md5($row['key']),
                'name' => $row['name'],
                'detail' => $row['detail'],
                'label' => $row['label'],
                'lat' => $row['lat'],
                'lon' => $row['lon'],
                'flag' => countryFlagUrl($row['country']),
                'flag2x' => countryFlagUrl($row['country'], '48x36'),
                ...self::volume($row['requests'], $row['bytesOut'], $maxCityRequests),
            ], $cities),
            'markers' => trafficGeoMarkers($known->all(), $cities),
            'attribution' => $attribution,
        ];
    }

    /**
     * livewire/traffic/_breakdown-section.blade.php for every breakdown section of the page, in page order.
     *
     * @param  array<string, array<int, array<string, mixed>>>  $breakdowns
     * @return list<array<string, mixed>>
     */
    private static function breakdowns(array $breakdowns, string $ipMode): array
    {
        $mode = TrafficIpMode::tryFrom($ipMode) ?? TrafficIpMode::Full;
        $sections = [];
        foreach (self::BREAKDOWN_SECTIONS as $dimension => [$label, $helper]) {
            if ($dimension === 'ip') {
                if ($mode === TrafficIpMode::Off) {
                    continue;
                }
                [$label, $helper] = [$mode->breakdownLabel(), $mode->breakdownHelper()];
            }
            $sections[] = self::breakdown($dimension, $label, (array) ($breakdowns[$dimension] ?? []), $helper);
        }

        return $sections;
    }

    /**
     * @param  array<int, array<string, mixed>>  $rows
     * @return array<string, mixed>
     */
    private static function breakdown(string $dimension, string $label, array $rows, ?string $helper): array
    {
        $maxRequests = max(1, (int) collect($rows)->max('requests'));

        return [
            'dimension' => $dimension,
            'label' => $label,
            'helper' => $helper ?? 'Top '.strtolower($label).' by request count for the selected range.',
            'rows' => array_values(array_map(function (array $row) use ($dimension, $maxRequests): array {
                $value = (string) ($row['value'] ?? '');
                $isOther = $value === '__other__';
                $host = ! $isOther && $dimension === 'referer' ? refererHost($value) : null;
                $display = $isOther
                    ? 'Other'
                    : match ($dimension) {
                        'device' => deviceLabel($value),
                        'referer' => $host ?? 'Direct / none',
                        'status' => $value === '0' ? 'No response status (0)' : ($value !== '' ? $value : 'Unknown'),
                        default => $value !== '' ? $value : 'Unknown',
                    };
                $requests = (int) ($row['requests'] ?? 0);
                $bytesOut = (int) ($row['bytesOut'] ?? 0);

                return [
                    'key' => md5($value),
                    'display' => $display,
                    'host' => $host,
                    'favicon' => $host ? refererFaviconUrl($host) : null,
                    'pinned' => $isOther,
                    'hidable' => $dimension === 'useragent' && isContainerToolingUserAgent($value),
                    'sort' => ['name' => $display, 'requests' => $requests, 'bytesOut' => $bytesOut],
                    ...self::volume($requests, $bytesOut, $maxRequests),
                ];
            }, $rows)),
        ];
    }
}
