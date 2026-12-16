<?php

use App\Enums\ManagedDnsDeletionResult;
use App\Models\DnsProviderZone;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use App\Models\Team;
use App\Services\Dns\DnsRecordManager;
use App\Services\Dns\Providers\DnsRecordRestoredException;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Sleep;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('app.id', 'test-instance');
    InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(['id' => 0], ['id' => 0]));
    $this->team = Team::factory()->create();
    $this->dns = app(DnsRecordManager::class);
});

function dnsZoneOf(Team $team, string $provider, string $providerZoneId): DnsProviderZone
{
    $token = IntegrationToken::factory()->for($team)->create(['provider' => $provider, 'token' => 'secret']);

    return DnsProviderZone::factory()->for($token)->create(['provider_zone_id' => $providerZoneId, 'name' => 'example.com']);
}

function ownedDnsRecord(DnsProviderZone $zone, string $uuid, string $providerRecordId, string $type = 'A', string $content = '203.0.113.10'): ManagedDnsRecord
{
    return ManagedDnsRecord::query()->create([
        'uuid' => $uuid, 'team_id' => $zone->integrationToken->team_id, 'integration_token_id' => $zone->integration_token_id,
        'dns_provider_zone_id' => $zone->id, 'provider_record_id' => $providerRecordId,
        'type' => $type, 'name' => 'app.example.com', 'content' => $content, 'owned' => true,
    ]);
}

