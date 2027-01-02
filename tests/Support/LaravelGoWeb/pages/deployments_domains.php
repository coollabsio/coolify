<?php

use App\Models\Application;
use App\Models\Service;
use Illuminate\Support\Facades\DB;

const WEB_DOMAINS = WEB_APP.'/domains';
const WEB_PARTS_FILE = "services:\n  web:\n    image: grafana/grafana:11\n    environment:\n      - SERVICE_FQDN_WEB_3000\n  db:\n    image: postgres:16\n";

/** @param  array<string, string>  $statuses */
function webDomainStatuses(array $statuses, string $part = ''): array
{
    return collect($statuses)->mapWithKeys(fn (string $status, string $url): array => [webKeyOf($url, $part) => ['status' => $status, 'message' => "Is $status <b>", 'check_id' => $status === 'checking' ? 'check-1' : null]])->all();
}

function webDomainApp(array $values = [], array $settings = []): Application
{
    webServersWork(['ip' => '93.184.216.34']);

    return webApp($values + ['fqdn' => 'https://a.example.com,http://b.example.com/x', 'ports_exposes' => '3000', 'redirect' => 'both', 'custom_labels' => base64_encode('traefik.enable=true'),
        'domain_port_overrides' => ['http://b.example.com/x' => 4000], 'domain_dns_statuses' => webDomainStatuses(['https://a.example.com' => 'ok', 'http://b.example.com/x' => 'checking'])], $settings);
}

function webComposeApp(array $values = []): array
{
    return $values + ['build_pack' => 'dockercompose', 'docker_compose_raw' => WEB_PREVIEW_FILE, 'docker_compose' => WEB_PREVIEW_FILE, 'fqdn' => null, 'domain_port_overrides' => null, 'domain_dns_statuses' => webDomainStatuses(['https://web.example.com' => 'failed'], 'web'),
        'docker_compose_domains' => json_encode(['web' => ['domain' => 'https://web.example.com,https://two.example.com', 'redirect' => 'www'], 'api_v2' => ['domain' => 'https://api.example.com:8080']])];
}

function webDomainService(array $part = []): Service
{
    webServersWork(['ip' => '93.184.216.34']);
    $service = webStack(['docker_compose_raw' => WEB_PARTS_FILE, 'docker_compose' => WEB_PARTS_FILE], $part + ['id' => 700, 'fqdn' => 'https://a.example.com:3000,http://b.example.com:3000/x',
        'domain_dns_statuses' => webDomainStatuses(['https://a.example.com:3000' => 'ok', 'http://b.example.com:3000/x' => 'checking'], '700')]);
    webServiceVariable($service, 'SERVICE_FQDN_WEB_3000', 'a.example.com');

    return $service;
}

