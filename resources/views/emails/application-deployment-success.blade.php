<x-emails.layout>
@if ($pull_request_id === 0)
@if ($fqdn)
A new version of {{ $name }} is available at [{{ $fqdn }}]({{ $fqdn }}) .
@else
A new version of {{ $name }} is deployed.
@endif
@elseif ($fqdn)
Pull request #{{ $pull_request_id }} of {{ $name }} deployed successfully
[{{ $fqdn }}]({{ $fqdn }}).
@else
Pull request #{{ $pull_request_id }} of {{ $name }} deployed successfully.
@endif

<x-emails.deployment-commit :commit="$commit ?? null" />
[View Deployment Logs]({{ $deployment_url }})

</x-emails.layout>
