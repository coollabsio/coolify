<?php

/*
 * The replies of a server to the scanner scripts, for the scan_*.php files of the live jobs and the deployment cases.
 */

$lines = fn (array $codes): string => implode("\n", array_map(fn (string $step, int|string $code): string => "coolify-scan-exit $step $code", array_keys($codes), $codes));
$database = fn (string $built = '2026-03-03T06:30:00Z', bool $valid = true): string => "coolify-scan-exit db-status 0 180\ncoolify-scan-payload\n".json_encode(['schemaVersion' => 'v6', 'built' => $built, 'valid' => $valid]);
$payload = fn (string $step, string $text, int $code = 0, ?int $size = null): string => "coolify-scan-exit $step $code ".($size ?? strlen($text))."\ncoolify-scan-payload\n$text";
$row = fn (string $id, array $more = []): string => json_encode(['id' => $id, 'sev' => 'High', 'pkg' => 'openssl', 'ver' => '3.0.1', 'type' => 'deb', 'art' => 'a1', 'fix' => 'fixed', 'fixv' => ['3.0.2'], 'rel' => [], 'ns' => 'debian:distro:debian:13',
    'mt' => 'exact-direct-match', 'risk' => 1.5, 'desc' => "A flaw was found in the parser of $id, which can crash.", 'cvss' => [['source' => 'vendor', 'version' => '3.1', 'score' => 7.5]], ...$more], JSON_UNESCAPED_SLASHES);

// Each function gives the rule of one step. The order of the rules is free, because each text is in one script only.
$ssh = [
    'status' => fn (string ...$outputs): array => ['match' => 'coolify-scan-exit db-status', 'sequence' => array_map(fn (string $output): array => ['stdout' => $output], $outputs ?: [$database()])],
    'update' => fn (int $code = 0): array => ['match' => 'coolify-scan-exit db-update', 'stdout' => $lines(['db-volume' => 0, 'db-update' => $code])],
    // One reply for each image reference or image ID, or a text for all.
    'inspect' => fn (string $id, ?string $digest = 'acme/shop@sha256:0000000000000000000000000000000000000000000000000000000000000000', string $platform = 'linux/amd64', int $size = 104857600): string => $lines(['inspect' => 0])."\ncoolify-scan-payload\n$id|$digest|$platform|$size",
    'free' => fn (string $bytes = '107374182400 107374182400'): array => ['match' => 'df -P', 'stdout' => $bytes],
    'save' => fn (string $markers = "coolify-scan-exit save 0\ncoolify-scan-exit sbom 0"): array => ['match' => 'docker-archive:/in/image.tar', 'stdout' => $markers],
    'packages' => fn (string $text = '{"id":"p1","name":"openssl","version":"3.0.1","type":"deb","licenses":["Apache-2.0"],"purl":"pkg:deb/debian/openssl@3.0.1","layer":"sha256:11"}', int $code = 0, ?int $size = null): array => ['match' => 'coolify-scan-exit packages', 'stdout' => $payload('packages', $text, $code, $size)],
    'grype' => fn (string $text, int $code = 0, ?int $size = null): array => ['match' => 'coolify-scan-exit grype', 'stdout' => $payload('grype', $text, $code, $size)],
    'containers' => fn (string $text): array => ['match' => 'docker container inspect --format', 'stdout' => $text],
];
// Each run has a random ID, and each new row a random UUID. The jobs are sorted before that, so they are sorted again.
$runIds = function (array $result): array {
    preg_match_all('/tmp-([a-z0-9]{24})/', json_encode($result['outside']), $runs);
    $names = [];
    foreach (array_unique($runs[1]) as $id) {
        $names[$id] = 'RUN-'.(count($names) + 1);
    }
    foreach (['image_scans', 'image_scan_notification_states'] as $table) {
        foreach ($result['rows'][$table]['added'] ?? [] as $id => $row) {
            $names += isset($row['uuid']) ? [$row['uuid'] => "UUID-$table-$id"] : [];
        }
    }
    $result = $names === [] ? $result : json_decode(strtr(json_encode($result), $names), true);
    $result['queued'] = collect($result['queued'])->sortBy(fn (mixed $entry): string => json_encode($entry))->values()->all();

    return $result;
};
$missing = ['match' => 'coolify-scan-exit inspect', 'stdout' => $lines(['inspect' => 1])];

return compact('lines', 'database', 'payload', 'row', 'ssh', 'runIds', 'missing');