/** A Cloudflare token of the team with the zone example.com. */
function webDnsZone(): void
{
    $team = webApp()->team()->id;
    DB::table('integration_tokens')->insert(['id' => 800, 'uuid' => 'dns-token', 'team_id' => $team, 'provider' => 'cloudflare', 'name' => 'Edge <b>', 'token' => encrypt('dns-secret', false), 'capabilities' => '["dns"]', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
    DB::table('dns_provider_zones')->insert(['id' => 810, 'uuid' => 'dns-zone', 'integration_token_id' => 800, 'provider_zone_id' => 'zone-1', 'name' => 'example.com', 'account_id' => 'acc', 'account_name' => 'Shop', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
}

function webDnsRecord(string $id = 'record-1', string $name = 'a.example.com', string $content = '192.0.2.9'): array
{
    return ['id' => $id, 'type' => 'A', 'name' => $name, 'content' => $content, 'ttl' => 1, 'proxied' => false, 'comment' => null];
}

function webCloudflare(array $records = [], array $first = []): array
{
    return [...$first, ...optionalReplies([
        ['match' => 'GET https://api.cloudflare.com/client/v4/zones/zone-1/dns_records/', 'body' => ['success' => true, 'result' => $records[0] ?? null]],
        ['match' => 'GET https://api.cloudflare.com', 'body' => ['success' => true, 'result' => $records]],
        ['match' => 'POST https://api.cloudflare.com', 'body' => ['success' => true, 'result' => webDnsRecord('record-new', 'a.example.com', '93.184.216.34')]],
        ['match' => 'PATCH https://api.cloudflare.com', 'body' => ['success' => true, 'result' => webDnsRecord('record-1', 'a.example.com', '93.184.216.34')]],
        ['match' => 'DELETE https://api.cloudflare.com', 'body' => ['success' => true, 'result' => ['id' => 'record-1']]],
    ])];
}

function webDomainParts(string $host, string $port = '', string $scheme = 'https', string $path = ''): array
{
    return ['parts' => compact('scheme', 'host', 'port', 'path'), 'partsChanged' => true];
}

function webDomainRow(string $key, string $redirect = 'both', string $indexing = 'index'): array
{
    return ['domainKey' => $key, 'indexing' => $indexing, 'redirect' => $redirect, 'originalRedirect' => 'both'];
}

describe('domains section', function () {
    it('has the same props for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            webDomainApp();
            webDomainService();
            webDnsZone();
            $browser->login($user);
            $browser->visit(WEB_DOMAINS);
            $browser->visit(WEB_SERVICE.'/domains');
        });
    })->with(WEB_ACCESS);

    it('has the same props for each application', function (array $app, array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($app, $settings) {
            webDomainApp($app, $settings);
            $browser->login();
            $browser->visit(WEB_DOMAINS);
        });
    })->with(fn () => [
        'Compose' => [webComposeApp()], 'Compose that is not valid' => [webComposeApp(['docker_compose_raw' => "services: [\n"])], 'Compose without a file' => [webComposeApp(['docker_compose_raw' => null])], 'Compose without domains' => [webComposeApp(['docker_compose_domains' => null])],
        'without a domain' => [['fqdn' => null]], 'ports in the domains' => [['fqdn' => 'https://a.example.com:3000,https://A.example.com:99/b,http://10.0.0.1.sslip.io', 'ports_exposes' => '3000,8080', 'ports_mappings' => '80:3000']], 'basic auth' => [['is_http_basic_auth_enabled' => true]],
        'writable labels' => [[], ['is_container_label_readonly_enabled' => false]], 'other settings' => [['redirect' => 'www', 'noindex_domains' => ['https://a.example.com']], ['is_force_https_enabled' => false, 'is_permanent_redirect_enabled' => true]], 'static' => [['build_pack' => 'static', 'ports_exposes' => null], ['is_static' => true]],
    ]);

    it('has the same props for each service', function (array $part, ?string $file = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($part, $file) {
            $service = webDomainService($part);
            if ($file !== null) {
                $service->forceFill(['docker_compose_raw' => $file, 'docker_compose' => $file])->saveQuietly();
            }
            $browser->login();
            $browser->visit(WEB_SERVICE.'/domains');
        });
    })->with([
        'without a domain' => [['fqdn' => null]], 'another direction' => [['redirect' => 'non-www', 'is_force_https_enabled' => false, 'is_permanent_redirect_enabled' => true]], 'no longer proxied' => [['exclude_from_status' => true]],
        'MinIO' => [['image' => 'minio/minio', 'fqdn' => 'https://s3.example.com:9000,https://console.example.com:9001'], "services:\n  web:\n    image: minio/minio\n    environment:\n      - MINIO_SERVER_URL=\$MINIO_SERVER_URL\n      - MINIO_BROWSER_REDIRECT_URL=\$MINIO_BROWSER_REDIRECT_URL\n"],
        'basic auth' => [[], "services:\n  web:\n    image: nginx\n    labels:\n      - traefik.http.middlewares.auth.basicauth.users=a:b\n"],
    ]);

    it('changes the domains of an application', function (string $user, string $action, array $form, array $app = [], array $settings = [], ?string $other = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $action, $form, $app, $settings, $other) {
            webDomainApp($app, $settings);
            if ($other !== null) {
                webOtherApp(['fqdn' => $other]);
            }
            $browser->random(['checkId', 'check_id', 'generatedHost', 'host'], false)->login($user);
            $browser->post(WEB_DOMAINS."/$action", $form, WEB_JSON);
        });
    })->with(function () {
        [$a, $b, $web] = [webKeyOf('https://a.example.com'), webKeyOf('http://b.example.com/x'), webKeyOf('https://web.example.com', 'web')];
        $missing = str_repeat('0', 64);
        $labels = ['is_container_label_readonly_enabled' => false];

        return [
            'add' => ['owner', 'add', webDomainParts('New.example.com', '3000')], 'add nothing' => ['owner', 'add', []], 'add wrong fields' => ['owner', 'add', ['parts' => ['scheme' => str_repeat('a', 17), 'host' => [], 'port' => 5], 'partsChanged' => 'x', 'force' => 'x', 'service' => str_repeat('a', 256)]],
            'add as member' => ['member', 'add', webDomainParts('new.example.com')], 'add as granted' => ['granted', 'add', webDomainParts('new.example.com')], 'add as another team' => ['undecided', 'add', webDomainParts('new.example.com')], 'add as guest' => ['guarded', 'add', webDomainParts('new.example.com')],
            'add a bad host' => ['owner', 'add', webDomainParts('a b')], 'add a bad port' => ['owner', 'add', webDomainParts('new.example.com', '70000')], 'add a bad scheme' => ['owner', 'add', webDomainParts('new.example.com', '', 'ftp')], 'add a URL as the host' => ['owner', 'add', webDomainParts('https://new.example.com:3000/path')],
            'add twice' => ['owner', 'add', webDomainParts('a.example.com')], 'add another port' => ['owner', 'add', webDomainParts('new.example.com', '99')], 'add another port anyway' => ['owner', 'add', ['forcePort' => true] + webDomainParts('new.example.com', '99', 'http', '/p')], 'add sslip' => ['owner', 'add', webDomainParts('x.10.0.0.1.sslip.io')],
            'add a used domain' => ['owner', 'add', webDomainParts('used.example.com'), [], [], 'https://used.example.com'], 'add a used domain anyway' => ['owner', 'add', ['force' => true] + webDomainParts('used.example.com'), [], [], 'https://used.example.com'], 'add with writable labels' => ['owner', 'add', webDomainParts('new.example.com'), [], $labels],
            'add to a service' => ['owner', 'add', ['service' => 'api_v2'] + webDomainParts('new.example.com', '8080'), webComposeApp()], 'add to a missing service' => ['owner', 'add', ['service' => 'gone'] + webDomainParts('new.example.com'), webComposeApp()], 'add to no service' => ['owner', 'add', webDomainParts('new.example.com'), webComposeApp()],
            'generate' => ['owner', 'generate', []], 'generate for a service' => ['owner', 'generate', ['service' => 'web'], webComposeApp()], 'generate for no service' => ['owner', 'generate', [], webComposeApp()], 'generate as member' => ['member', 'generate', []], 'generate without a domain' => ['owner', 'generate', [], ['fqdn' => null]],
            'update' => ['owner', 'update', webDomainRow($a) + webDomainParts('c.example.com')], 'update nothing' => ['owner', 'update', []], 'update without a change' => ['owner', 'update', webDomainRow($a)], 'update the redirect' => ['owner', 'update', webDomainRow($a, 'www')], 'update a bad redirect' => ['owner', 'update', webDomainRow($a, 'other')],
            'hide' => ['owner', 'update', webDomainRow($a, 'both', 'noindex')], 'show' => ['owner', 'update', webDomainRow($a, 'both', 'index'), ['noindex_domains' => ['https://a.example.com']]], 'bad indexing' => ['owner', 'update', webDomainRow($a, 'both', 'x')], 'hide with writable labels' => ['owner', 'update', webDomainRow($a, 'both', 'noindex'), [], $labels],
            'update a missing row' => ['owner', 'update', webDomainRow($missing) + webDomainParts('c.example.com')], 'update to a used domain' => ['owner', 'update', webDomainRow($a) + webDomainParts('used.example.com'), [], [], 'https://used.example.com'], 'update to another row' => ['owner', 'update', webDomainRow($a) + webDomainParts('b.example.com', '', 'http', '/x')],
            'remove the port' => ['owner', 'update', webDomainRow($b) + webDomainParts('b.example.com', '', 'http', '/x')], 'update the port' => ['owner', 'update', webDomainRow($b) + webDomainParts('b.example.com', '99', 'http', '/x')], 'update the port anyway' => ['owner', 'update', ['forcePort' => true] + webDomainRow($b) + webDomainParts('b.example.com', '99', 'http', '/x')],
            'update after a new host' => ['owner', 'update', ['wasRegenerated' => true, 'generatedHost' => 'c.example.com'] + webDomainRow($a) + webDomainParts('c.example.com')], 'update as member' => ['member', 'update', webDomainRow($a)], 'update a service' => ['owner', 'update', webDomainRow($web, 'non-www') + webDomainParts('z.example.com'), webComposeApp()],
            'regenerate' => ['owner', 'regenerate', ['domainKey' => $a, 'host' => 'www.a.example.com']], 'regenerate nothing' => ['owner', 'regenerate', []], 'regenerate a missing row' => ['owner', 'regenerate', ['domainKey' => $missing]], 'regenerate for a service' => ['owner', 'regenerate', ['domainKey' => $web, 'host' => 'web.example.com'], webComposeApp()], 'regenerate as member' => ['member', 'regenerate', ['domainKey' => $a]],
            'remove' => ['owner', 'remove', ['domainKey' => $a]], 'remove with its DNS record' => ['owner', 'remove', ['domainKey' => $a, 'selectedActions' => ['deleteManagedDns']]], 'remove a missing row' => ['owner', 'remove', ['domainKey' => $missing]], 'remove nothing' => ['owner', 'remove', ['selectedActions' => 'x']], 'remove as member' => ['member', 'remove', ['domainKey' => $a]],
            'remove with writable labels' => ['owner', 'remove', ['domainKey' => $a], [], $labels], 'remove from a service' => ['owner', 'remove', ['domainKey' => $web], webComposeApp()], 'remove the last' => ['owner', 'remove', ['domainKey' => $a], ['fqdn' => 'https://a.example.com', 'domain_port_overrides' => null]],
            'check' => ['owner', 'check-dns', ['domainKey' => $a]], 'check all' => ['owner', 'check-dns', []], 'check a missing row' => ['owner', 'check-dns', ['domainKey' => $missing]], 'check as member' => ['member', 'check-dns', []], 'check without a domain' => ['owner', 'check-dns', [], ['fqdn' => null]], 'check sslip' => ['owner', 'check-dns', [], ['fqdn' => 'http://x.93.184.216.34.sslip.io']],
            'http' => ['owner', 'setting', ['setting' => 'isForceHttpsEnabled', 'enabled' => false]], 'permanent' => ['owner', 'setting', ['setting' => 'isPermanentRedirectEnabled', 'enabled' => true]], 'the same setting' => ['owner', 'setting', ['setting' => 'isForceHttpsEnabled', 'enabled' => true]], 'another setting' => ['owner', 'setting', ['setting' => 'x', 'enabled' => 'y']],
            'no setting' => ['owner', 'setting', []], 'setting as member' => ['member', 'setting', ['setting' => 'isForceHttpsEnabled', 'enabled' => false]], 'setting with writable labels' => ['owner', 'setting', ['setting' => 'isForceHttpsEnabled', 'enabled' => false], [], $labels],
        ];
    });

    it('changes the domains of a service', function (string $user, string $action, array $form, array $part = [], ?string $other = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $action, $form, $part, $other) {
            webDomainService($part);
            if ($other !== null) {
                webOtherApp(['fqdn' => $other]);
            }
            $browser->random(['checkId', 'check_id', 'generatedHost', 'host'], false)->login($user);
            $browser->post(WEB_SERVICE."/domains/$action", $form, WEB_JSON);
        });
    })->with(function () {
        [$a, $b] = [webKeyOf('https://a.example.com:3000', '700'), webKeyOf('http://b.example.com:3000/x', '700')];
        $missing = str_repeat('0', 64);
        $to = ['serviceApplicationId' => 700];

        return [
            'add' => ['owner', 'add', $to + webDomainParts('New.example.com', '3000')], 'add nothing' => ['owner', 'add', []], 'add without a part' => ['owner', 'add', webDomainParts('new.example.com')], 'add to a missing part' => ['owner', 'add', ['serviceApplicationId' => 1] + webDomainParts('new.example.com')], 'add as member' => ['member', 'add', $to + webDomainParts('new.example.com')],
            'add as granted' => ['granted', 'add', $to + webDomainParts('new.example.com')], 'add a bad host' => ['owner', 'add', $to + webDomainParts('a b')], 'add without the port' => ['owner', 'add', $to + webDomainParts('new.example.com')], 'add without the port anyway' => ['owner', 'add', ['forcePort' => true] + $to + webDomainParts('new.example.com')],
            'add another port' => ['owner', 'add', $to + webDomainParts('new.example.com', '99')], 'add another endpoint' => ['owner', 'add', ['endpoint' => 'x'] + $to + webDomainParts('new.example.com', '3000')], 'add twice' => ['owner', 'add', $to + webDomainParts('a.example.com', '3000')],
            'add a used domain' => ['owner', 'add', $to + webDomainParts('used.example.com', '3000'), [], 'https://used.example.com'], 'add a used domain anyway' => ['owner', 'add', ['force' => true] + $to + webDomainParts('used.example.com', '3000'), [], 'https://used.example.com'], 'add the first' => ['owner', 'add', $to + webDomainParts('new.example.com', '3000'), ['fqdn' => null, 'domain_dns_statuses' => null]],
            'generate' => ['owner', 'generate', $to], 'generate without a part' => ['owner', 'generate', []], 'generate for a missing part' => ['owner', 'generate', ['serviceApplicationId' => 1]], 'generate as member' => ['member', 'generate', $to],
            'update' => ['owner', 'update', webDomainRow($a) + webDomainParts('c.example.com', '3000')], 'update nothing' => ['owner', 'update', []], 'update without a change' => ['owner', 'update', webDomainRow($a)], 'update the redirect' => ['owner', 'update', webDomainRow($a, 'www')], 'update a bad redirect' => ['owner', 'update', webDomainRow($a, 'other')], 'hide' => ['owner', 'update', webDomainRow($a, 'both', 'noindex')],
            'update a missing row' => ['owner', 'update', webDomainRow($missing) + webDomainParts('c.example.com')], 'remove the port' => ['owner', 'update', webDomainRow($b) + webDomainParts('b.example.com', '', 'http', '/x')], 'remove the port anyway' => ['owner', 'update', ['forcePort' => true] + webDomainRow($b) + webDomainParts('b.example.com', '', 'http', '/x')],
            'update to a used domain' => ['owner', 'update', webDomainRow($a) + webDomainParts('used.example.com', '3000'), [], 'https://used.example.com'], 'update as member' => ['member', 'update', webDomainRow($a)],
            'regenerate' => ['owner', 'regenerate', ['domainKey' => $a, 'host' => 'a.example.com']], 'regenerate a missing row' => ['owner', 'regenerate', ['domainKey' => $missing]],
            'remove' => ['owner', 'remove', ['domainKey' => $a]], 'remove a missing row' => ['owner', 'remove', ['domainKey' => $missing]], 'remove nothing' => ['owner', 'remove', []], 'remove as member' => ['member', 'remove', ['domainKey' => $a]], 'remove the last' => ['owner', 'remove', ['domainKey' => webKeyOf('https://a.example.com:3000', '700')], ['fqdn' => 'https://a.example.com:3000']],
            'check' => ['owner', 'check-dns', ['domainKey' => $a]], 'check all' => ['owner', 'check-dns', []], 'check a missing row' => ['owner', 'check-dns', ['domainKey' => $missing]], 'check as member' => ['member', 'check-dns', []],
            'http' => ['owner', 'setting', $to + ['setting' => 'forceHttpsRedirects', 'enabled' => false]], 'permanent' => ['owner', 'setting', $to + ['setting' => 'permanentRedirects', 'enabled' => true]], 'setting of a missing part' => ['owner', 'setting', ['serviceApplicationId' => 1, 'setting' => 'permanentRedirects', 'enabled' => true]], 'no setting' => ['owner', 'setting', []], 'setting as member' => ['member', 'setting', $to + ['setting' => 'permanentRedirects', 'enabled' => true]],
        ];
    });

    it('polls the DNS checks', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            webDomainApp();
            webDomainService(['domain_dns_statuses' => webDomainStatuses(['https://a.example.com:3000' => 'failed', 'http://b.example.com:3000/x' => 'not_configured'], '700')]);
            $browser->login($user);
            $browser->post('/resources/domains/application/app-shop/poll', ['checking' => [webKeyOf('https://a.example.com'), webKeyOf('http://b.example.com/x')]], WEB_JSON);
            $browser->post('/resources/domains/service/service-shop/poll', ['checking' => [webKeyOf('https://a.example.com:3000', '700'), webKeyOf('http://b.example.com:3000/x', '700'), 'gone']], WEB_JSON);
            $browser->post('/resources/domains/application/missing/poll', ['checking' => 'x'], WEB_JSON);
            $browser->post('/resources/domains/application/missing/poll', [], WEB_JSON);
        });
    })->with(WEB_ACCESS);
});

