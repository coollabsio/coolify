<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledTask;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Subscription;
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Stripe\ApiRequestor;
use Stripe\HttpClient\CurlClient;
use Stripe\Stripe;
use Stripe\StripeClient;

/*
 * Team 1 pays with sub_1. Team 2 paid until October and has data. Team 3 never paid. Team 4 is the personal team of a member
 * of team 1, and it paid until October. Team 5 pays, but Stripe ended sub_5. Team 6 has a paid row without a subscription.
 * User 20 never verified the email, and user 21 has the same without a team.
 */
$old = '2025-10-01 00:00:00';

$cloud = function (): void {
    config(['constants.coolify.self_hosted' => false, 'subscription.provider' => 'stripe', 'subscription.stripe_api_key' => 'sk_test']);
    Stripe::$apiBase = 'http://api.stripe.com';
    ApiRequestor::setHttpClient(new CurlClient([CURLOPT_PROXY => getenv('HTTP_PROXY')]));
    app()->bind(StripeClient::class, fn () => new StripeClient(['api_key' => 'sk_test', 'api_base' => 'http://api.stripe.com']));
};
$env = ['SELF_HOSTED' => 'false', 'SUBSCRIPTION_PROVIDER' => 'stripe', 'STRIPE_API_KEY' => 'sk_test'];

/** PHP calls Stripe without TLS, and only the headers of the API count. PHP also creates settings for a team that it deletes. */
$requests = function (array $result): array {
    foreach ($result['outside']['http'] as &$call) {
        $call['url'] = str_replace('http://api.stripe.com', 'https://api.stripe.com', $call['url']);
        $call['headers'] = array_intersect_key($call['headers'], array_flip(['authorization', 'stripe-version']));
    }
    unset($call);
    // Other users of the host cannot read the emails in the report of Go.
    foreach ($result['files'] as $path => &$file) {
        if (str_contains($path, 'subscription-verification')) {
            $file[0] = '600';
        }
    }
    unset($file);
    // PHP reads the users in no order.
    if (isset($result['files']['app/backups/cloud-deleted-users.csv'])) {
        $lines = explode("\n", trim($result['files']['app/backups/cloud-deleted-users.csv'][2]));
        $result['files']['app/backups/cloud-deleted-users.csv'][2] = [array_shift($lines), collect($lines)->sort()->values()->all()];
    }
    foreach ($result['rows'] as $table => &$changes) {
        if (str_ends_with($table, '_notification_settings') && isset($changes['added'])) {
            $changes['added'] = array_map(fn (array $row): array => array_diff_key($row, ['id' => true]), array_values($changes['added']));
        }
    }

    return $result;
};
$case = fn (string $command, array $http = [], array $more = []): array => $more + ['command' => $command, 'config' => $cloud, 'env' => $env, 'http' => $http, 'different' => $requests];
$stripe = fn (string $path, array $body, int $status = 200): array => ['match' => "/v1/$path", 'status' => $status, 'body' => $body];
$list = fn (string $path, array $data = []): array => $stripe($path, ['object' => 'list', 'url' => '/v1/'.strtok($path, '?'), 'has_more' => false, 'data' => $data]);
$subscription = fn (string $id, string $customer, string $status = 'active', array $metadata = []): array => ['id' => $id, 'object' => 'subscription', 'customer' => $customer, 'status' => $status, 'metadata' => (object) $metadata];
$customer = fn (string $id, string $email): array => ['id' => $id, 'object' => 'customer', 'email' => $email];
$missing = fn (string $id): array => $stripe("subscriptions/$id", ['error' => ['message' => "No such subscription: '$id'", 'code' => 'resource_missing', 'type' => 'invalid_request_error']], 404);

