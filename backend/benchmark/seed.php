<?php

use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\User;
use Illuminate\Contracts\Console\Kernel;
use Illuminate\Support\Facades\DB;

require 'vendor/autoload.php';
$app = require 'bootstrap/app.php';
$app->make(Kernel::class)->bootstrap();

if (DB::getDatabaseName() !== 'coolify_benchmark' || DB::table('users')->exists()) {
    throw new RuntimeException('Expected an empty benchmark database.');
}

InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
$fixtures = [];
foreach ([10, 1000] as $count) {
    $user = User::forceCreate([
        'name' => "Benchmark $count",
        'email' => "user$count@example.invalid",
        'password' => bcrypt(bin2hex(random_bytes(32))),
    ]);
    $team = $user->teams()->firstOrFail();
    $project = Project::forceCreate(['team_id' => $team->id, 'name' => 'First']);
    // The detail request uses the real production environment created by the model.
    // The remaining rows only supply list data.
    $rows = [];
    for ($i = 1; $i < $count; $i++) {
        $rows[] = ['team_id' => $team->id, 'uuid' => new_public_id(), 'name' => "Project $i"];
    }
    DB::table('projects')->insert($rows);
    $fixtures[] = [
        'projects' => $count,
        'uuid' => $project->uuid,
        'token' => $user->createToken('benchmark', ['read'], teamId: $team->id)->plainTextToken,
    ];
}

file_put_contents('/fixtures/data.json', json_encode($fixtures, JSON_THROW_ON_ERROR));