describe('domains and DNS providers', function () {
    it('lists the zones', function (string $user, ?string $ip = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $ip) {
            webDomainApp();
            webDomainService();
            webDnsZone();
            if ($ip !== null) {
                DB::table('servers')->update(['ip' => $ip]);
            }
            $browser->login($user);
            $browser->post(WEB_DOMAINS.'/dns/proposals', [], WEB_JSON);
            $browser->post(WEB_SERVICE.'/domains/dns/proposals', [], WEB_JSON);
            $browser->post(WEB_DOMAINS.'/cloudflare/open', ['candidates' => ['https://New.example.com:80/x', null]], WEB_JSON);
            $browser->post(WEB_DOMAINS.'/cloudflare/apply', [], WEB_JSON);
            $browser->post(WEB_DOMAINS.'/cloudflare/open', ['candidates' => ['a', 'b', 'c']], WEB_JSON);
        });
    })->with(['owner' => ['owner'], 'member' => ['member'], 'granted' => ['granted'], 'private address' => ['owner', '10.0.0.4'], 'IPv6' => ['owner', '2606:4700::1111'], 'another team' => ['undecided']]);

    it('creates a record', function (string $user, array $form, array $records = [], array $first = [], string $section = WEB_DOMAINS, ?string $ip = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form, $records, $first, $section, $ip) {
            webDomainApp();
            webDomainService();
            webDnsZone();
            if ($ip !== null) {
                DB::table('servers')->update(['ip' => $ip]);
            }
            $browser->outside([], webCloudflare($records, $first))->random(['uuid', 'comment'], false)->login($user);
            $browser->post("$section/dns/create", $form, WEB_JSON);
        });
    })->with(function () {
        $form = ['hostname' => 'A.example.com', 'zoneId' => 810];

        return [
            'new' => ['owner', $form], 'with an address' => ['owner', ['content' => '93.184.216.34'] + $form], 'another address' => ['owner', ['content' => '1.1.1.1'] + $form], 'nothing' => ['owner', []], 'member' => ['member', $form], 'granted' => ['granted', $form], 'granted and used' => ['granted', $form, [webDnsRecord()]],
            'another host' => ['owner', ['hostname' => 'gone.example.com'] + $form], 'a missing zone' => ['owner', ['zoneId' => 1] + $form], 'exists' => ['owner', $form, [webDnsRecord(content: '93.184.216.34')]], 'private address' => ['owner', $form, [], [], WEB_DOMAINS, '10.0.0.4'],
            'refused' => ['owner', $form, [], [['match' => 'api.cloudflare.com', 'status' => 403, 'body' => ['success' => false, 'errors' => [['message' => 'No <b>access']]]]]], 'service' => ['owner', $form, [], [], WEB_SERVICE.'/domains'],
        ];
    });

    it('replaces a record after the conflict', function (string $user, string $current) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $current) {
            webDomainApp();
            webDnsZone();
            $form = ['hostname' => 'a.example.com', 'zoneId' => 810];
            $browser->outside([], webCloudflare([webDnsRecord()]))->random(['uuid', 'comment'], false)->login($user);
            $browser->post(WEB_DOMAINS.'/dns/replace', $form, WEB_JSON);
            $browser->post(WEB_DOMAINS.'/dns/create', $form, WEB_JSON);
            $browser->outside([], webCloudflare([webDnsRecord(content: $current)]));
            $browser->post(WEB_DOMAINS.'/dns/replace', $form, WEB_JSON);
            $browser->post(WEB_DOMAINS.'/dns/replace', $form, WEB_JSON);
            $browser->post(WEB_DOMAINS.'/dns/replace', [], WEB_JSON);
        });
    })->with(['owner' => ['owner', '192.0.2.9'], 'changed record' => ['owner', '192.0.2.10'], 'member' => ['member', '192.0.2.9'], 'granted' => ['granted', '192.0.2.9']]);

    it('shows the end of a configuration', function (string $user, array $event, bool $sealed = false) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $event, $sealed) {
            $app = webDomainApp();
            webDnsZone();
            if ($event !== []) {
                $event += ['teamId' => $app->team()->id, 'hostname' => 'A.example.com', 'resourceType' => $app->getMorphClass(), 'resourceId' => $app->id, 'successful' => true, 'credential' => 'Edge <b>', 'message' => 'Done <b>'];
            }
            $browser->login($user);
            $browser->post(WEB_DOMAINS.'/dns/finished', ['event' => $sealed ? ['payload' => encrypt(serialize($event), false)] : $event], WEB_JSON);
        });
    })->with([
        'success' => ['owner', ['message' => 'Added']], 'sealed' => ['owner', ['message' => 'Added'], true], 'nothing' => ['owner', []], 'not sealed' => ['owner', ['payload' => 'x']], 'failure' => ['owner', ['successful' => false]], 'member' => ['member', ['message' => 'Added']], 'another team' => ['owner', ['teamId' => 99]], 'another resource' => ['owner', ['resourceId' => 99]],
        'another host' => ['owner', ['hostname' => 'gone.example.com']], 'conflict' => ['owner', ['successful' => false, 'conflict' => ['zone_id' => 810, 'record_id' => 'record-1', 'current' => '192.0.2.9', 'proposed' => '93.184.216.34']], true], 'broken conflict' => ['owner', ['successful' => false, 'conflict' => ['zone_id' => 'x']]],
    ]);
});