/** PHP asks before each phase, has a log file, and keeps the ended subscriptions of a deleted team. */
$delete = fn (string $user, string $input, array $more = []): array => $case('admin:delete-user '.str_replace($name = strtok($user, ' '), "$name@example.com", $user).' --skip-stripe --auto-confirm', more: $more + [
    'input' => ['php' => $input, 'go' => str_contains($input, 'DELETE') ? strstr($input, 'DELETE') : ''], 'output' => false,
    'different' => function (array $result): array {
        unset($result['files']['logs/user-deletions.log'], $result['rows']['subscriptions']);

        return $result;
    },
]);
$nobody = [$list('customers?email=owner2'), $list('customers?email=owner3'), $list('customers?email=member'), $list('subscriptions?customer=cus_2'), $list('subscriptions?customer=cus_4')];
$running = [['match' => 'status=active'] + $list('subscriptions', [$subscription('sub_1', 'cus_1')]), ['match' => 'status=past_due'] + $list('subscriptions')];
$changes = fn (string $table): Closure => fn (array $result) => expect($result['rows'])->toHaveKey($table);

return [
    'seed' => function () use ($old) {
        InstanceSettings::forceCreate(['id' => 0]);
        foreach (range(0, 6) as $id) {
            Team::factory()->create(['id' => $id, 'name' => "team $id", 'personal_team' => $id === 4]);
        }
        DB::table('teams')->whereIn('id', [2, 3, 4])->update(['created_at' => $old]);
        foreach ([0 => 'root', 1 => 'owner1', 2 => 'owner2', 3 => 'owner3', 4 => 'member', 5 => 'owner5', 6 => 'owner6', 20 => 'unverified', 21 => 'alone', 22 => 'busy'] as $id => $name) {
            User::withoutEvents(fn () => User::factory()->create(['id' => $id, 'email' => "$name@example.com", 'name' => $id === 1 ? "Ada  \"L\" Lovelace,\tx" : $name, 'email_verified_at' => $id >= 20 ? null : $old]));
        }
        foreach ([[0, 0, 'owner'], [1, 1, 'owner'], [1, 4, 'member'], [2, 2, 'owner'], [3, 3, 'owner'], [4, 4, 'owner'], [5, 5, 'owner'], [6, 6, 'owner'], [2, 22, 'member']] as [$team, $user, $role]) {
            DB::table('team_user')->insert(['team_id' => $team, 'user_id' => $user, 'role' => $role]);
        }
        DB::table('users')->where('id', 2)->update(['current_team_id' => 2]);
        foreach ([[1, 1, 'cus_1', 'sub_1', true, null], [2, 2, 'cus_2', null, false, $old], [4, 4, 'cus_4', null, false, $old], [5, 5, 'cus_5', 'sub_5', true, null], [6, 6, null, null, true, null]] as [$id, $team, $customer, $stripeId, $paid, $ended]) {
            Subscription::factory()->create(['id' => $id, 'team_id' => $team, 'stripe_customer_id' => $customer, 'stripe_subscription_id' => $stripeId, 'stripe_invoice_paid' => $paid]);
            DB::table('subscriptions')->where('id', $id)->update(['ended_at' => $ended]);
        }
        foreach ([2, 4, 5] as $team) {
            $key = PrivateKey::factory()->create(['team_id' => $team, 'name' => "key $team"]);
            Server::factory()->create(['id' => $team, 'uuid' => "server-$team", 'name' => "server $team", 'team_id' => $team, 'ip' => "192.0.2.1$team", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
        $project = Project::factory()->create(['team_id' => 2, 'name' => 'shop']);
        $place = ['environment_id' => Environment::where('project_id', $project->id)->value('id') ?? Environment::factory()->create(['project_id' => $project->id])->id, 'destination_id' => StandaloneDocker::where('server_id', 2)->value('id'), 'destination_type' => StandaloneDocker::class];
        $application = Application::factory()->create($place + ['name' => 'web', 'status' => 'running']);
        $trashed = Application::factory()->create($place + ['name' => 'old']);
        DB::table('applications')->where('id', $trashed->id)->update(['deleted_at' => $old]);
        ApplicationPreview::withoutEvents(fn () => ApplicationPreview::forceCreate(['uuid' => 'preview', 'application_id' => $application->id, 'pull_request_id' => 7, 'pull_request_html_url' => 'x']));
        ApplicationDeploymentQueue::create(['application_id' => $application->id, 'deployment_uuid' => 'deployment', 'status' => 'finished', 'server_id' => 2]);
        $database = new StandalonePostgresql;
        $database->forceFill($place + ['name' => 'store', 'postgres_password' => 'secret', 'status' => 'running'])->save();
        ScheduledDatabaseBackup::create(['enabled' => true, 'save_s3' => false, 'frequency' => '0 0 * * *', 'database_id' => $database->id, 'database_type' => $database->getMorphClass(), 'team_id' => 2]);
        $service = Service::factory()->create($place + ['name' => 'tools', 'server_id' => 2, 'docker_compose_raw' => "services:\n  tool:\n    image: nginx\n"]);
        $part = ServiceApplication::forceCreate(['uuid' => 'part', 'name' => 'tool', 'service_id' => $service->id]);
        ScheduledTask::factory()->create(['application_id' => $application->id, 'team_id' => 2, 'service_id' => null, 'frequency' => '0 0 * * *', 'name' => 'nightly']);
        LocalPersistentVolume::create(['name' => 'data', 'mount_path' => '/data', 'resource_id' => $part->id, 'resource_type' => ServiceApplication::class]);
        LocalPersistentVolume::create(['name' => 'files', 'mount_path' => '/files', 'resource_id' => $application->id, 'resource_type' => Application::class]);
        EnvironmentVariable::create(['key' => 'A', 'value' => 'b', 'resourceable_id' => $application->id, 'resourceable_type' => Application::class]);
        $tag = Tag::create(['name' => 'blue', 'team_id' => 2]);
        $application->tags()->attach($tag->id);
        DB::table('sessions')->insert([['id' => 'gone', 'user_id' => 2, 'payload' => '', 'last_activity' => 1], ['id' => 'stays', 'user_id' => 1, 'payload' => '', 'last_activity' => 1]]);
    },
    'cases' => [
        'refuses the cleanup of users on a self-hosted instance' => ['command' => 'cloud:cleanup-unverified-users --yes', 'exit' => 1, 'idle' => true],
        'counts the unverified users' => $case('cloud:cleanup-unverified-users', more: ['idle' => true]),
        'deletes the unverified users' => $case('cloud:cleanup-unverified-users --yes', more: ['check' => fn (array $result) => expect($result['rows']['users']['removed'])->toBe([20, 21])]),
        'exports the users' => $case('cloud:export-users', more: ['idle' => true, 'before' => fn (string $storage) => @mkdir("$storage/app/backups", 0755, true),
            'check' => fn (array $result) => expect($result['files']['app/backups/cloud-users-subscribed.csv'][2])->toContain('"L""')]),

        'refuses a wrong number of days' => $case('cloud:cleanup-unsubscribed-teams --days=abc', more: ['exit' => 1, 'idle' => true]),
        'shows the unsubscribed teams' => $case('cloud:cleanup-unsubscribed-teams', $nobody, ['output' => false]),
        'deletes the unsubscribed teams' => $case('cloud:cleanup-unsubscribed-teams --yes', $nobody, ['output' => false, 'before' => fn (string $storage) => @mkdir("$storage/app/backups", 0755, true),
            'check' => fn (array $result) => expect($result['rows']['teams']['removed'])->toBe([2, 3])->and($result['rows']['servers']['removed'])->toBe([2, 4])->and($result['rows']['users']['removed'])->toBe([2, 3, 22])]),
        'keeps a team that pays at Stripe and cancels an unpaid subscription' => $case('cloud:cleanup-unsubscribed-teams --yes --days=30', [
            $list('customers?email=owner2', [$customer('cus_9', 'owner2@example.com')]), $list('subscriptions?customer=cus_9', [$subscription('sub_9', 'cus_9', 'trialing')]),
            $list('customers?email=owner3', [$customer('cus_8', 'owner3@example.com')]), $list('subscriptions?customer=cus_8', [$subscription('sub_8', 'cus_8', 'unpaid'), $subscription('sub_1', 'cus_8')]),
            $stripe('subscriptions/sub_8', $subscription('sub_8', 'cus_8', 'unpaid')), ...array_slice($nobody, 2)], ['output' => false, 'before' => fn (string $storage) => @mkdir("$storage/app/backups", 0755, true),
                'check' => fn (array $result) => expect($result['rows']['teams']['removed'])->toBe([3])]),
        'keeps the teams while Stripe is down' => $case('cloud:cleanup-unsubscribed-teams --yes', [$stripe('customers', ['error' => ['message' => 'Stripe says no']], 402)], ['output' => false,
            'check' => fn (array $result) => expect($result['rows'])->toBe([])]),

        'compares the subscriptions with Stripe' => $case('cloud:sync-stripe-subscriptions', [...$running, $stripe('subscriptions/sub_5', $subscription('sub_5', 'cus_5', 'canceled')), $stripe('customers/cus_5', $customer('cus_5', 'owner5@example.com')), $list('customers?email=owner5')], ['output' => false]),
        'ends the subscriptions that ended at Stripe' => $case('cloud:sync-stripe-subscriptions --fix', [...$running, $stripe('subscriptions/sub_5', $subscription('sub_5', 'cus_5', 'canceled')), $stripe('customers/cus_5', $customer('cus_5', 'owner5@example.com')), $list('customers?email=owner5')], ['output' => false, 'check' => $changes('subscriptions')]),
        'leaves a user who subscribed again to a person' => $case('cloud:sync-stripe-subscriptions --fix', [...$running, $stripe('subscriptions/sub_5', $subscription('sub_5', 'cus_5', 'canceled')), $stripe('customers/cus_5', $customer('cus_5', 'owner5@example.com')),
            $list('customers?email=owner5', [$customer('cus_5', 'owner5@example.com'), $customer('cus_7', 'owner5@example.com')]), $list('subscriptions?customer=cus_7', [$subscription('sub_7', 'cus_7')])], ['output' => false]),
        'continues after an error of Stripe' => $case('cloud:sync-stripe-subscriptions --fix', [...$running, $stripe('subscriptions/sub_5', ['error' => ['message' => 'Stripe says no']], 402)], ['output' => false]),

        'lists the paid teams without a running subscription' => $case('cloud:fix-subscription', [$stripe('subscriptions/sub_1', $subscription('sub_1', 'cus_1')), $stripe('subscriptions/sub_5', $subscription('sub_5', 'cus_5', 'canceled'))]),
        'shows the canceled subscriptions' => $case('cloud:fix-subscription --dry-run', [$stripe('subscriptions/sub_1', $subscription('sub_1', 'cus_1')), $missing('sub_5')], ['output' => false]),
        'ends the canceled subscriptions' => $case('cloud:fix-subscription --fix-canceled-subs', [$stripe('subscriptions/sub_1', $subscription('sub_1', 'cus_1')), $stripe('subscriptions/sub_5', $subscription('sub_5', 'cus_5', 'canceled'))], ['output' => false, 'check' => $changes('subscriptions')]),
        'ends the missing subscriptions' => $case('cloud:fix-subscription --fix-canceled-subs --one', [$stripe('subscriptions/sub_1', $subscription('sub_1', 'cus_1')), $missing('sub_5')], ['output' => false, 'check' => $changes('subscriptions')]),
        'verifies all subscriptions' => $case('cloud:fix-subscription --verify-all', [$stripe('subscriptions/sub_1', $subscription('sub_1', 'cus_1', 'past_due')), $missing('sub_5'), $list('subscriptions?customer=cus_5', [$subscription('sub_55', 'cus_5')]), $list('customers?email=owner6')], ['output' => false]),
        'fixes all subscriptions' => $case('cloud:fix-subscription --verify-all --fix-verified', [$stripe('subscriptions/sub_1', $subscription('sub_1', 'cus_1', 'past_due')), $missing('sub_5'), $list('subscriptions?customer=cus_5', [$subscription('sub_55', 'cus_5')]),
            $list('customers?email=owner6', [$customer('cus_6', 'owner6@example.com')]), $list('subscriptions?customer=cus_6', [$subscription('sub_6', 'cus_6')])], ['output' => false, 'check' => $changes('subscriptions')]),
        'ends what it does not find' => $case('cloud:fix-subscription --verify-all --fix-verified', [$stripe('subscriptions/sub_1', $subscription('sub_1', 'cus_1')), $stripe('subscriptions/sub_5', $subscription('sub_5', 'cus_5', 'unpaid')), $list('customers?email=owner6')], ['output' => false, 'check' => $changes('subscriptions')]),

        'deletes a user with a server, and leaves the other team' => $delete('member', "yes\nyes\nyes\nDELETE member@example.com\n", ['check' => fn (array $result) => expect($result['rows']['teams']['removed'])->toBe([4])->and($result['rows']['servers']['removed'])->toBe([4])]),
        'deletes a user without anything' => $delete('alone', "yes\nDELETE alone@example.com\n"),
        'does not delete the only owner of a team with members' => $delete('owner2', "yes\nyes\nyes\n", ['exit' => 1, 'idle' => true]),
        'does not delete the last user of the root team' => $delete('root', "yes\nyes\nyes\nDELETE root@example.com\n", ['exit' => 1, 'idle' => true]),
        'deletes no user with a wrong confirmation' => $delete('member', "yes\nyes\nyes\nDELETE\n", ['exit' => 1, 'idle' => true]),
        'previews the deletion of a user' => $delete('member --dry-run', "yes\nyes\nyes\nDELETE member@example.com\n", ['idle' => true]),
        'knows no user with the email' => $delete('nobody', '', ['exit' => 1, 'idle' => true]),
        // PHP looks for the subscriptions after it deleted the teams, so it cancels none.
        'deletes a user and cancels the subscription' => $case('admin:delete-user owner5@example.com', [$list('customers?email=owner5', [$customer('cus_5', 'owner5@example.com'), $customer('cus_1', 'owner5@example.com')]), $list('subscriptions?customer=cus_5', [$subscription('sub_5', 'cus_5')]),
            $list('subscriptions?customer=cus_1', [$subscription('sub_1', 'cus_1')]), $stripe('subscriptions/sub_5', $subscription('sub_5', 'cus_5'))],
            ['input' => "DELETE owner5@example.com\n", 'runtimes' => ['go'], 'check' => fn (array $result) => expect(array_column($result['outside']['http'], 'method'))->toBe(['GET', 'GET', 'GET', 'GET', 'DELETE'])
                ->and($result['rows']['users']['removed'])->toBe([5])->and($result['rows']['subscriptions']['removed'])->toBe([5])]),
        'keeps the user while Stripe is down' => $case('admin:delete-user owner5@example.com', [$stripe('customers', ['error' => ['message' => 'Stripe says no']], 402)],
            ['input' => "DELETE owner5@example.com\n", 'exit' => 1, 'runtimes' => ['go'], 'check' => fn (array $result) => expect($result['rows'])->toBe([])]),
        // PHP deletes the servers of a team with other members when the user is one of its admins.
        'keeps the servers of the other members' => $case('admin:delete-user busy@example.com --skip-stripe', more: ['input' => "DELETE busy@example.com\n", 'runtimes' => ['go'],
            'before' => fn () => DB::table('team_user')->where('user_id', 22)->update(['role' => 'admin']), 'check' => fn (array $result) => expect($result['rows'])->not->toHaveKey('servers')->and($result['rows']['users']['removed'])->toBe([22])]),
    ],
];
