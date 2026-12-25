<?php

use App\Models\Project;
use App\Models\Service;
use App\Models\StandalonePostgresql;
use Illuminate\Contracts\Console\Kernel;
use Illuminate\Support\Facades\DB;

require 'vendor/autoload.php';
(require 'bootstrap/app.php')->make(Kernel::class)->bootstrap();

// Compare decrypted values without returning credentials to the host.
$database = StandalonePostgresql::whereName('upgrade-db')->sole();
$web = Service::whereName('upgrade-compose')->sole()->applications()->sole();
$volume = $web->persistentStorages()->sole();
// The end-to-end suite adds a team of its own. The fixture has the root team and the personal team of the member.
$members = DB::table('team_user')->whereIn('team_id', [0, 1])->orderBy('user_id')->orderBy('team_id')->get(['team_id', 'user_id', 'role', 'access']);
$project = Project::whereName('Upgrade fixture')->sole();
$grant = json_decode($members->firstWhere('role', 'member')->access, true, flags: JSON_THROW_ON_ERROR);
if ($grant[0]['uuid'] !== $project->uuid || $grant[0]['levels'] !== ['read'] || ! $database->postgres_password) {
    throw new RuntimeException('Invalid fixture');
}
echo hash('sha256', json_encode([$members, $database->postgres_password, $volume->name, $volume->mount_path, $web->fqdn], JSON_THROW_ON_ERROR));
