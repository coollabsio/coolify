<?php

use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\DnsProviderZone;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use Tests\Support\LaravelGoWrites\Support\Calls;

/*
 * Change the domains of a preview.
 */

return [
    'fixtures' => function (object $f): void {
        $compose = Application::withoutEvents(fn () => Application::factory()->create($f->location + ['uuid' => 'store-compose', 'name' => 'compose', 'build_pack' => 'dockercompose', 'fqdn' => null, 'compose_parsing_version' => '5',
            'docker_compose_raw' => "services:\n  web:\n    image: nginx\n  api:\n    build: .\n  db:\n    image: postgres:16\n"]));
        $f->application->update(['fqdn' => 'https://app.example.com']);
        foreach ([[$f->application, 1, 'https://1.example.com', null], [$f->application, 2, 'https://2.example.com/x,https://two.example.com', null],
            [$compose, 1, 'https://web1.example.com', ['web' => ['domain' => 'https://web1.example.com', 'redirect' => 'www'], 'api' => ['domain' => '', 'redirect' => 'odd']]],
            [$f->other->application, 1, 'https://foreign.example.com', null]] as [$application, $id, $fqdn, $domains]) {
            ApplicationPreview::forceCreate(['uuid' => "preview-$application->uuid-$id", 'application_id' => $application->id, 'pull_request_id' => $id, 'pull_request_html_url' => '', 'fqdn' => $fqdn, 'docker_compose_domains' => $domains ? json_encode($domains) : null]);
        }
    },
    'run' => function (object $f, Calls $call): void {
        $path = "/api/v1/applications/{$f->application->uuid}/previews/1";

        // Access
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
            $call('PATCH', $path, ['domains' => 'https://new.example.com'], $status, $role);
        }
        $call('PATCH', "/api/v1/applications/{$f->application->uuid}/previews/x", ['domains' => null], 422);
        $call('PATCH', "/api/v1/applications/{$f->application->uuid}/previews/9", ['domains' => null], 404);

        // Validation
        foreach ([null, ['domains' => 5], ['domains' => ['x']], ['domains' => 'nope'], ['domains' => 'ftp://a.example.com'], ['domains' => 'https://a.example.com;id'], ['domains' => 'https://a.example.com:99999'],
            ['domains' => 'https://a.example.com,https://A.example.com:80'], ['domains' => null, 'docker_compose_domains' => []], ['domains' => null, 'force_domain_override' => 'maybe']] as $body) {
            $call('PATCH', $path, $body, 422);
        }

        $token = IntegrationToken::forceCreate(['uuid' => 'store-cloudflare', 'team_id' => $f->team->id, 'provider' => 'cloudflare', 'name' => 'Cloudflare', 'token' => 'store-secret', 'capabilities' => ['dns']]);
        $zone = DnsProviderZone::forceCreate(['uuid' => 'store-zone', 'integration_token_id' => $token->id, 'provider_zone_id' => 'cf-zone', 'name' => 'example.com']);
        ManagedDnsRecord::forceCreate(['uuid' => 'store-record', 'team_id' => $f->team->id, 'integration_token_id' => $token->id, 'dns_provider_zone_id' => $zone->id, 'provider_record_id' => 'r', 'type' => 'A', 'name' => '1.example.com', 'content' => '192.0.2.1', 'owned' => true])->addReference(ApplicationPreview::firstWhere('fqdn', 'https://1.example.com'));

        // Domains
        foreach (['write', 'granted', 'scoped', 'scopedResource'] as $role) {
            $call('PATCH', $path, ['domains' => "https://$role.Example.com:3000/Path, http://b.$role.example.com"], 200, $role);
        }
        // The list of domains is unique in the whole instance.
        $call->mayLog('duplicate key value');
        $call('PATCH', $path, ['domains' => 'https://foreign.example.com'], 500);
        foreach (['https://app.example.com', 'https://2.example.com/x', 'https://c.example.com,https://two.example.com:9000', 'https://web1.example.com'] as $domains) {
            $call('PATCH', $path, ['domains' => $domains], 409);
            $call('PATCH', $path, ['domains' => $domains], $domains === 'https://web1.example.com' ? 500 : 409, 'scopedResource');
            $call('PATCH', $path, ['domains' => $domains, 'force_domain_override' => true], $domains === 'https://web1.example.com' ? 500 : 200);
        }
        $call('PATCH', $path, ['domains' => '']);
        $call('PATCH', $path, ['domains' => null, 'uuid' => 'other-application'], 404);

        // Compose
        $path = '/api/v1/applications/store-compose/previews/1';
        $call('PATCH', $path, ['docker_compose_domains' => []]);
        foreach ([null, ['docker_compose_domains' => 'x'], ['docker_compose_domains' => [], 'domains' => null], ['docker_compose_domains' => [5]], ['docker_compose_domains' => [['name' => 'web', 'port' => 1]]],
            ['docker_compose_domains' => [['domain' => 'https://a.example.com']]], ['docker_compose_domains' => [['name' => 'web'], ['name' => 'web']]], ['docker_compose_domains' => [['name' => 'web', 'redirect' => 'x']]],
            ['docker_compose_domains' => [['name' => 'web', 'domain' => 'nope']]], ['docker_compose_domains' => [['name' => 'db', 'domain' => 'https://a.example.com']]],
            ['docker_compose_domains' => [['name' => 'web', 'domain' => 'https://a.example.com'], ['name' => 'api', 'domain' => 'https://a.example.com:90']]]] as $body) {
            $call('PATCH', $path, $body, 422);
        }
        $call('PATCH', $path, ['docker_compose_domains' => [['name' => 'api', 'domain' => 'https://Api.example.com:3000,https://b.example.com', 'redirect' => 'both']]]);
        $call('PATCH', $path, ['docker_compose_domains' => [['name' => 'web', 'domain' => 'https://web.example.com'], ['name' => 'api', 'domain' => null]]]);
        $call('PATCH', $path, ['docker_compose_domains' => [['name' => 'api', 'redirect' => null]]]);
        $call('PATCH', $path, ['docker_compose_domains' => [['name' => 'web', 'domain' => 'https://app.example.com']]], 409);
        Application::where('uuid', 'store-compose')->update(['docker_compose_raw' => 'services: [']);
        $call('PATCH', $path, ['docker_compose_domains' => []], 422);
        Application::where('uuid', 'store-compose')->update(['docker_compose_raw' => 'volumes: {}']);
        $call('PATCH', $path, ['docker_compose_domains' => []], 422);
    },
];
