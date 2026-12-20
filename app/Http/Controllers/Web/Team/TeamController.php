<?php

namespace App\Http\Controllers\Web\Team;

use App\Actions\Team\UpdateTeamSettings;
use App\Http\Controllers\Controller;
use App\Models\Team;
use App\Services\AvatarStorageService;
use App\Services\TeamAvatarStorageService;
use App\Support\TeamLayout;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of Team > General (Livewire\Team\Index). Like the Livewire page, any member opens it
 * for the current team (route middleware access.team-wide), and only an admin or owner can change it
 * (TeamPolicy::update).
 *
 * The form sends the id of the team that the page shows, like the team that the Livewire component mounted, so a
 * team switch in another tab does not change another team. The endpoints answer with the page itself and a toast,
 * like StorageController::failed().
 */
class TeamController extends Controller
{
    public function index(): Response
    {
        return $this->page(currentTeam());
    }

    /**
     * @param  array<string, string>  $errors  the field errors of a failed submit
     * @param  array<string, mixed>  $values  the submitted values that the form keeps after a failed submit
     */
    private function page(Team $team, array $errors = [], array $values = []): Response
    {
        $props = [
            'title' => 'Teams | Coolify',
            'team' => [
                'id' => $team->id,
                'name' => $team->name,
                'description' => $team->description,
                'avatarUrl' => $team->avatar_path ? team_avatar_url($team) : null,
                'initial' => strtoupper(mb_substr($team->name, 0, 1)),
                // Null can appear when the DB default is not hydrated (see Livewire\Team\Index::syncData()).
                'is_mcp_server_enabled' => (bool) ($team->is_mcp_server_enabled ?? true),
                'is_build_server_fallback_enabled' => (bool) ($team->is_build_server_fallback_enabled ?? true),
                'is_two_factor_required' => (bool) $team->is_two_factor_required,
                'is_terminal_api_enabled' => (bool) ($team->is_terminal_api_enabled ?? false),
            ],
            'values' => $values === [] ? null : $values,
            'canUpdate' => Gate::allows('update', $team),
            'teamLayout' => TeamLayout::props(auth()->user(), $team),
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Team/Index', $props);
    }

    /** General > Save (Livewire submit()). */
    public function update(Request $request): Response
    {
        $team = $this->team($request);
        $input = [
            'name' => $request->input('name'),
            'description' => $request->input('description'),
            'is_mcp_server_enabled' => $request->input('is_mcp_server_enabled'),
            'is_build_server_fallback_enabled' => $request->input('is_build_server_fallback_enabled'),
            'is_two_factor_required' => $request->input('is_two_factor_required'),
            'is_terminal_api_enabled' => $request->input('is_terminal_api_enabled'),
        ];

        $validator = Validator::make($input, UpdateTeamSettings::rules(), UpdateTeamSettings::messages(), UpdateTeamSettings::ATTRIBUTES);
        if ($validator->fails()) {
            // Livewire shows each message below its field, without a toast.
            return $this->respond($request, $team, null, collect($validator->errors()->messages())->map(fn (array $messages): string => $messages[0])->all(), $input);
        }

        try {
            $this->authorize('update', $team);
            $error = UpdateTeamSettings::make()->handle($team, $request->user(), [
                'name' => (string) $input['name'],
                'description' => $input['description'] === null ? null : (string) $input['description'],
                'is_mcp_server_enabled' => (bool) $input['is_mcp_server_enabled'],
                'is_build_server_fallback_enabled' => (bool) $input['is_build_server_fallback_enabled'],
                'is_two_factor_required' => (bool) $input['is_two_factor_required'],
                'is_terminal_api_enabled' => (bool) $input['is_terminal_api_enabled'],
            ], $this->loadedToggles($request));
        } catch (\Throwable $e) {
            return $this->respond($request, $team, ['error', $e->getMessage()], [], $input);
        }
        if ($error !== null) {
            // Livewire resets the field to "Optional for members" and keeps the other changes in the form.
            return $this->respond($request, $team, ['error', $error], [], array_merge($input, ['is_two_factor_required' => false]));
        }

        return $this->respond($request, $team->fresh(), ['success', 'Team updated.']);
    }

    /** Avatar > Browse… (Livewire uploadAvatar()): the browser sends the 256 px JPEG that it made. */
    public function storeAvatar(Request $request, TeamAvatarStorageService $avatarStorage): Response
    {
        $team = $this->team($request);
        try {
            $this->authorize('update', $team);
            Validator::make($request->only('avatar'), ['avatar' => AvatarStorageService::UPLOAD_RULES])->validate();
            $avatarStorage->storeTeam($team, $request->file('avatar'));
            refreshSession();
        } catch (\Throwable $e) {
            return $this->respond($request, $team, ['error', $e->getMessage()]);
        }

        return $this->respond($request, $team->fresh(), ['success', 'Team avatar updated.']);
    }

    /** Avatar > Remove (Livewire removeAvatar()). */
    public function destroyAvatar(Request $request, TeamAvatarStorageService $avatarStorage): Response
    {
        $team = $this->team($request);
        try {
            $this->authorize('update', $team);
            $avatarStorage->deleteTeam($team);
            refreshSession();
        } catch (\Throwable $e) {
            return $this->respond($request, $team, ['error', $e->getMessage()]);
        }

        return $this->respond($request, $team->fresh(), ['success', 'Team avatar removed.']);
    }

    /**
     * The switch values that the page loaded (Livewire $loadedToggles), so a save writes only the switches that the
     * user changed. Null when the page did not send them: the save then writes every switch.
     *
     * @return array<string, bool>|null
     */
    private function loadedToggles(Request $request): ?array
    {
        $loaded = $request->input('loadedToggles');
        if (! is_array($loaded)) {
            return null;
        }

        return collect(UpdateTeamSettings::TOGGLES)
            ->filter(fn (string $toggle): bool => array_key_exists($toggle, $loaded))
            ->mapWithKeys(fn (string $toggle): array => [$toggle => filter_var($loaded[$toggle], FILTER_VALIDATE_BOOLEAN)])
            ->all();
    }

    /**
     * The team that the page was opened for: a team of the user, else 404.
     */
    private function team(Request $request): Team
    {
        $teamId = $request->input('teamId');
        if (! is_numeric($teamId)) {
            throw ValidationException::withMessages(['teamId' => 'The team is missing.']);
        }

        return $request->user()->teams()->whereKey((int) $teamId)->firstOrFail();
    }

    /**
     * The page itself with the toast of the action, at the URL of the page that sent the form (for example ?ui=svelte).
     *
     * @param  array{0: 'success'|'error', 1: string}|null  $toast
     * @param  array<string, string>  $errors
     * @param  array<string, mixed>  $values
     */
    private function respond(Request $request, Team $team, ?array $toast, array $errors = [], array $values = []): Response
    {
        if ($toast !== null) {
            Inertia::flash('toast', ['type' => $toast[0], 'title' => $toast[0] === 'success' ? 'Success' : 'Error', 'description' => e($toast[1])]);
        }
        Inertia::resolveUrlUsing(function () use ($request): string {
            $referer = (string) $request->headers->get('referer');
            $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;

            return route('team.index', absolute: false).($query ? '?'.$query : '');
        });

        return $this->page($team, $errors, $values);
    }
}
