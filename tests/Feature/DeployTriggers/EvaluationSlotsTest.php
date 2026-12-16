<?php

use App\Jobs\EvaluatePush;
use App\Services\DeployTriggers\EvaluationSlots;
use Illuminate\Redis\Limiters\ConcurrencyLimiterBuilder;
use Illuminate\Support\Facades\Redis;

function evaluationSlotLimiter(Closure $then): ConcurrencyLimiterBuilder
{
    $jobTimeout = get_class_vars(EvaluatePush::class)['timeout'];
    $builder = Mockery::mock(ConcurrencyLimiterBuilder::class);
    $builder->shouldReceive('limit')->with(EvaluationSlots::LIMIT)->andReturnSelf();
    // A slot that expires before the job can time out lets a third evaluation start next to two running ones.
    $builder->shouldReceive('releaseAfter')->once()->with(Mockery::on(fn (int $seconds): bool => $seconds >= $jobTimeout))->andReturnSelf();
    $builder->shouldReceive('block')->with(0)->andReturnSelf();
    $builder->shouldReceive('then')->andReturnUsing($then);
    Redis::shouldReceive('funnel')->with('push-evaluation')->andReturn($builder);

    return $builder;
}

it('keeps an evaluation slot until the evaluation job can no longer run', function () {
    evaluationSlotLimiter(fn (Closure $callback) => $callback());
    $ran = false;
    $busy = false;

    (new EvaluationSlots)->run(function () use (&$ran) {
        $ran = true;
    }, function () use (&$busy) {
        $busy = true;
    });

    expect($ran)->toBeTrue()->and($busy)->toBeFalse();
});

it('waits instead of evaluating when every evaluation slot is taken', function () {
    evaluationSlotLimiter(fn (Closure $callback, Closure $failure) => $failure());
    $ran = false;
    $busy = false;

    (new EvaluationSlots)->run(function () use (&$ran) {
        $ran = true;
    }, function () use (&$busy) {
        $busy = true;
    });

    expect($ran)->toBeFalse()->and($busy)->toBeTrue();
});
