<?php

namespace App\Actions\Application\Preview;

use App\Models\Application;
use Lorisleiva\Actions\Concerns\AsAction;
use Spatie\Url\Url;

/**
 * Saves the preview URL template of an application (Preview URL template). Used by Livewire
 * Project\Application\Preview\Form and Sections\PreviewDeploymentsSection. The caller authorizes `update` and
 * validates the template (required).
 */
class UpdatePreviewUrlTemplate
{
    use AsAction;

    public const DEFAULT_TEMPLATE = '{{pr_id}}.{{domain}}';

    /**
     * @param  string|null  $template  Null resets the template to the default.
     */
    public function handle(Application $application, ?string $template): void
    {
        $application->preview_url_template = $template === null ? self::DEFAULT_TEMPLATE : str_replace(' ', '', $template);
        $application->save();
    }

    /**
     * Form::generateRealUrl(): the template with {{domain}} replaced by the host of the first application domain.
     * Without a domain, the template itself.
     */
    public static function generatedPattern(Application $application): string
    {
        $template = (string) $application->preview_url_template;
        if (data_get($application, 'fqdn')) {
            $firstFqdn = str($application->fqdn)->before(',');
            $host = Url::fromString($firstFqdn)->getHost();

            return (string) str($template)->replace('{{domain}}', $host);
        }

        return $template;
    }
}
