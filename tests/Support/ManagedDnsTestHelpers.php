<?php

use App\Models\Application;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\Http;

/*
| Shared helpers for managed DNS tests: an in-memory fake of the Cloudflare DNS record API.
*/

/**
 * Fakes the Cloudflare DNS record API with an in-memory record store.
 *
 * @param  array<int, array<string, mixed>>  $records
 */
function fakeCloudflareDns(array $records = []): ArrayObject
{
    $state = new ArrayObject(['records' => collect($records)->keyBy('id')->all(), 'next' => 1]);

    Http::fake(function (Request $request) use ($state) {
        if (! preg_match('#^https://api\.cloudflare\.com/client/v4/zones/[^/]+/dns_records(?:/([^/?]+))?(?:\?(.*))?$#', $request->url(), $matches)) {
            return Http::response(['success' => false], 404);
        }
        $id = ($matches[1] ?? '') !== '' ? $matches[1] : null;
        $records = $state['records'];

        if ($id === null && $request->method() === 'GET') {
            parse_str($matches[2] ?? '', $query);
            $result = collect($records)->filter(fn (array $record): bool => $record['name'] === ($query['name'] ?? null)
                && (! isset($query['type']) || $record['type'] === $query['type']))->values()->all();

            return Http::response(['success' => true, 'result' => $result]);
        }
        if ($id === null && $request->method() === 'POST') {
            $id = 'record-new-'.$state['next'];
            $state['next']++;
            $records[$id] = array_merge(['proxied' => false, 'ttl' => 1, 'comment' => null], $request->data(), ['id' => $id]);
            $state['records'] = $records;

            return Http::response(['success' => true, 'result' => $records[$id]]);
        }
        if (! isset($records[$id])) {
            return Http::response(['success' => false, 'errors' => [['code' => 81044, 'message' => 'Record does not exist.']]], 404);
        }
        if ($request->method() === 'PATCH') {
            $records[$id] = array_merge($records[$id], $request->data());
            $state['records'] = $records;
        }
        if ($request->method() === 'DELETE') {
            unset($records[$id]);
            $state['records'] = $records;

            return Http::response(['success' => true, 'result' => ['id' => $id]]);
        }

        return Http::response(['success' => true, 'result' => $records[$id]]);
    });

    return $state;
}

function createDnsTestApplication(object $test, string $fqdn): Application
{
    $application = Application::factory()->create([
        'environment_id' => $test->environment->id,
        'destination_id' => $test->destination->id,
        'destination_type' => $test->destination->getMorphClass(),
        'fqdn' => $fqdn,
        'build_pack' => 'nixpacks',
    ]);
    $application->settings()->update(['is_container_label_readonly_enabled' => true]);

    return $application->fresh();
}

function sentDnsRequests(string $method): int
{
    return Http::recorded(fn (Request $request) => $request->method() === $method
        && str_contains($request->url(), 'api.cloudflare.com'))->count();
}

/**
 * Fakes the Hetzner Cloud zone and RRSet API with an in-memory store of record sets keyed by `name/type`.
 * `zones` are the zone pages of GET /zones. `actionStatus` is the status of each action that a change returns, and
 * `polledAction` is the action that GET /zones/actions/{id} returns. Creating a record set of a type in $failCreates fails.
 *
 * @param  array<int, array<string, mixed>>  $rrsets
 * @param  array<int, string>  $failCreates
 */