describe('Hetzner DNS', function () {
    beforeEach(function () {
        $this->zone = dnsZoneOf($this->team, 'hetzner', '1');
    });

    test('zone sync keeps the primary zones of every page', function () {
        fakeHetznerDns(zones: [
            [['id' => 1, 'name' => 'example.com', 'mode' => 'primary'], ['id' => 2, 'name' => 'mirror.com', 'mode' => 'secondary']],
            [['id' => 3, 'name' => 'Other.org', 'mode' => 'primary']],
        ]);

        expect($this->dns->syncZones($this->zone->integrationToken))->toBe(2)
            ->and($this->zone->integrationToken->dnsZones()->orderBy('name')->pluck('name', 'provider_zone_id')->all())
            ->toBe(['1' => 'example.com', '3' => 'other.org']);
    });

    test('a created record carries the ownership comment on its value and its deletion removes the record set', function () {
        $hetzner = fakeHetznerDns();

        $record = $this->dns->createRecord($this->zone, 'app.example.com', '203.0.113.10');

        expect($record->owned)->toBeTrue()
            ->and($record->provider_record_id)->toBe('app/A/203.0.113.10')
            ->and($hetzner['rrsets']['app/A']['records'])->toBe([['value' => '203.0.113.10', 'comment' => $record->ownershipComment()]]);

        expect($this->dns->deleteRecord($record))->toBe(ManagedDnsDeletionResult::Deleted)
            ->and($hetzner['rrsets'])->toBe([])
            ->and(ManagedDnsRecord::query()->count())->toBe(0);
    });

    test('deleting a record keeps the other values of its record set', function () {
        $record = ownedDnsRecord($this->zone, 'rec1', 'app/A/203.0.113.10');
        $handMade = ['value' => '198.51.100.7', 'comment' => 'hand made'];
        $hetzner = fakeHetznerDns([['name' => 'app', 'type' => 'A', 'ttl' => 600, 'records' => [
            $handMade, ['value' => '203.0.113.10', 'comment' => $record->ownershipComment()],
        ]]]);

        expect($this->dns->deleteRecord($record))->toBe(ManagedDnsDeletionResult::Deleted)
            ->and($hetzner['rrsets']['app/A']['records'])->toBe([$handMade]);
    });

    test('a record that was changed outside Coolify is not deleted', function () {
        $record = ownedDnsRecord($this->zone, 'rec1', 'app/A/203.0.113.10');
        $hetzner = fakeHetznerDns([['name' => 'app', 'type' => 'A', 'ttl' => 600, 'records' => [
            ['value' => '203.0.113.10', 'comment' => 'taken over by hand'],
        ]]]);

        expect($this->dns->deleteRecord($record))->toBe(ManagedDnsDeletionResult::ChangedExternally)
            ->and($hetzner['rrsets'])->toHaveKey('app/A');
    });

    test('a record changed to a CNAME keeps its comment and TTL', function () {
        $hetzner = fakeHetznerDns([['name' => 'app', 'type' => 'A', 'ttl' => 600, 'records' => [['value' => '198.51.100.7', 'comment' => 'hand made']]]]);

        $record = $this->dns->replaceRecord($this->zone, 'app/A/198.51.100.7', 'app.example.com', 'target.example.net');

        expect($record->provider_record_id)->toBe('app/CNAME/target.example.net')
            ->and($record->owned)->toBeFalse()
            ->and($hetzner['rrsets'])->toBe(['app/CNAME' => [
                'name' => 'app', 'type' => 'CNAME', 'ttl' => 600, 'records' => [['value' => 'target.example.net.', 'comment' => 'hand made']],
            ]]);
    });

    test('a failed type change restores the old value', function () {
        $old = ['name' => 'app', 'type' => 'A', 'ttl' => 600, 'records' => [['value' => '198.51.100.7', 'comment' => 'hand made']]];
        $hetzner = fakeHetznerDns([$old], failCreates: ['CNAME']);

        expect(fn () => $this->dns->replaceRecord($this->zone, 'app/A/198.51.100.7', 'app.example.com', 'target.example.net'))
            ->toThrow(RuntimeException::class, 'Hetzner could not replace the conflicting DNS record.');
        expect($hetzner['rrsets'])->toBe(['app/A' => $old]);
    });

    test('a failed Hetzner action stops the change with the error of Hetzner', function () {
        Sleep::fake();
        fakeHetznerDns(actionStatus: 'running', polledAction: ['id' => 7, 'status' => 'error', 'error' => ['message' => 'zone is locked']]);

        expect(fn () => $this->dns->createRecord($this->zone, 'app.example.com', '203.0.113.10'))
            ->toThrow(RuntimeException::class, 'Hetzner could not apply the DNS change: zone is locked.');
        expect(ManagedDnsRecord::query()->count())->toBe(0);
    });

    test('an adopted record gets the ownership comment of this instance', function () {
        $record = ownedDnsRecord($this->zone, 'rec1', 'app/A/203.0.113.10');
        $previous = 'managed-by: coolify other-instance/rec1';
        $hetzner = fakeHetznerDns([['name' => 'app', 'type' => 'A', 'ttl' => 600, 'records' => [['value' => '203.0.113.10', 'comment' => $previous]]]]);

        expect($this->dns->adoptRecord($record, $previous))->toBeTrue()
            ->and($hetzner['rrsets']['app/A']['records'])->toBe([['value' => '203.0.113.10', 'comment' => $record->ownershipComment()]]);
    });
});

