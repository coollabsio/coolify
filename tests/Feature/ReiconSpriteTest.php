<?php

use App\Support\Reicons;
use Illuminate\Support\Facades\Blade;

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

it('references the icon in the sprite of the current icon set', function () {
    $html = Blade::render('<x-reicon name="danger" class="size-3" />');

    expect($html)
        ->toContain('<use href="'.Reicons::spriteUrl().'#shield-alert"></use>')
        ->toContain('text-error');
});
