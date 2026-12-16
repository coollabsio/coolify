<?php

use App\Jobs\ApplicationDeploymentJob;

function shouldResolveBranchHeadForCommit(?string $commit): bool
{
    $job = (new ReflectionClass(ApplicationDeploymentJob::class))->newInstanceWithoutConstructor();

    $commitProperty = new ReflectionProperty($job, 'commit');
    $commitProperty->setValue($job, $commit ?? '');

    $method = new ReflectionMethod($job, 'shouldResolveBranchHeadCommit');

    return $method->invoke($job);
}

describe('ApplicationDeploymentJob commit resolution', function () {
    test('resolves branch head for HEAD deployments', function () {
        expect(shouldResolveBranchHeadForCommit('HEAD'))->toBeTrue();
    });

    test('resolves branch head for blank deployments', function () {
        expect(shouldResolveBranchHeadForCommit(''))->toBeTrue();
    });

    test('keeps pinned deployment commits instead of replacing them with branch head', function () {
        expect(shouldResolveBranchHeadForCommit('abc123def456abc123def456abc123def456abc1'))->toBeFalse();
    });
});
