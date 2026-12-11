<?php

use App\Models\Team;
use Illuminate\Database\Migrations\Migration;
use Illuminate\Support\Facades\DB;

return new class extends Migration
{
    private const OLD_SUFFIX = "'s Team";

    /**
     * Rename personal teams that still have the old default name "<user name>'s Team". Team names
     * may not contain an apostrophe, so the team settings could not be saved until a rename.
     */
    public function up(): void
    {
        DB::table('teams')
            ->select(['id', 'name'])
            ->where('personal_team', true)
            ->where('name', 'like', '%'.self::OLD_SUFFIX)
            ->chunkById(100, function ($teams): void {
                foreach ($teams as $team) {
                    if (! str_ends_with($team->name, self::OLD_SUFFIX)) {
                        continue;
                    }

                    DB::table('teams')
                        ->where('id', $team->id)
                        ->update([
                            'name' => Team::personalTeamName(substr($team->name, 0, -strlen(self::OLD_SUFFIX))),
                            'updated_at' => now(),
                        ]);
                }
            });
    }

    /**
     * Reverse the migrations.
     */
    public function down(): void
    {
        // The old names cannot be restored: characters were removed from them.
    }
};
