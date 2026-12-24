<?php

use Illuminate\Foundation\Testing\RefreshDatabase;
use Tests\Support\LaravelGoTransfer\Decisions;
use Tests\TestCase;

uses(TestCase::class, RefreshDatabase::class);

/*
 * The Go transfer (backend/internal/servertransfer) has its own copy of the decisions. A new model or column
 * fails here until somebody ports it. Then run scripts/test-laravel-go-transfer --update-decisions, and
 * scripts/test-laravel-go-transfer, which moves a server with a record of every transferred model in Go.
 */
test('every model has a transfer decision in Go', function () {
    $current = Decisions::current();
    $ported = Decisions::ported();

    expect(array_keys($current['transferred']))->toEqualCanonicalizing(array_keys($ported['transferred']))
        ->and($current['not_transferred'])->toEqualCanonicalizing($ported['not_transferred']);
});

test('every column of a transferred model has a transfer decision in Go', function () {
    $ported = Decisions::ported()['transferred'];
    foreach (Decisions::current()['transferred'] as $model => $decision) {
        foreach (['columns', 'fillable', 'left_out'] as $list) {
            expect(array_values(array_diff($decision[$list], $ported[$model][$list] ?? [])))->toBe([], "Go has no transfer decision for these {$list} of {$model}.")
                ->and(array_values(array_diff($ported[$model][$list] ?? [], $decision[$list])))->toBe([], "Go still has these {$list} of {$model}, which PHP dropped.");
        }
    }
});
