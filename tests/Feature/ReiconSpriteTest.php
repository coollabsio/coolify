<?php

use App\Support\Reicons;

it('serves every icon from one cacheable sprite without a session', function () {
    $response = $this->get(Reicons::spriteUrl());

    $response->assertOk()
        ->assertHeader('Content-Type', 'image/svg+xml')
        ->assertHeader('Cache-Control', 'immutable, max-age=31536000, public')
        ->assertCookieMissing(config('session.cookie'));

    $sprite = new DOMDocument;
    expect($sprite->loadXML($response->getContent()))->toBeTrue();

    $symbolIds = collect(iterator_to_array($sprite->getElementsByTagName('symbol')))
        ->map(fn (DOMElement $symbol) => $symbol->getAttribute('id'))
        ->all();

    expect($symbolIds)->toBe(array_keys(Reicons::ICONS));
});