/** An openssl command that answers with the certificates of the case. */
function webOpenssl(LaravelGoWebLab $lab, string $script): void
{
    file_put_contents("{$lab->world->directory}/openssl", "#!/bin/sh\necho \"\$@\" >> \"\$0.log\"\nnew() { echo 'CONNECTED(00000003)'; echo \"New, TLSv1.3, Cipher is \$1\"; }\nleaf() { printf -- '-----BEGIN CERTIFICATE-----\\n%s\\n-----END CERTIFICATE-----\\n' \"\$1\"; }\n$script\n");
    chmod("{$lab->world->directory}/openssl", 0755);
}

describe('vulnerabilities section', function () {
    it('has the same props for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            webStack();
            $browser->login($user);
            foreach ([WEB_APP, WEB_SERVICE, WEB_DATABASE] as $page) {
                $browser->visit("$page/vulnerabilities");
            }
        });
    })->with(WEB_ACCESS);

    it('shows the proxy', function (?string $detected, array $proxy) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($detected, $proxy) {
            DB::table('servers')->update(['detected_traefik_version' => $detected, 'proxy' => json_encode($proxy)]);
            $browser->login();
            $browser->visit(WEB_APP.'/vulnerabilities');
        });
    })->with(function () {
        $file = fn (string $image, string $service = 'traefik'): string => "services:\n  $service:\n    image: '$image'\n";
        $traefik = ['type' => 'TRAEFIK', 'status' => 'running'];

        return [
            'none' => [null, ['type' => 'NONE']], 'nothing' => [null, []], 'unknown version' => [null, $traefik], 'new' => ['3.6.2', $traefik], 'with a letter' => ['v3.4.1', $traefik], 'fixed' => ['3.4.2', $traefik], 'old' => ['2.11.25', $traefik], 'branch' => ['2.11', $traefik], 'older' => ['v2.10.1', $traefik], 'latest' => ['latest', $traefik],
            'from the file' => [null, $traefik + ['last_saved_proxy_configuration' => $file('traefik:v3.5')]], 'stopped' => [null, ['status' => 'exited'] + $traefik + ['last_saved_proxy_configuration' => $file('traefik:v3.5')]],
            'pending' => [null, $traefik + ['last_saved_proxy_configuration' => $file('traefik:v3.5'), 'last_saved_settings' => 'a', 'last_applied_settings' => 'b']], 'restart' => [null, $traefik + ['last_saved_proxy_configuration' => $file('traefik:v3.5'), 'certificates_restart_required' => true]],
            'Caddy' => [null, ['type' => 'CADDY']], 'new Caddy' => [null, ['type' => 'CADDY', 'last_saved_proxy_configuration' => $file('lucaslorentz/caddy-docker-proxy:2.10-alpine', 'caddy')]], 'old Caddy' => [null, ['type' => 'CADDY', 'last_saved_proxy_configuration' => $file('lucaslorentz/caddy-docker-proxy:2.9', 'caddy')]],
            'custom Caddy' => [null, ['type' => 'CADDY', 'last_saved_proxy_configuration' => $file('shop/caddy:1', 'caddy')]], 'broken Caddy' => [null, ['type' => 'CADDY', 'last_saved_proxy_configuration' => 'a: [']],
        ];
    });

    it('checks the domains', function (string $user, string $script, array $app = [], string $ip = '192.0.2.4') {
        $calls = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $script, $app, $ip) {
            webApp($app + ['fqdn' => 'https://a.example.com/x,http://b.example.com,https://c.example.com:444']);
            DB::table('servers')->update(['ip' => $ip]);
            webOpenssl($lab, $script);
            @unlink("{$lab->world->directory}/openssl.log");
            $browser->login($user);
            $browser->post(WEB_APP.'/vulnerabilities/post-quantum', [], WEB_JSON);
            $calls = is_file("{$lab->world->directory}/openssl.log") ? file("{$lab->world->directory}/openssl.log") : [];
            sort($calls);

            return $calls;
        });
        expect($calls === [])->toBe($user === 'undecided' || $app === ['fqdn' => null]);
    })->with(function () {
        $new = "case \"\$*\" in *TLSv1.1*|*kRSA*) new '(NONE)';; *) new TLS_AES_256; echo 'Negotiated TLS1.3 group: X25519MLKEM768'; echo '   a:PKEY: EC, (prime256v1); sigalg: x'; echo '   a:PKEY: RSA, 4096 (bit)'; leaf one;; esac";

        return [
            'post quantum' => ['owner', $new], 'member' => ['member', $new], 'granted' => ['granted', $new], 'another team' => ['undecided', $new], 'no domain' => ['owner', $new, ['fqdn' => null]], 'IPv6' => ['owner', $new, [], '2001:db8::1'],
            'refused' => ['owner', "echo 'Connecting to 192.0.2.4' >&2; exit 1"], 'no certificate' => ['owner', "new '(NONE)'"], 'default certificate' => ['owner', "new X; echo 'CN=TRAEFIK DEFAULT CERT'"],
            'old' => ['owner', "echo 'Connecting to 192.0.2.4' >&2; new X; echo 'Peer Temp Key: ECDH, secp384r1, 384 bits'; echo ' a:PKEY: RSA, 2048 (bit)'; case \"\$*\" in *TLSv1.1*) echo 'Protocol: TLSv1';; esac; leaf one"],
            'Cloudflare' => ['owner', "case \"\$*\" in *'-connect 192.0.2.4'*) new X; leaf two;; *) echo 'Connecting to 104.16.1.1' >&2; new X; echo ' a:PKEY: ED25519'; leaf one;; esac"],
            'another proxy' => ['owner', "case \"\$*\" in *'-connect 192.0.2.4'*) new X; leaf two;; *) echo 'Connecting to 198.51.100.7' >&2; new X; echo ' a:PKEY: EC, (secp384r1)'; leaf one;; esac"],
            'Compose' => ['owner', $new, ['build_pack' => 'dockercompose', 'docker_compose_domains' => json_encode(['web' => ['domain' => 'https://w.example.com, https://w.example.com/x'], 'api' => 'https://api.example.com'])]],
        ];
    });
});
