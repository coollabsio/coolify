<?php

use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Schema;

uses(RefreshDatabase::class);

test('a resource has one unique index over its named secret manager links', function () {
    $resourceableIndexes = collect(Schema::getIndexes('secret_manager_links'))
        ->filter(fn (array $index): bool => array_slice($index['columns'], 0, 2) === ['resourceable_type', 'resourceable_id'])
        ->values();

    expect($resourceableIndexes)->toHaveCount(1)
        ->and($resourceableIndexes->first()['columns'])->toBe(['resourceable_type', 'resourceable_id', 'name'])
        ->and($resourceableIndexes->first()['unique'])->toBeTrue();
});