function fakeHetznerDns(array $rrsets = [], array $zones = [], string $actionStatus = 'success', ?array $polledAction = null, array $failCreates = []): ArrayObject
{
    $state = new ArrayObject(['rrsets' => collect($rrsets)->keyBy(fn (array $rrset): string => "{$rrset['name']}/{$rrset['type']}")->all()]);
    $action = fn (): array => ['action' => ['id' => 7, 'status' => $actionStatus, 'error' => null]];

    Http::fake(function (Request $request) use ($state, $zones, $action, $polledAction, $failCreates) {
        $path = (string) parse_url($request->url(), PHP_URL_PATH);
        parse_str((string) parse_url($request->url(), PHP_URL_QUERY), $query);
        if ($path === '/v1/zones') {
            $page = (int) ($query['page'] ?? 1);

            return Http::response(['zones' => $zones[$page - 1] ?? [], 'meta' => ['pagination' => ['next_page' => isset($zones[$page]) ? $page + 1 : null]]]);
        }
        if (preg_match('#^/v1/zones/actions/\d+$#', $path)) {
            return Http::response(['action' => $polledAction]);
        }
        if (! preg_match('#^/v1/zones/[^/]+/rrsets(?:/([^/]+)/([^/]+))?(?:/actions/([a-z_]+))?$#', $path, $matches)) {
            return Http::response(['error' => ['code' => 'not_found']], 404);
        }
        $rrsets = $state['rrsets'];
        $id = isset($matches[1]) && $matches[1] !== '' ? "{$matches[1]}/{$matches[2]}" : null;

        if ($id === null && $request->method() === 'GET') {
            return Http::response(['rrsets' => collect($rrsets)->filter(fn (array $rrset): bool => $rrset['name'] === ($query['name'] ?? null)
                && (! isset($query['type']) || $rrset['type'] === $query['type']))->values()->all()]);
        }
        if ($id === null && $request->method() === 'POST') {
            $data = $request->data();
            if (in_array($data['type'], $failCreates, true)) {
                return Http::response(['error' => ['code' => 'invalid_input', 'message' => 'invalid input']], 422);
            }
            $rrsets["{$data['name']}/{$data['type']}"] = ['name' => $data['name'], 'type' => $data['type'], 'ttl' => $data['ttl'] ?? 3600, 'records' => $data['records']];
            $state['rrsets'] = $rrsets;

            return Http::response(['rrset' => $data, ...$action()], 201);
        }
        if (! isset($rrsets[$id]) && ($matches[3] ?? '') === 'add_records') {
            $rrsets[$id] = ['name' => $matches[1], 'type' => $matches[2], 'ttl' => $request->data()['ttl'] ?? 3600, 'records' => []];
        }
        if (! isset($rrsets[$id])) {
            return Http::response(['error' => ['code' => 'not_found']], 404);
        }
        $values = array_column($request->data()['records'] ?? [], 'value');
        $records = $rrsets[$id]['records'];
        match ($matches[3] ?? '') {
            'set_records' => $records = $request->data()['records'],
            'add_records' => $records = [...$records, ...$request->data()['records']],
            'update_records' => $records = array_map(fn (array $record): array => in_array($record['value'], $values, true)
                ? collect($request->data()['records'])->firstWhere('value', $record['value'])
                : $record, $records),
            'remove_records' => $records = array_values(array_filter($records, fn (array $record): bool => ! in_array($record['value'], $values, true))),
            default => null,
        };
        if (($matches[3] ?? '') !== '') {
            $rrsets[$id]['records'] = $records;
            if ($records === []) {
                unset($rrsets[$id]);
            }
            $state['rrsets'] = $rrsets;

            return Http::response($action(), 201);
        }

        return Http::response(['rrset' => $rrsets[$id]]);
    });

    return $state;
}

/**
 * Fakes the DigitalOcean domain and domain record API with an in-memory record store. Record names are relative to
 * the domain, as DigitalOcean stores them. Each create or update of a record of a type in $failTypes fails.
 *
 * @param  array<int, array<string, mixed>>  $records
 * @param  array<int, array<int, string>>  $domainPages
 * @param  array<int, string>  $failTypes
 */
