<?php

namespace App\Http\Controllers\Web;

use App\Actions\Application\ListActiveDeployments;
use App\Actions\Team\SwitchCurrentTeam;
use App\Http\Controllers\Controller;
use App\Livewire\Concerns\RemembersCanvasView;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Http\Response;

/**
 * Actions of the Svelte (Inertia) page shell, resources/js/inertia/layouts/AppLayout.svelte.
 */
class ShellController extends Controller
{
    use RemembersCanvasView {
        saveListView as rememberListView;
    }

    /**
     * Remembers the table/grid choice of a list page in the same cookie as the Livewire saveListView().
     * Unknown pages and views are ignored, as there.
     */
    public function saveListView(Request $request, string $page): Response
    {
        $this->rememberListView($page, (string) $request->input('view'));

        return response()->noContent();
    }

    /**
     * The team switcher of the top bar. Same rules as App\Livewire\SwitchTeam: only a team of the user.
     */
    public function switchTeam(Request $request, SwitchCurrentTeam $switchCurrentTeam): RedirectResponse
    {
        $validated = $request->validate(['team_id' => ['required', 'integer']]);

        abort_unless($switchCurrentTeam->handle($request->user(), (int) $validated['team_id']), 403);

        return redirect()->route('dashboard');
    }

    /**
     * The deployments indicator of the top bar (components/shell/DeploymentsIndicator.svelte), polled every 3 s.
     * Same list as App\Livewire\DeploymentsIndicator: the session team, only what the user may see.
     */
    public function deployments(): JsonResponse
    {
        $deployments = ListActiveDeployments::run(currentTeam()->id)->map(function ($deployment) {
            $environment = $deployment->application?->environment;

            return [
                'applicationName' => $deployment->application_name,
                'applicationUuid' => $deployment->application?->uuid,
                'url' => $deployment->deployment_url,
                'status' => $deployment->status === 'in_progress' ? 'in_progress' : 'queued',
                'environmentPath' => collect([$environment?->project?->name, $environment?->name])->filter()->join(' / '),
                'serverName' => $deployment->server_name,
                'pullRequestId' => $deployment->pull_request_id ?: null,
            ];
        });

        return response()->json(['deployments' => $deployments->values()]);
    }
}
