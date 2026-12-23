<?php

// Runs only inside the freshly installed guest's Coolify container.
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Contracts\Console\Kernel;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Hash;

require 'vendor/autoload.php';
(require 'bootstrap/app.php')->make(Kernel::class)->bootstrap();

if (User::exists() || ! config('constants.coolify.self_hosted')) {
    throw new RuntimeException('Expected an empty self-hosted installation.');
}

$fixture = DB::transaction(function () {
    $password = bin2hex(random_bytes(24));
    $owner = (new User)->forceFill([
        'id' => 0, 'name' => 'Upgrade Owner', 'email' => 'owner@example.test',
        'email_verified_at' => now(), 'password' => Hash::make($password),
    ]);
    $owner->save();
    $member = User::create([
        'name' => 'Upgrade Member', 'email' => 'member@example.test',
        'password' => Hash::make(bin2hex(random_bytes(24))),
    ]);
    $project = Project::create(['team_id' => 0, 'name' => 'Upgrade fixture']);
    Team::findOrFail(0)->members()->attach($member->id, [
        'role' => 'member',
        'access' => json_encode([['scope' => 'project', 'uuid' => $project->uuid, 'levels' => ['read']]]),
    ]);
    Team::query()->update(['show_boarding' => false]);
    instanceSettings()->forceFill(['is_registration_enabled' => false, 'is_api_enabled' => true])->save();

    return [
        'email' => $owner->email, 'password' => $password,
        'token' => $owner->createToken('Upgrade fixture', ['root'], null, 0)->plainTextToken,
        'project_uuid' => $project->uuid, 'server_uuid' => Server::findOrFail(0)->uuid,
    ];
});
Cache::flush();
echo json_encode($fixture, JSON_THROW_ON_ERROR);
