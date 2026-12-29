<?php

use App\Models\User;
use Tests\Support\LaravelGoWorkers;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Mcp;

/*
 * The MCP tool list_workers: only an instance admin with a token of the root team sees it.
 */
return [
    'runtimes' => ['go'],
    'fixtures' => function (object $f): void {
        Mcp::fixtures($f);
        $member = User::factory()->create();
        $member->teams()->attach($f->root, ['role' => 'member']);
        $f->tokens['rootMember'] = $member->createToken('root member', ['read'], teamId: 0)->plainTextToken;
        $f->tokens['instanceReader'] = $f->instanceAdmin->createToken('reader', ['read'], teamId: 0)->plainTextToken;
        $f->tokens['instanceWriter'] = $f->instanceAdmin->createToken('writer', ['write'], teamId: 0)->plainTextToken;
        $f->failed = LaravelGoWorkers::fail();
    },
    'run' => function (object $f, Calls $call): void {
        $mcp = new Mcp($call);
        $same = function (array $payload, array $expected): void {
            // The reply also has the status and suggestions of the tool.
            expect(array_intersect_key($payload['data'], $expected))->toEqual($expected);
        };
        $listed = fn (string $role): bool => in_array('list_workers', array_column($mcp->rpc('tools/list', ['per_page' => 1000], role: $role)['result']['tools'], 'name'), true);

        LaravelGoWorkers::clear();
        $same($mcp->ok('list_workers', ['action' => 'list'], 'instance'), LaravelGoWorkers::nothing());
        LaravelGoWorkers::fill();
        foreach (['instance', 'instanceReader'] as $role) {
            expect($listed($role))->toBeTrue();
            $same($mcp->ok('list_workers', ['action' => 'list'], $role), LaravelGoWorkers::expected());
        }
        foreach (['root', 'reader', 'memberReader', 'foreign', 'scoped', 'rootMember', 'instanceWriter'] as $role) {
            expect($listed($role))->toBeFalse();
            $mcp->rpc('tools/call', ['name' => 'list_workers', 'arguments' => ['action' => 'list']], 400, $role);
        }
        $mcp->error('list_workers', ['action' => 'other'], 'action must be one of', 'instance');
        $mcp->error('manage_workers', ['action' => 'pause', 'host' => 'missing'], 'Worker not found.', 'instance');
        $mcp->ok('manage_workers', ['action' => 'pause', 'host' => 'node-b'], 'instanceWriter');
        expect(LaravelGoWorkers::paused())->toBe(['node-b']);
        $mcp->ok('manage_workers', ['action' => 'continue', 'host' => 'node-b'], 'instanceWriter');
        expect(LaravelGoWorkers::paused())->toBe([]);
        $mcp->ok('manage_workers', ['action' => 'set_slots', 'host' => 'node-a', 'data' => ['pool' => 'default', 'slots' => 9]], 'instanceWriter');
        expect(LaravelGoWorkers::slots())->toBe(['default' => '9']);
        foreach (['instanceReader', 'rootMember', 'root'] as $role) {
            $mcp->rpc('tools/call', ['name' => 'manage_workers', 'arguments' => ['action' => 'pause', 'host' => 'node-b']], 400, $role);
        }
        LaravelGoWorkers::clear();

        // The failed jobs
        [$php, $go] = $f->failed;
        foreach (['rootMember', 'root', 'reader'] as $role) {
            $mcp->rpc('tools/call', ['name' => 'manage_failed_jobs', 'arguments' => ['action' => 'list']], 400, $role);
        }
        $same($mcp->ok('manage_failed_jobs', ['action' => 'list'], 'instanceReader'), ['failed_jobs' => LaravelGoWorkers::failed()]);
        $mcp->error('manage_failed_jobs', ['action' => 'retry', 'uuid' => $php], 'Missing required permissions: write', 'instanceReader');
        $mcp->ok('manage_failed_jobs', ['action' => 'retry', 'uuid' => $php], 'instance');
        $mcp->error('manage_failed_jobs', ['action' => 'retry', 'uuid' => $php], 'Failed job not found.', 'instance');
        $mcp->error('manage_failed_jobs', ['action' => 'delete', 'uuid' => $go], 'requires confirm=true', 'instance');
        $mcp->ok('manage_failed_jobs', ['action' => 'delete', 'uuid' => $go, 'confirm' => true], 'instance');
    },
];
