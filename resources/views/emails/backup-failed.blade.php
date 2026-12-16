<x-emails.layout>
Database backup for {{ $name }} @if($database_name)(db:{{ $database_name }})@endif with frequency of {{ $frequency }} was FAILED.

@isset($trigger)
Trigger: {{ $trigger }}
@endisset

@isset($output)
### Reason

{{ $output }}
@endisset

@isset($reminder)
{{ $reminder }}
@endisset
</x-emails.layout>
