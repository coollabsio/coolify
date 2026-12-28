<?php

use App\Models\User;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWorkers;
use Tests\Support\LaravelGoWrites\Support\Calls;

/** The failed jobs of the instance: retry and delete. The workers: pause and continue. */
return [
    'runtimes' => ['go'],
    'fixtures' => function (object $f): void {
        $member = User::factory()->create();
        $member->teams()->attach($f->root, ['role' => 'member']);
        $f->tokens['rootMember'] = $member->createToken('root member', ['root'], teamId: 0)->plainTextToken;
        foreach (['read', 'write', 'delete'] as $ability) {
            $f->tokens["instance $ability"] = $f->instanceAdmin->createToken($ability, [$ability], teamId: 0)->plainTextToken;
        }
        $f->failed = LaravelGoWorkers::fail();
    },
    'run' => function (object $f, Calls $call): void {
        $path = '/api/v1/workers/failed-jobs';
        [$php, $go, $broken] = $f->failed;
        foreach ([['POST', "$path/$php/retry", ['instance delete' => 403]], ['DELETE', "$path/$php", ['instance write' => 403]]] as [$method, $url, $other]) {
            foreach (['anonymous' => 401, 'root' => 403, 'member' => 403, 'foreign' => 403, 'scoped' => 403, 'rootMember' => 403, 'instance read' => 403] + $other as $role => $status) {
                $call($method, $url, null, $status, $role);
            }
        }
        expect(DB::table('failed_jobs')->count())->toBe(3);

        $call('POST', "$path/$php/retry", null, 200, 'instance write');
        expect(DB::table('failed_jobs')->where('uuid', $php)->exists())->toBeFalse();
        $call('POST', "$path/$php/retry", null, 404, 'instance');
        $call('DELETE', "$path/$go", null, 200, 'instance delete');
        $call('DELETE', "$path/$go", null, 404, 'instance');
        $call('POST', "$path/missing/retry", null, 404, 'instance');
        expect(DB::table('failed_jobs')->pluck('uuid')->all())->toBe([$broken]);

        $audited = fn (): array => DB::table('audit_events')->where('event', 'like', 'api.%')->where('event', 'not like', 'api.auth.%')->orderBy('id')->pluck('event')->all();
        expect($audited())->toBe(['api.failed_job.retried', 'api.failed_job.deleted']);

        LaravelGoWorkers::clear();
        LaravelGoWorkers::fill();
        try {
            foreach (['pause', 'continue'] as $action) {
                foreach (['anonymous' => 401, 'root' => 403, 'member' => 403, 'foreign' => 403, 'scoped' => 403, 'rootMember' => 403, 'instance read' => 403] as $role => $status) {
                    $call('POST', "/api/v1/workers/node-b/$action", null, $status, $role);
                }
                $call('POST', "/api/v1/workers/missing/$action", null, 404, 'instance');
            }
            expect(LaravelGoWorkers::paused())->toBe([]);
            $call('POST', '/api/v1/workers/node-b/pause', null, 200, 'instance write');
            expect(LaravelGoWorkers::paused())->toBe(['node-b']);
            $call('POST', '/api/v1/workers/node-b/continue', null, 200, 'instance write');
            expect(LaravelGoWorkers::paused())->toBe([]);

            $path = '/api/v1/workers/node-b/slots';
            $body = ['pool' => 'deployments', 'slots' => 5];
            foreach (['anonymous' => 401, 'root' => 403, 'member' => 403, 'foreign' => 403, 'scoped' => 403, 'rootMember' => 403, 'instance read' => 403] as $role => $status) {
                $call('POST', $path, $body, $status, $role);
            }
            foreach ([['slots' => 5], ['pool' => 'deployments'], ['slots' => 0] + $body, ['slots' => 501] + $body, ['slots' => 'many'] + $body, ['slots' => 1.5] + $body, $body + ['host' => 'node-a']] as $invalid) {
                $call('POST', $path, $invalid, 422, 'instance');
            }
            $call('POST', $path, ['pool' => 'missing', 'slots' => 5], 404, 'instance');
            $call('POST', '/api/v1/workers/missing/slots', $body, 404, 'instance');
            expect(LaravelGoWorkers::slots())->toBe([]);
            $call('POST', $path, $body, 200, 'instance write');
            expect(LaravelGoWorkers::slots())->toBe(['deployments' => '5']);
            $call('POST', $path, ['slots' => null] + $body, 200, 'instance write');
            expect(LaravelGoWorkers::slots())->toBe([])
                ->and(array_slice($audited(), 2))->toBe(['api.worker.paused', 'api.worker.continued', 'api.worker.slots_changed', 'api.worker.slots_changed']);
        } finally {
            LaravelGoWorkers::clear();
        }
    },
];
