<?php

namespace App\Support;

use App\Actions\Node\UpdateNodeWorkloadProxyOptions;
use App\Models\NodeCluster;
use App\Models\NodeWorkload;
use App\Models\User;
use Illuminate\Validation\ValidationException;

/**
 * The "Ingress options" form of the Domains page of a cluster application (decision 0031), for both UIs: Livewire
 * Project\ClusterApplication\ProxyOptions and Sections\ClusterDomainsSection (Svelte). UpdateNodeWorkloadProxyOptions
 * validates and saves the options.
 */
final class ClusterProxyOptions
{
    public const SAVED = 'Ingress options saved. Ingress servers apply them without a redeploy.';

    private const FORM_FIELDS = [
        'http_basic_auth_username' => 'basicAuthUsername',
        'http_basic_auth_password' => 'basicAuthPassword',
        'ingress_allowed_ips' => 'allowedIps',
        'ingress_request_headers' => 'requestHeaders',
        'ingress_response_headers' => 'responseHeaders',
    ];

    /** @return array{basicAuthEnabled: bool, basicAuthUsername: string, basicAuthPassword: string, allowedIps: string, requestHeaders: string, responseHeaders: string, gzipEnabled: bool, stripPrefixEnabled: bool} */
    public static function form(NodeWorkload $workload, ?User $user): array
    {
        $lines = fn (?array $headers): string => collect($headers ?? [])->map(fn (array $header): string => $header['name'].': '.$header['value'])->implode("\n");

        return [
            'basicAuthEnabled' => (bool) $workload->is_http_basic_auth_enabled,
            'basicAuthUsername' => (string) $workload->http_basic_auth_username,
            // Only a user who may change the options sees the password, like the v4 page.
            'basicAuthPassword' => $user?->can('update', $workload) ? (string) $workload->http_basic_auth_password : '',
            'allowedIps' => implode("\n", $workload->ingress_allowed_ips ?? []),
            'requestHeaders' => $lines($workload->ingress_request_headers),
            'responseHeaders' => $lines($workload->ingress_response_headers),
            'gzipEnabled' => $workload->is_gzip_enabled !== false,
            'stripPrefixEnabled' => $workload->is_stripprefix_enabled !== false,
        ];
    }

    public static function supported(NodeWorkload $workload): bool
    {
        return NodeCluster::query()->whereKey($workload->clusterIds())->get()
            ->every(fn (NodeCluster $cluster): bool => $cluster->supportsIngressRouteOptions());
    }

    /**
     * @param  array{basicAuthEnabled: bool, basicAuthUsername: string, basicAuthPassword: string, allowedIps: string, requestHeaders: string, responseHeaders: string, gzipEnabled: bool, stripPrefixEnabled: bool}  $form
     *
     * @throws ValidationException With the names of the form fields; `proxyOptions` for an error of no field.
     */
    public static function save(NodeWorkload $workload, array $form, User $user): NodeWorkload
    {
        $errors = [];
        $headers = [];
        foreach (['requestHeaders', 'responseHeaders'] as $field) {
            [$headers[$field], $error] = self::parseHeaders($form[$field]);
            if ($error !== null) {
                $errors[$field] = $error;
            }
        }
        if ($errors !== []) {
            throw ValidationException::withMessages($errors);
        }
        $input = [
            'is_http_basic_auth_enabled' => $form['basicAuthEnabled'],
            'http_basic_auth_username' => $form['basicAuthUsername'],
            'ingress_allowed_ips' => $form['allowedIps'],
            'ingress_request_headers' => $headers['requestHeaders'],
            'ingress_response_headers' => $headers['responseHeaders'],
            'is_gzip_enabled' => $form['gzipEnabled'],
            'is_stripprefix_enabled' => $form['stripPrefixEnabled'],
        ];
        // The page shows the stored password, so only a new value changes the hash.
        if ($form['basicAuthPassword'] !== '' && $form['basicAuthPassword'] !== (string) $workload->http_basic_auth_password) {
            $input['http_basic_auth_password'] = $form['basicAuthPassword'];
        }

        try {
            return UpdateNodeWorkloadProxyOptions::run($workload, $input, $user);
        } catch (ValidationException $exception) {
            $messages = [];
            foreach ($exception->errors() as $key => $fieldMessages) {
                $messages[self::FORM_FIELDS[explode('.', $key)[0]] ?? 'proxyOptions'] ??= $fieldMessages[0];
            }
            throw ValidationException::withMessages($messages);
        }
    }

    /**
     * `Name: Value` on each line, as the action takes them.
     *
     * @return array{0: list<array{name: string, value: string}>, 1: ?string} The headers, and the error of the first bad line.
     */
    private static function parseHeaders(string $text): array
    {
        $headers = [];
        foreach (preg_split('/\r\n|\r|\n/', $text) ?: [] as $number => $line) {
            if (trim($line) === '') {
                continue;
            }
            if (! str_contains($line, ':')) {
                return [[], 'Line '.($number + 1).' has no ":". Write each header as Name: Value.'];
            }
            [$name, $value] = explode(':', $line, 2);
            $headers[] = ['name' => trim($name), 'value' => trim($value)];
        }

        return [$headers, null];
    }
}
