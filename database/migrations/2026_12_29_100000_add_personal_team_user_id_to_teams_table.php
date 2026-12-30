<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    /** Seconds between the creation of an account and of its personal team. */
    private const CREATION_WINDOW = 2;

    public function up(): void
    {
        if (! Schema::hasColumn('teams', 'personal_team_user_id')) {
            Schema::table('teams', function (Blueprint $table) {
                $table->foreignId('personal_team_user_id')->nullable()->constrained('users')->nullOnDelete();
            });
        }

        $this->backfill();
    }

    /**
     * Existing teams do not record their account. An account and its personal team are created
     * together, so the member with the matching creation time comes first, also when it left the team
     * and joined again. Teams that a later sign-in created have no such member: use the first one.
     */
    private function backfill(): void
    {
        DB::table('teams')
            ->select(['id', 'created_at'])
            ->where('personal_team', true)
            ->where('id', '!=', 0)
            ->whereNull('personal_team_user_id')
            ->chunkById(500, function ($teams): void {
                $membersByTeam = DB::table('team_user')
                    ->join('users', 'users.id', '=', 'team_user.user_id')
                    ->whereIn('team_user.team_id', $teams->pluck('id'))
                    ->orderBy('team_user.id')
                    ->get(['team_user.team_id', 'users.id', 'users.created_at'])
                    ->groupBy('team_id');

                foreach ($teams as $team) {
                    $members = $membersByTeam->get($team->id);
                    if ($members === null) {
                        continue;
                    }

                    $account = $members
                        ->filter(fn (object $member): bool => $this->wasCreatedWith($member, $team))
                        ->sortByDesc('created_at')
                        ->first() ?? $members->first();
                    DB::table('teams')->where('id', $team->id)->update(['personal_team_user_id' => $account->id]);
                }
            });
    }

    private function wasCreatedWith(object $member, object $team): bool
    {
        if ($member->created_at === null || $team->created_at === null) {
            return false;
        }
        $seconds = strtotime($team->created_at) - strtotime($member->created_at);

        return $seconds >= 0 && $seconds <= self::CREATION_WINDOW;
    }

    public function down(): void
    {
        Schema::table('teams', function (Blueprint $table) {
            $table->dropConstrainedForeignId('personal_team_user_id');
        });
    }
};
