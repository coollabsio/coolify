<?php

namespace App\Http\Controllers\Web\ImageScan;

use App\Http\Controllers\Controller;
use App\Models\Application;
use App\Models\Team;
use App\Services\ImageScan\ScanSettingsScope;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Validator;

/**
 * JSON endpoints of components/image-scan/ScanSettings.svelte, the Svelte version of livewire:image-scan.scan-settings.
 * ScanSettingsScope loads and authorizes the scope on every request like the Livewire component: the instance level
 * only for an instance admin, other levels only within the user's teams (`view` for a resource); each change needs the
 * edit right of the level (instance admin, team-wide write for a team, `update` for a server or resource). The routes
 * have no team-owned route parameter (the scope uuid is in the query or the body), so SwitchToResourceTeam never switches the session team for them.
 *
 * Changes answer `{toasts, settings}` (components/server/api.ts ServerToast), a failed validation 422 `{errors}`.
 */
class ScanSettingsController extends Controller
{
    /** Livewire property => validation rules of the fields that are not policy rules. */
    private const OWN_FIELDS = [
        'appScanEnabled' => ['required', 'in:1,0'],
        'buildsByTeam' => ['nullable', 'in:1,0'],
        'scanNewServers' => ['required', 'in:1,0'],
    ];

    /**
     * The props of ScanSettings.svelte for a page that renders it (the team, instance, and server pages).
     *
     * @return array<string, mixed>
     */
    public static function props(string $scopeType, ?string $scopeUuid, bool $embedded = false): array
    {
        $settings = new ScanSettingsScope($scopeType, $scopeUuid);

        return [
            'scopeType' => $scopeType,
            'scopeUuid' => $scopeUuid,
            'embedded' => $embedded,
            'initial' => self::state($settings, $settings->load()),
        ];
    }

    public function show(Request $request, string $scope_type): JsonResponse
    {
        $settings = $this->settings($request, $scope_type);

        return response()->json(self::state($settings, $settings->load()));
    }

    /**
     * The updated{Property}() hooks of the Livewire component: `field` is the Livewire property, `value` its option.
     */
    public function update(Request $request, string $scope_type): JsonResponse
    {
        $settings = $this->settings($request, $scope_type);
        $field = (string) $request->input('field');
        $value = $request->input('value');
        abort_unless(is_string($value) || $value === null, 422);
        $column = ScanSettingsScope::RULE_FIELDS[$field] ?? null;

        if ($column !== null) {
            abort_if($settings->isIgnoreOnly(), 404);
            $scope = $settings->load();
            $settings->authorizeEdit($scope);
            Validator::make([$field => $value], [$field => $settings->ruleValidation($column, $scope)])->validate();

            $refusal = $settings->saveRule($scope, $column, $value);
            if ($refusal !== null) {
                return $this->answer($settings, ['error', null, e($refusal['error'])]);
            }

            return $this->answer($settings, ['success', null, 'Saved.']);
        }

        abort_unless(array_key_exists($field, self::OWN_FIELDS), 404);
        $scope = $settings->load();
        abort_unless($field === 'scanNewServers' ? $scope instanceof Team : $scope instanceof Application, 404);
        $settings->authorizeEdit($scope);
        Validator::make([$field => $value], [$field => self::OWN_FIELDS[$field]])->validate();

        match ($field) {
            'appScanEnabled' => $settings->saveAppScanEnabled($scope, (string) $value),
            'buildsByTeam' => $settings->saveBuildsByTeam($scope, $value),
            'scanNewServers' => $settings->saveScanNewServers($scope, (string) $value),
        };

        return $this->answer($settings, ['success', null, 'Saved.']);
    }

    public function removeIgnore(Request $request, string $scope_type): JsonResponse
    {
        $settings = $this->settings($request, $scope_type);
        $uuid = $request->input('uuid');
        abort_unless(is_string($uuid) && $uuid !== '', 404);
        $scope = $settings->load();
        $settings->removeIgnore($scope, $uuid);

        return $this->answer($settings, ['success', null, 'Removed.']);
    }

    /**
     * The scope of the request: the type from the route, the uuid (team id for a team) from `scope_uuid` of the query
     * or the body, like the locked properties of the Livewire component.
     */
    private function settings(Request $request, string $scopeType): ScanSettingsScope
    {
        $scopeUuid = $request->input('scope_uuid');
        abort_unless($scopeUuid === null || is_string($scopeUuid) || is_int($scopeUuid), 404);

        return new ScanSettingsScope($scopeType, $scopeUuid === null ? null : (string) $scopeUuid);
    }

    /**
     * @param  array{0: string, 1: ?string, 2: string}  $toast
     */
    private function answer(ScanSettingsScope $settings, array $toast): JsonResponse
    {
        return response()->json(['toasts' => [$toast], 'settings' => self::state($settings, $settings->load())]);
    }

    /**
     * The render() data of the Livewire component, with the field values of mount().
     *
     * @return array<string, mixed>
     */
    private static function state(ScanSettingsScope $settings, ?Model $scope): array
    {
        $view = $settings->viewData($scope);

        return [
            'values' => $settings->values($scope),
            'canEdit' => $view['canEdit'],
            'inheritLabels' => $view['inheritLabels'],
            'gateModeOptions' => array_values($view['gateModeOptions']),
            'onScanErrorOptions' => array_values($view['onScanErrorOptions']),
            'countMediumOptions' => $view['countMediumOptions'],
            'appScanOn' => $view['appScanOn'],
            'isDockerImage' => $view['isDockerImage'],
            'showsIgnores' => $view['showsIgnores'],
            'showsTeamSettingsLink' => $view['showsTeamSettingsLink'],
            'teamSettingsUrl' => route('team.image-scanning', absolute: false),
            'ignores' => ScanSettingsScope::ignoreRows($view['ignores'], $view['ownerNames']),
        ];
    }
}
