<?php

use App\Helpers\SslHelper;
use Tests\TestCase;

uses(TestCase::class);

test('certificate generation rejects a common name that is not a plain name', function (string $commonName) {
    expect(fn () => SslHelper::generateSslCertificate(commonName: $commonName))
        ->toThrow(RuntimeException::class, 'Invalid certificate common name');
})->with([
    'dollar sign' => ['a$b'],
    'line break' => ["abc\ndef"],
    'trailing newline' => ["abc\n"],
    'brackets' => ['[abc]'],
    'assignment' => ['a = b'],
    'empty' => [''],
    'too long' => [str_repeat('a', 65)],
]);

test('certificate generation rejects a subject alternative name that is not a host name or IP', function (string $san) {
    expect(fn () => SslHelper::generateSslCertificate(commonName: 'database', subjectAlternativeNames: [$san]))
        ->toThrow(RuntimeException::class, 'Invalid subject alternative name');
})->with([
    'dollar sign' => ['DNS:a$b'],
    'line break' => ["DNS:abc\ndef"],
    'trailing newline' => ["DNS:abc\n"],
    'bad ip' => ['IP:1.2.3.4; x'],
    'unknown type' => ['URI:https://example.com'],
    'type with spaces' => ['DNS 1:abc'],
    'no type' => ['abc'],
]);

test('certificate name checks accept the names that Coolify uses', function () {
    expect(SslHelper::isValidCommonName('Coolify CA Certificate'))->toBeTrue()
        ->and(SslHelper::isValidCommonName('imported'))->toBeTrue()
        ->and(SslHelper::isValidCommonName('k8s0wsc8kg4w8ckks4ss0wcc'))->toBeTrue()
        ->and(SslHelper::isValidSubjectAlternativeName('DNS:k8s0wsc8kg4w8ckks4ss0wcc'))->toBeTrue()
        ->and(SslHelper::isValidSubjectAlternativeName('DNS:*.db.example.com'))->toBeTrue()
        ->and(SslHelper::isValidSubjectAlternativeName('DNS:host.docker.internal'))->toBeTrue()
        ->and(SslHelper::isValidSubjectAlternativeName('IP:10.0.0.5'))->toBeTrue()
        ->and(SslHelper::isValidSubjectAlternativeName('IP:2001:db8::1'))->toBeTrue();
});
