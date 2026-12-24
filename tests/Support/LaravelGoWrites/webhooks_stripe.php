<?php

use Illuminate\Support\Facades\Cache;
use Tests\Support\LaravelGoWrites\Support\Calls;

return [
    'fixtures' => function (object $f): void {},
    'run' => function (object $f, Calls $call): void {
        $send = function (string $body, ?string $signature, int $status) use ($call): void {
            Cache::flush();
            $call('POST', '/webhooks/payments/stripe/events', $body, $status, 'anonymous', $signature === null ? [] : ['Stripe-Signature' => $signature]);
        };
        $event = json_encode(['id' => 'evt_1', 'object' => 'event', 'type' => 'invoice.paid', 'livemode' => false, 'data' => ['object' => ['customer' => 'cus_1', 'amount_paid' => 1200, 'metadata' => new stdClass, 'lines' => ['data' => [['plan' => ['id' => 'price_1']]]]]]]);
        config(['subscription.stripe_api_key' => null, 'subscription.stripe_webhook_secret' => 'whsec_test']);
        $send($event, null, 400);
        config(['subscription.stripe_api_key' => 'sk_test', 'subscription.stripe_webhook_secret' => ' ']);
        $send($event, null, 400);
        config(['subscription.stripe_api_key' => 'sk_test', 'subscription.stripe_webhook_secret' => 'whsec_test']);
        $sign = fn (string $body, int $time, string $secret = 'whsec_test'): string => hash_hmac('sha256', "$time.$body", $secret);
        // The SDK reads the real clock.
        $now = time();
        $send($event, "t=$now,v1={$sign($event, $now)}", 200);
        $send($event, "t=$now,v1=wrong,v1={$sign($event, $now)},v0=old", 200);
        $send('{"data":{"object":{"list":[1,2.5,null,"é/"],"empty":[]}}}', "t=$now,v1={$sign('{"data":{"object":{"list":[1,2.5,null,"é/"],"empty":[]}}}', $now)}", 200);
        $send($event, null, 400);
        $send($event, '', 400);
        $send($event, "t=$now", 400);
        $send($event, "t=$now,v1={$sign($event, $now, 'wrong')}", 400);
        $send("$event ", "t=$now,v1={$sign($event, $now)}", 400);
        $send($event, "t=later,v1={$sign($event, $now)}", 400);
        $send($event, "v1={$sign($event, $now)}", 400);
        foreach ([$now - 900, $now + 900] as $time) {
            $send($event, "t=$time,v1={$sign($event, $time)}", 400);
        }
        foreach (['{', '"text"', 'null', '5'] as $body) {
            $send($body, "t=$now,v1={$sign($body, $now)}", 400);
        }
        foreach (['t', 'v1', "t=$now,v1"] as $header) {
            $send($event, $header, 400);
        }
        // Only the first of equal failures gets an audit event.
        $call('POST', '/webhooks/payments/stripe/events', $event, 400, 'anonymous', ['Stripe-Signature' => 'v1']);
    },
];
