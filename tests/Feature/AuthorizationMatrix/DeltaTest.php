<?php

use Illuminate\Foundation\Testing\RefreshDatabase;

require_once __DIR__.'/../../Support/AuthorizationMatrix.php';

uses(RefreshDatabase::class);

beforeEach(authzMatrixBeforeEach());

it('gives the expected result', function (int $index, string $actorName, string $expected) {
    authzMatrixAssertCell($index, $actorName, $expected);
})->with(authzMatrixCells(basename(__FILE__)));