function fakeDigitalOceanDns(array $records = [], array $domainPages = [], array $failTypes = []): ArrayObject
{
    $state = new ArrayObject(['records' => collect($records)->keyBy('id')->all(), 'next' => 100]);

    Http::fake(function (Request $request) use ($state, $domainPages, $failTypes) {
        $path = (string) parse_url($request->url(), PHP_URL_PATH);
        parse_str((string) parse_url($request->url(), PHP_URL_QUERY), $query);
        if ($path === '/v2/domains') {
            $page = (int) ($query['page'] ?? 1);
            $next = isset($domainPages[$page]) ? 'https://api.digitalocean.com/v2/domains?per_page=200&page='.($page + 1) : null;

            return Http::response(['domains' => array_map(fn (string $name): array => ['name' => $name], $domainPages[$page - 1] ?? []), 'links' => ['pages' => array_filter(['next' => $next])]]);
        }
        if (! preg_match('#^/v2/domains/([^/]+)/records(?:/(\d+))?$#', $path, $matches)) {
            return Http::response(['id' => 'not_found'], 404);
        }
        $domain = $matches[1];
        $id = isset($matches[2]) ? (int) $matches[2] : null;
        $records = $state['records'];
        $fqdn = fn (array $record): string => $record['name'] === '@' ? $domain : "{$record['name']}.{$domain}";

        if ($id === null && $request->method() === 'GET') {
            return Http::response(['domain_records' => collect($records)->filter(fn (array $record): bool => $fqdn($record) === ($query['name'] ?? null)
                && (! isset($query['type']) || $record['type'] === $query['type']))->values()->all()]);
        }
        if ($id === null && $request->method() === 'POST') {
            if (in_array($request->data()['type'], $failTypes, true)) {
                return Http::response(['id' => 'server_error'], 500);
            }
            $id = $state['next']++;
            $records[$id] = [...$request->data(), 'id' => $id];
            $state['records'] = $records;

            return Http::response(['domain_record' => $records[$id]], 201);
        }
        if (! isset($records[$id])) {
            return Http::response(['id' => 'not_found'], 404);
        }
        if ($request->method() === 'PATCH') {
            if (in_array($records[$id]['type'], $failTypes, true)) {
                return Http::response(['id' => 'server_error'], 500);
            }
            $records[$id] = [...$records[$id], ...$request->data()];
            $state['records'] = $records;
        }
        if ($request->method() === 'DELETE') {
            unset($records[$id]);
            $state['records'] = $records;

            return Http::response(null, 204);
        }

        return Http::response(['domain_record' => $records[$id]]);
    });

    return $state;
}

/** The provider record id of the A record `app.<zone>` -> $content in fakeDnsProviderAppRecord(). */
function dnsProviderAppRecordId(string $provider, string $content): string
{
    return $provider === 'hetzner' ? "app/A/{$content}" : '1001';
}

/**
 * Fakes the provider with one A record `app.<zone>` -> $content. Its ownership comment is $comment: the value comment
 * at Hetzner, or a TXT mark bound to $markedRecordId (default: the record) at DigitalOcean.
 */
function fakeDnsProviderAppRecord(string $provider, string $content, ?string $comment, ?string $markedRecordId = null): ArrayObject
{
    return match ($provider) {
        'hetzner' => fakeHetznerDns([['name' => 'app', 'type' => 'A', 'ttl' => 3600, 'records' => [['value' => $content, 'comment' => $comment]]]]),
        'digitalocean' => fakeDigitalOceanDns(array_values(array_filter([
            ['id' => 1001, 'type' => 'A', 'name' => 'app', 'data' => $content, 'ttl' => 300],
            $comment === null ? null : ['id' => 1002, 'type' => 'TXT', 'name' => '_coolify-a-app', 'data' => $comment.' id='.($markedRecordId ?? '1001'), 'ttl' => 300],
        ]))),
    };
}

/** The ownership mark of `app.<zone>` as the provider stores it: the value comment (Hetzner) or the TXT data (DigitalOcean). */
function dnsProviderAppOwnershipMark(string $provider, ArrayObject $state): ?string
{
    return match ($provider) {
        'hetzner' => $state['rrsets']['app/A']['records'][0]['comment'] ?? null,
        'digitalocean' => collect($state['records'])->firstWhere('name', '_coolify-a-app')['data'] ?? null,
    };
}

function sentDnsProviderWrites(): int
{
    return Http::recorded(fn (Request $request) => $request->method() !== 'GET'
        && preg_match('#^https://api\.(hetzner\.cloud|digitalocean\.com)/#', $request->url()) === 1)->count();
}
