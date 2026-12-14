<?php

it('ships the official Zammad service icon', function () {
    $document = new DOMDocument;

    expect($document->load(__DIR__.'/../../public/svgs/zammad.svg', LIBXML_NONET))->toBeTrue()
        ->and($document->documentElement?->getAttribute('viewBox'))->toBe('0 0 42 38');
});