describe('DigitalOcean DNS', function () {
    beforeEach(function () {
        $this->zone = dnsZoneOf($this->team, 'digitalocean', 'example.com');
    });

    test('zone sync follows the next page links', function () {
        fakeDigitalOceanDns(domainPages: [['example.com'], ['Other.org']]);

        expect($this->dns->syncZones($this->zone->integrationToken))->toBe(2)
            ->and($this->zone->integrationToken->dnsZones()->orderBy('name')->pluck('name')->all())->toBe(['example.com', 'other.org']);
    });

    test('a created record gets an ownership TXT record and its deletion removes both', function () {
        $digitalOcean = fakeDigitalOceanDns();

        $record = $this->dns->createRecord($this->zone, 'app.example.com', '203.0.113.10');

        expect($record->owned)->toBeTrue()
            ->and($record->provider_record_id)->toBe('100')
            ->and(array_values($digitalOcean['records']))->toBe([
                ['type' => 'A', 'name' => 'app', 'data' => '203.0.113.10', 'ttl' => 300, 'id' => 100],
                ['type' => 'TXT', 'name' => '_coolify-a-app', 'data' => $record->ownershipComment().' id=100', 'ttl' => 300, 'id' => 101],
            ]);

        expect($this->dns->deleteRecord($record))->toBe(ManagedDnsDeletionResult::Deleted)
            ->and($digitalOcean['records'])->toBe([]);
    });

    test('a record whose ownership TXT record cannot be written is deleted again', function () {
        $digitalOcean = fakeDigitalOceanDns(failTypes: ['TXT']);

        expect(fn () => $this->dns->createRecord($this->zone, 'app.example.com', '203.0.113.10'))
            ->toThrow(RuntimeException::class, 'DigitalOcean could not write the ownership TXT record.');
        expect($digitalOcean['records'])->toBe([])
            ->and(ManagedDnsRecord::query()->count())->toBe(0);
    });

    test('an ownership TXT record of another record id gives no comment', function () {
        fakeDigitalOceanDns([
            ['id' => 5, 'type' => 'A', 'name' => 'app', 'data' => '203.0.113.10', 'ttl' => 300],
            ['id' => 6, 'type' => 'TXT', 'name' => '_coolify-a-app', 'data' => 'managed-by: coolify test-instance/rec1 id=99', 'ttl' => 300],
        ]);

        expect($this->dns->findRecords($this->zone, 'app.example.com', 'A'))->toHaveCount(1)
            ->and($this->dns->findRecords($this->zone, 'app.example.com', 'A')[0]['comment'])->toBeNull();
    });

    test('a record changed to a CNAME keeps its ownership mark and TTL', function () {
        $comment = 'managed-by: coolify other-instance/rec1';
        $digitalOcean = fakeDigitalOceanDns([
            ['id' => 5, 'type' => 'A', 'name' => 'app', 'data' => '198.51.100.7', 'ttl' => 600],
            ['id' => 6, 'type' => 'TXT', 'name' => '_coolify-a-app', 'data' => "{$comment} id=5", 'ttl' => 300],
        ]);

        $record = $this->dns->replaceRecord($this->zone, '5', 'app.example.com', 'target.example.net');

        expect($record->provider_record_id)->toBe('100')
            ->and(array_values($digitalOcean['records']))->toBe([
                ['type' => 'CNAME', 'name' => 'app', 'data' => 'target.example.net.', 'ttl' => 600, 'id' => 100],
                ['type' => 'TXT', 'name' => '_coolify-cname-app', 'data' => "{$comment} id=100", 'ttl' => 300, 'id' => 101],
            ]);
    });

    test('a failed type change restores the old record and its mark under a new id', function () {
        $record = ownedDnsRecord($this->zone, 'rec1', '5', content: '198.51.100.7');
        $digitalOcean = fakeDigitalOceanDns([
            ['id' => 5, 'type' => 'A', 'name' => 'app', 'data' => '198.51.100.7', 'ttl' => 600],
            ['id' => 6, 'type' => 'TXT', 'name' => '_coolify-a-app', 'data' => $record->ownershipComment().' id=5', 'ttl' => 300],
        ], failTypes: ['CNAME']);

        expect(fn () => $this->dns->replaceRecord($this->zone, '5', 'app.example.com', 'target.example.net'))
            ->toThrow(DnsRecordRestoredException::class);
        expect(array_values($digitalOcean['records']))->toBe([
            ['type' => 'A', 'name' => 'app', 'data' => '198.51.100.7', 'ttl' => 600, 'id' => 100],
            ['type' => 'TXT', 'name' => '_coolify-a-app', 'data' => $record->ownershipComment().' id=100', 'ttl' => 300, 'id' => 101],
        ])->and($record->fresh()->provider_record_id)->toBe('100');
    });

    test('an adopted record gets the ownership comment of this instance in its mark', function () {
        $record = ownedDnsRecord($this->zone, 'rec1', '5');
        $previous = 'managed-by: coolify other-instance/rec1';
        $digitalOcean = fakeDigitalOceanDns([
            ['id' => 5, 'type' => 'A', 'name' => 'app', 'data' => '203.0.113.10', 'ttl' => 300],
            ['id' => 6, 'type' => 'TXT', 'name' => '_coolify-a-app', 'data' => "{$previous} id=5", 'ttl' => 300],
        ]);

        expect($this->dns->adoptRecord($record, $previous))->toBeTrue()
            ->and($digitalOcean['records'][6]['data'])->toBe($record->ownershipComment().' id=5');
    });
});
