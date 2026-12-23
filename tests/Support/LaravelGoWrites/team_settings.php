<?php

use App\Models\InstanceSettings;
use App\Models\User;
use Tests\Support\LaravelGoWrites\Support\Calls;

return [
    'fixtures' => function (object $f): void {
        $member = User::factory()->create(['name' => 'Root member', 'email' => 'root-member@example.com']);
        $member->teams()->attach($f->root, ['role' => 'member']);
        $f->tokens['rootMember'] = $member->createToken('rootMember', ['root'], teamId: 0)->plainTextToken;
        $f->tokens['instanceRead'] = $f->instanceAdmin->createToken('instanceRead', ['read', 'write'], teamId: 0)->plainTextToken;
        $f->tokens['instanceWrite'] = $f->instanceAdmin->createToken('instanceWrite', ['write:sensitive'], teamId: 0)->plainTextToken;
    },
    'run' => function (object $f, Calls $call): void {
        // Team
        $team = '/api/v1/team';
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403] as $role => $status) {
            $call('PATCH', $team, ['scan_images_on_new_servers' => true], $status, $role);
        }
        foreach ([[], null, ['name' => 'x'], ['scan_images_on_new_servers' => 'maybe'], ['scan_images_on_new_servers' => null], ['is_build_server_fallback_enabled' => [], 'scan_images_on_new_servers' => 2], ['scan_images_on_new_servers' => true, 'is_mcp_server_enabled' => false, 'id' => 0]] as $body) {
            $call('PATCH', $team, $body, 422);
        }
        $call('PATCH', $team, ['scan_images_on_new_servers' => true]);
        $call('PATCH', $team, ['scan_images_on_new_servers' => true]);
        $call('PATCH', $team, ['scan_images_on_new_servers' => '0', 'is_build_server_fallback_enabled' => 0], 200, 'write');
        $call('PATCH', "$team?is_build_server_fallback_enabled=1", null, 200, 'foreign');

        // Instance email settings
        $email = '/api/v1/settings/email';
        $smtp = ['smtp_enabled' => true, 'smtp_host' => 'mail.internal', 'smtp_password' => 's3cret'];
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'root' => 403, 'member' => 403, 'scoped' => 403, 'rootMember' => 403, 'instanceRead' => 403] as $role => $status) {
            $call('PATCH', $email, $smtp, $status, $role);
        }
        $all = [
            'smtp_enabled' => true, 'smtp_from_address' => 'from@example.com', 'smtp_from_name' => ' Größe ',
            'notification_from_address' => 'n@example.com', 'notification_from_name' => 'N', 'smtp_host' => '127.0.0.1',
            'smtp_port' => '587', 'smtp_encryption' => 'starttls', 'smtp_username' => 'user', 'smtp_password' => 'pass "word"',
            'smtp_timeout' => 0, 'smtp_ehlo_domain' => 'Mail.example.com', 'resend_enabled' => false, 'resend_api_key' => 're_1',
            'resend_from_address' => 'r@example.com', 'resend_from_name' => 'R',
        ];
        $call('PATCH', $email, $smtp, 200, 'instance');
        $call('PATCH', $email, $all, 200, 'instance');
        $call('PATCH', $email, $all, 200, 'instance');
        $call('PATCH', $email, ['smtp_host' => null, 'smtp_port' => null, 'smtp_from_name' => ''], 200, 'instanceWrite');
        $call('PATCH', $email, ['smtp_recipients' => 'a@b.c', 'is_api_enabled' => false], 200, 'instance');
        $call('PATCH', $email, [], 200, 'instance');
        $call('PATCH', "$email?smtp_port=1", null, 200, 'instance');
        $call('PATCH', $email, array_map(fn () => [], $all), 422, 'instance');
        $call('PATCH', $email, array_map(fn () => null, $all), 422, 'instance');
        $call('PATCH', $email, array_map(fn () => 5, $all), 422, 'instance');
        foreach (['-a.com', 'a-.com', '.a', 'a.', 'a..b', 'a b', 'a_b', str_repeat('a', 64).'.com', str_repeat('a.', 127).'a', 'größe.de', "a\nb", '0', 'a.123'] as $host) {
            $valid = in_array($host, ['0', 'a.123', str_repeat('a.', 127).'a'], true);
            $call('PATCH', $email, ['smtp_ehlo_domain' => $host], strlen($host) <= 253 && $valid ? 200 : 422, 'instance');
        }
        $call('PATCH', $email, ['smtp_port' => 65536, 'smtp_timeout' => -1, 'smtp_encryption' => 'ssl', 'smtp_from_address' => 'a'], 422, 'instance');

        // Switches
        foreach (['/api/v1/mcp/enable', '/api/v1/mcp/disable', '/api/v1/disable'] as $path) {
            foreach (['anonymous' => 401, 'read' => 403, 'root' => 403, 'write' => 403, 'member' => 403, 'rootMember' => 403, 'scoped' => 403] as $role => $status) {
                $call('POST', $path, null, $status, $role);
            }
        }
        $call('POST', '/api/v1/mcp/enable', null, 200, 'instance');
        $call('POST', '/api/v1/mcp/enable', null, 200, 'instance');
        $call('POST', '/api/v1/mcp/disable', null, 200, 'instanceRead');
        InstanceSettings::query()->find(0)->update(['allowed_ips' => '192.0.2.1']);
        $call('POST', '/api/v1/disable', null, 401, 'anonymous');
        $call('POST', '/api/v1/disable', null, 403, 'root');
        $call('POST', '/api/v1/mcp/enable', null, 403, 'instance');
        $call('POST', '/api/v1/disable', null, 403, 'instance');
        InstanceSettings::query()->find(0)->update(['allowed_ips' => null]);
        $call('GET', '/api/v1/disable', null, 405, 'instance');
        $call('POST', '/api/v1/disable', null, 200, 'instance');
        $call('PATCH', $team, ['scan_images_on_new_servers' => true], 403);
        // The switches work while the API is off.
        $call('POST', '/api/v1/mcp/enable', null, 200, 'instance');
    },
];
